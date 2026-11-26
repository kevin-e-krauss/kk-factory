package poller

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/kevinkrauss/kk-factory/internal/agent"
	"github.com/kevinkrauss/kk-factory/internal/asana"
	"github.com/kevinkrauss/kk-factory/internal/atlassian"
	"github.com/kevinkrauss/kk-factory/internal/config"
	"github.com/kevinkrauss/kk-factory/internal/github"
	"github.com/kevinkrauss/kk-factory/internal/publisher"
	"github.com/kevinkrauss/kk-factory/internal/state"
)

// maxFeedbackLen caps how much test output is fed back to the agent.
const maxFeedbackLen = 8000

type Poller struct {
	cfg         *config.Config
	store       *state.Store
	asana       *asana.Client
	conf        *atlassian.Client
	gh          *github.Client
	projectRoot string
	eventSink   func(*state.AuditEvent)

	// onlyTaskGID restricts discovery and processing to a single run.
	onlyTaskGID   string
	skipDiscovery bool

	// root is the context passed to Run/RunOnce. When it's cancelled the
	// process is shutting down, and interrupted runs keep their state so
	// they resume on the next start instead of being marked failed.
	root context.Context
	wg   sync.WaitGroup
}

func New(cfg *config.Config, store *state.Store, asanaClient *asana.Client, confClient *atlassian.Client, ghClient *github.Client, projectRoot string, eventSink func(*state.AuditEvent)) *Poller {
	return &Poller{
		cfg:         cfg,
		store:       store,
		asana:       asanaClient,
		conf:        confClient,
		gh:          ghClient,
		projectRoot: projectRoot,
		eventSink:   eventSink,
		root:        context.Background(),
	}
}

// OnlyTask restricts the poller to a single task run.
func (p *Poller) OnlyTask(gid string) { p.onlyTaskGID = gid }

// SkipDiscovery disables Asana polling (used when driving an existing PR).
func (p *Poller) SkipDiscovery() { p.skipDiscovery = true }

func (p *Poller) repoPathFor(run *state.TaskRun) string {
	if run.LocalRepoPath != "" {
		return run.LocalRepoPath
	}
	return p.cfg.RepoPath
}

func (p *Poller) runnerFor(run *state.TaskRun) *agent.Runner {
	return agent.NewRunner(p.repoPathFor(run), p.projectRoot, p.cfg.Agent)
}

func (p *Poller) publisherFor(run *state.TaskRun) *publisher.Publisher {
	repoPath := p.repoPathFor(run)
	owner, repo := p.cfg.GitHubOwner, p.cfg.GitHubRepo
	if out, err := exec.Command("git", "-C", repoPath, "remote", "get-url", "origin").Output(); err == nil {
		if o, r, ok := parseGitHubRemote(strings.TrimSpace(string(out))); ok {
			owner, repo = o, r
		}
	}
	gh := github.NewClient(p.cfg.TokenFor(owner))
	return publisher.New(gh, repoPath, owner, repo, p.cfg.GitHubBaseBranch)
}

// parseGitHubRemote extracts owner/repo from an ssh (git@github.com:o/r.git)
// or https (https://github.com/o/r.git) remote URL.
func parseGitHubRemote(remote string) (owner, repo string, ok bool) {
	remote = strings.TrimSuffix(strings.TrimSpace(remote), ".git")
	idx := strings.Index(remote, "github.com")
	if idx < 0 {
		return "", "", false
	}
	rest := strings.TrimLeft(remote[idx+len("github.com"):], ":/")
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// Run polls until ctx is cancelled, then waits for in-flight runs to stop.
func (p *Poller) Run(ctx context.Context) {
	p.root = ctx
	p.tick(ctx)
	ticker := time.NewTicker(p.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			p.wg.Wait()
			return
		case <-ticker.C:
			p.tick(ctx)
		}
	}
}

// RunOnce runs a single poll cycle and waits for the runs it started to finish.
func (p *Poller) RunOnce(ctx context.Context) {
	p.root = ctx
	p.tick(ctx)
	p.wg.Wait()
}

func (p *Poller) tick(ctx context.Context) {
	if !p.skipDiscovery {
		if err := p.discoverTasks(ctx); err != nil {
			log.Printf("discover: %v", err)
		}
	}

	if p.cfg.DryRun {
		return
	}

	runs, err := p.store.ListActiveRuns()
	if err != nil {
		log.Printf("list active runs: %v", err)
		return
	}
	for _, run := range runs {
		if p.onlyTaskGID != "" && run.AsanaTaskGID != p.onlyTaskGID {
			continue
		}
		ok, release := p.store.AcquireLock(run.AsanaTaskGID)
		if !ok {
			continue
		}
		p.wg.Add(1)
		go func(r *state.TaskRun) {
			defer p.wg.Done()
			defer release()
			p.processRun(ctx, r)
		}(run)
	}
}

func (p *Poller) discoverTasks(_ context.Context) error {
	var tasks []*asana.Task
	if p.onlyTaskGID != "" {
		task, err := p.asana.GetTask(p.onlyTaskGID)
		if err != nil {
			return fmt.Errorf("get task %s: %w", p.onlyTaskGID, err)
		}
		tasks = []*asana.Task{task}
	} else {
		var err error
		tasks, err = p.asana.ListAssignedTasks(p.cfg.AsanaWorkspaceGID)
		if err != nil {
			return fmt.Errorf("list asana tasks: %w", err)
		}
	}

	allowedProjects := map[string]bool{}
	for _, g := range p.cfg.AsanaProjectGIDs {
		allowedProjects[g] = true
	}

	for _, task := range tasks {
		explicit := task.GID == p.onlyTaskGID
		if task.Completed {
			if explicit {
				log.Printf("task %s is completed; skipping", task.GID)
			}
			continue
		}
		if !p.hasOptInLabel(task) {
			if explicit {
				log.Printf("task %s lacks the %q tag; skipping", task.GID, p.cfg.AsanaOptInLabel)
			}
			continue
		}
		if !inAllowedProject(task, allowedProjects) {
			if explicit {
				log.Printf("task %s is not in an allowlisted project; skipping", task.GID)
			}
			continue
		}

		existing, err := p.store.GetTaskRun(task.GID)
		if err != nil {
			log.Printf("get task run %s: %v", task.GID, err)
			continue
		}
		if existing != nil {
			continue
		}

		if p.cfg.DryRun {
			fmt.Printf("[dry-run] eligible task %s: %s\n", task.GID, task.Name)
		}

		run := &state.TaskRun{
			AsanaTaskGID:  task.GID,
			TaskTitle:     task.Name,
			TaskURL:       task.Permalink,
			TaskUpdatedAt: task.ModifiedAt,
			State:         state.StateDiscovered,
			MaxAttempts:   p.cfg.MaxAttempts,
		}
		if err := p.store.UpsertTaskRun(run); err != nil {
			log.Printf("upsert task run %s: %v", task.GID, err)
		} else {
			log.Printf("discovered task %s: %s", task.GID, task.Name)
			p.emit(task.GID, "state_change", "discovered", fmt.Sprintf("Task discovered: %s", task.Name), "")
		}
	}
	return nil
}

type step int

const (
	stepNone step = iota
	stepInspect
	stepImplement
	stepReview
	stepPublish
	stepMonitor
)

// stepFor maps a run's state to the phase that should run next. A run's state
// names the phase that is in progress (it's saved before that phase starts),
// so a run interrupted mid-phase re-runs that same phase when it resumes.
func stepFor(s state.RunState) step {
	switch s {
	case state.StateDiscovered, state.StateInspecting:
		return stepInspect
	case state.StateImplementing:
		return stepImplement
	case state.StateReviewing:
		return stepReview
	case state.StatePublishing:
		return stepPublish
	case state.StateMonitoring:
		return stepMonitor
	}
	return stepNone
}

func (p *Poller) processRun(ctx context.Context, run *state.TaskRun) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.TaskTimeout)
	defer cancel()

	switch stepFor(run.State) {
	case stepInspect:
		p.inspect(ctx, run)
	case stepImplement:
		p.implement(ctx, run, "")
	case stepReview:
		p.review(ctx, run)
	case stepPublish:
		p.publish(ctx, run)
	case stepMonitor:
		p.monitor(ctx, run)
	}
}

func (p *Poller) inspect(ctx context.Context, run *state.TaskRun) {
	p.transition(run, state.StateInspecting)
	p.emit(run.AsanaTaskGID, "state_change", "inspecting", "Fetching task details and building context", "")

	task, err := p.asana.GetTask(run.AsanaTaskGID)
	if err != nil {
		p.failRun(run, fmt.Errorf("get task: %w", err))
		return
	}

	run.LocalRepoPath = p.cfg.ResolveRepoPath(task.RepoName())
	run.Branch = fmt.Sprintf("factory/%s", run.AsanaTaskGID)

	if err := p.runnerFor(run).CreateBranch(p.cfg.GitHubBaseBranch, run.Branch); err != nil {
		p.failRun(run, fmt.Errorf("create branch: %w", err))
		return
	}
	p.emit(run.AsanaTaskGID, "info", "inspecting", fmt.Sprintf("Branch created: %s", run.Branch), "")

	p.transition(run, state.StateImplementing)
	p.implement(ctx, run, "")
}

// implement runs the coding agent and the test suite. feedback, when non-empty,
// describes what went wrong on the previous attempt (failing tests or review
// findings) and is appended to the agent's prompt.
func (p *Poller) implement(ctx context.Context, run *state.TaskRun, feedback string) {
	// PR-sourced runs have no Asana task; send back to monitoring to re-check comments.
	if run.Source == "pr" {
		p.transition(run, state.StateMonitoring)
		p.monitor(ctx, run)
		return
	}

	msg := "Starting coding agent"
	if feedback != "" {
		msg = fmt.Sprintf("Starting coding agent (repair attempt %d/%d)", run.AttemptCount+1, run.MaxAttempts)
	}
	p.emit(run.AsanaTaskGID, "agent_run", "implementing", msg, "")

	task, err := p.asana.GetTask(run.AsanaTaskGID)
	if err != nil {
		p.failRun(run, fmt.Errorf("get task for implement: %w", err))
		return
	}

	prompt := p.buildTaskContext(task)
	if feedback != "" {
		prompt += "\n\n## Feedback from the previous attempt\n\n" +
			"Your earlier changes are still in the working tree. Fix the problems below " +
			"without discarding work that is already correct.\n\n" + feedback
	}

	result, err := p.runnerFor(run).RunCodingAgent(ctx, prompt)
	if err != nil {
		p.failRun(run, fmt.Errorf("coding agent: %w", err))
		return
	}
	if result.Error != "" {
		p.failRun(run, fmt.Errorf("coding agent error: %s", result.Error))
		return
	}
	run.Summary = result.Summary
	p.save(run)

	p.emit(run.AsanaTaskGID, "agent_run", "implementing",
		fmt.Sprintf("Agent completed; %d files changed", len(result.FilesChanged)),
		jsonMeta(map[string]any{"files": result.FilesChanged, "summary": result.Summary}))

	p.emit(run.AsanaTaskGID, "test", "implementing", "Running tests", "")
	tests, err := p.runnerFor(run).RunTests(ctx)
	if err != nil {
		p.failRun(run, fmt.Errorf("run tests: %w", err))
		return
	}

	if !tests.Passed {
		run.AttemptCount++
		p.emit(run.AsanaTaskGID, "test", "implementing",
			fmt.Sprintf("Tests failed (attempt %d/%d)", run.AttemptCount, run.MaxAttempts),
			jsonMeta(map[string]any{"output": tests.Output}))

		if run.AttemptCount >= run.MaxAttempts {
			p.pauseRun(run, fmt.Sprintf("tests failed after %d attempts:\n%s", run.AttemptCount, tail(tests.Output, maxFeedbackLen)))
			return
		}
		p.save(run)
		p.implement(ctx, run, "### Failing tests\n\n```\n"+tail(tests.Output, maxFeedbackLen)+"\n```")
		return
	}

	p.emit(run.AsanaTaskGID, "test", "implementing", "Tests passed", "")
	p.transition(run, state.StateReviewing)
	p.review(ctx, run)
}

func (p *Poller) review(ctx context.Context, run *state.TaskRun) {
	p.emit(run.AsanaTaskGID, "review", "reviewing", "Running diff review", "")

	result, err := p.runnerFor(run).RunReview(ctx, p.cfg.GitHubBaseBranch)
	if err != nil {
		p.failRun(run, fmt.Errorf("review: %w", err))
		return
	}
	if result.EmptyDiff {
		p.pauseRun(run, "agent produced no changes relative to the base branch")
		return
	}

	high := result.HighCount()
	p.emit(run.AsanaTaskGID, "review", "reviewing",
		fmt.Sprintf("Review complete: %d findings (%d high)", len(result.Findings), high),
		jsonMeta(map[string]any{"passed": result.Passed, "findings": result.Findings, "high_count": high}))

	if !result.Passed {
		run.AttemptCount++
		if run.AttemptCount >= run.MaxAttempts {
			p.pauseRun(run, fmt.Sprintf("review failed after %d attempts; %d high-severity findings", run.AttemptCount, high))
			return
		}
		p.transition(run, state.StateImplementing)
		p.implement(ctx, run, "### Code review findings\n\n"+formatFindings(result.Findings))
		return
	}

	p.transition(run, state.StatePublishing)
	p.publish(ctx, run)
}

func (p *Poller) publish(ctx context.Context, run *state.TaskRun) {
	p.emit(run.AsanaTaskGID, "pr_opened", "publishing", "Pushing branch and opening draft PR", "")

	pub := p.publisherFor(run)
	commitMsg := fmt.Sprintf("factory: implement %s\n\nAsana: %s", run.TaskTitle, run.TaskURL)
	if _, err := pub.Commit(commitMsg); err != nil {
		p.failRun(run, fmt.Errorf("commit: %w", err))
		return
	}
	ahead, err := pub.CommitsAhead()
	if err != nil {
		p.failRun(run, fmt.Errorf("count commits: %w", err))
		return
	}
	if ahead == 0 {
		p.pauseRun(run, "nothing to publish: branch has no commits ahead of the base branch")
		return
	}
	if err := pub.Push(run.Branch); err != nil {
		p.failRun(run, fmt.Errorf("push: %w", err))
		return
	}

	if err := pub.OpenOrUpdateDraftPR(run, run.Summary); err != nil {
		p.failRun(run, fmt.Errorf("open pr: %w", err))
		return
	}

	p.emit(run.AsanaTaskGID, "pr_opened", "publishing",
		fmt.Sprintf("Draft PR #%d opened", run.PRNumber),
		jsonMeta(map[string]any{"pr_number": run.PRNumber, "branch": run.Branch}))

	p.transition(run, state.StateMonitoring)
	log.Printf("PR #%d opened for task %s", run.PRNumber, run.AsanaTaskGID)
}

type pendingComment struct {
	id          string
	commentID   int
	inReplyToID int
	text        string
}

func (p *Poller) monitor(ctx context.Context, run *state.TaskRun) {
	pub := p.publisherFor(run)
	gh := pub.GHClient()
	owner, repo := pub.Owner(), pub.Repo()

	pr, err := gh.GetPR(owner, repo, run.PRNumber)
	if err != nil {
		log.Printf("get pr %d: %v", run.PRNumber, err)
		return
	}
	if pr.Merged {
		p.emit(run.AsanaTaskGID, "state_change", "done", fmt.Sprintf("PR #%d merged — task complete", run.PRNumber), "")
		p.transition(run, state.StateDone)
		log.Printf("task %s done — PR #%d merged", run.AsanaTaskGID, run.PRNumber)
		return
	}
	if pr.State == "closed" {
		p.pauseRun(run, fmt.Sprintf("PR #%d closed without merge", run.PRNumber))
		return
	}

	comments, err := gh.ListPRReviewComments(owner, repo, run.PRNumber)
	if err != nil {
		log.Printf("list review comments pr %d: %v", run.PRNumber, err)
		return
	}

	// Thread info is best-effort: it lets us skip resolved threads and resolve
	// the ones we address, but monitoring still works without it.
	threads, err := gh.ListPRReviewThreads(owner, repo, run.PRNumber)
	if err != nil {
		log.Printf("list review threads pr %d: %v", run.PRNumber, err)
	}

	var pending []pendingComment
	for _, c := range comments {
		id := fmt.Sprintf("%d", c.ID)
		done, err := p.store.IsThreadProcessed(run.AsanaTaskGID, id)
		if err != nil {
			log.Printf("task %s: %v", run.AsanaTaskGID, err)
			return
		}
		if done {
			continue
		}
		if t, ok := threads[c.ID]; ok && t.Resolved {
			// A human already resolved this thread; nothing to do.
			p.markProcessed(run, id, pr.Head.SHA)
			continue
		}
		pending = append(pending, pendingComment{
			id:          id,
			commentID:   c.ID,
			inReplyToID: c.InReplyToID,
			text:        fmt.Sprintf("File: %s line %d\n%s", c.Path, c.Line, c.Body),
		})
	}
	if len(pending) == 0 {
		return
	}

	p.emit(run.AsanaTaskGID, "comment", "monitoring",
		fmt.Sprintf("%d new review comments to address", len(pending)),
		jsonMeta(map[string]any{"count": len(pending)}))
	run.PRHeadSHA = pr.Head.SHA
	p.save(run)

	committed, err := p.remediateComments(ctx, run, pub, pending)
	if err != nil {
		// Comments stay unprocessed, so retrying the run re-attempts them.
		p.pauseRun(run, fmt.Sprintf("remediating review comments: %v", err))
		return
	}

	newSHA, err := pub.HeadSHA()
	if err != nil {
		newSHA = run.PRHeadSHA
	}
	run.PRHeadSHA = newSHA
	p.save(run)

	resolved := map[string]bool{}
	for _, pc := range pending {
		p.markProcessed(run, pc.id, newSHA)

		// Reply once per thread, on its root comment.
		rootID := pc.commentID
		if pc.inReplyToID != 0 {
			rootID = pc.inReplyToID
		}
		t, hasThread := threads[rootID]
		threadKey := fmt.Sprintf("%d", rootID)
		if hasThread {
			threadKey = t.NodeID
		}
		if resolved[threadKey] {
			continue
		}
		resolved[threadKey] = true

		reply := fmt.Sprintf("Addressed in %s", newSHA)
		if !committed {
			reply = "kk-factory reviewed this comment but made no code changes."
		}
		newCommentID, err := gh.ReplyToReviewComment(owner, repo, run.PRNumber, rootID, reply)
		if err != nil {
			log.Printf("reply to comment %d: %v", rootID, err)
		} else if newCommentID != 0 {
			// Mark our own reply as processed so we don't re-process it.
			p.markProcessed(run, fmt.Sprintf("%d", newCommentID), newSHA)
		}

		if committed && hasThread {
			if err := gh.ResolveReviewThread(t.NodeID); err != nil {
				log.Printf("resolve thread %s: %v", t.NodeID, err)
			}
		}
	}
}

// remediateComments runs the agent on review feedback and pushes the result.
// It reports whether a new commit was pushed. The run stays in the monitoring
// state throughout, so an interrupted remediation resumes by re-checking comments.
func (p *Poller) remediateComments(ctx context.Context, run *state.TaskRun, pub *publisher.Publisher, pending []pendingComment) (bool, error) {
	texts := make([]string, len(pending))
	for i, pc := range pending {
		texts[i] = pc.text
	}

	var baseCtx string
	if run.Source == "pr" {
		// No Asana task — build minimal context from PR metadata
		baseCtx = fmt.Sprintf("# PR: %s\n\nURL: %s\n", run.TaskTitle, run.TaskURL)
	} else {
		task, err := p.asana.GetTask(run.AsanaTaskGID)
		if err != nil {
			return false, fmt.Errorf("get task: %w", err)
		}
		baseCtx = p.buildTaskContext(task)
	}
	prompt := fmt.Sprintf("%s\n\n## PR Review Feedback to Address\n\n%s", baseCtx, strings.Join(texts, "\n---\n"))

	p.emit(run.AsanaTaskGID, "agent_run", "monitoring", "Remediating review comments", "")
	result, err := p.runnerFor(run).RunCodingAgent(ctx, prompt)
	if err != nil {
		return false, err
	}
	if result.Error != "" {
		return false, fmt.Errorf("agent: %s", result.Error)
	}

	ref := "Asana"
	if run.Source == "pr" {
		ref = "PR"
	}
	commitMsg := fmt.Sprintf("factory: address review feedback on %s\n\n%s: %s", run.TaskTitle, ref, run.TaskURL)
	committed, err := pub.Commit(commitMsg)
	if err != nil {
		return false, err
	}
	if err := pub.Push(run.Branch); err != nil {
		return false, err
	}
	if committed {
		p.emit(run.AsanaTaskGID, "pr_opened", "monitoring", "Pushed remediation commit", "")
	} else {
		p.emit(run.AsanaTaskGID, "info", "monitoring", "Agent made no changes for the review comments", "")
	}
	return committed, nil
}

func (p *Poller) buildTaskContext(task *asana.Task) string {
	repoName := task.RepoName()
	if repoName == "" {
		repoName = "this repository"
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "You are already inside the root of the %s repository at /repo. ", repoName)
	fmt.Fprintf(&sb, "Do NOT create a subdirectory — all files must be created or modified directly in /repo (the current directory). ")
	fmt.Fprintf(&sb, "If the task description shows a directory structure beginning with %q (e.g. \"%s/app.py\"), treat those paths as relative to the current directory — so \"%s/app.py\" means ./app.py, not a subdirectory.\n\n", repoName, repoName, repoName)
	fmt.Fprintf(&sb, "# Task: %s\n\nURL: %s\n\n## Description\n\n%s\n\n", task.Name, task.Permalink, task.Notes)

	stories, err := p.asana.ListTaskStories(task.GID)
	if err != nil {
		log.Printf("task %s: list stories: %v", task.GID, err)
	}
	var comments []string
	for _, s := range stories {
		if s.Type == "comment" {
			comments = append(comments, "- "+s.Text)
		}
	}
	if len(comments) > 0 {
		sb.WriteString("## Comments\n\n" + strings.Join(comments, "\n") + "\n\n")
	}

	if p.conf != nil {
		pageIDs := p.conf.ExtractConfluenceLinks(task.Notes + task.HTMLNotes)
		if len(pageIDs) > 0 {
			sb.WriteString("## Confluence Context\n\n")
			for _, id := range pageIDs {
				page, err := p.conf.GetPage(id)
				if err != nil {
					log.Printf("task %s: confluence page %s: %v", task.GID, id, err)
					continue
				}
				fmt.Fprintf(&sb, "### %s\n\n%s\n\n", page.Title, page.Body.Storage.Value)
			}
		}
	}

	attachments, err := p.asana.ListTaskAttachments(task.GID)
	if err != nil {
		log.Printf("task %s: list attachments: %v", task.GID, err)
	}
	if len(attachments) > 0 {
		sb.WriteString("## Attachments\n\n")
		for _, a := range attachments {
			fmt.Fprintf(&sb, "- %s: %s\n", a.Name, a.ViewURL)
		}
	}

	return sb.String()
}

func (p *Poller) emit(taskGID, eventType, phase, message, metadata string) {
	event := &state.AuditEvent{
		TaskGID:   taskGID,
		EventType: eventType,
		Phase:     phase,
		Message:   message,
		Metadata:  metadata,
		CreatedAt: time.Now(),
	}
	if err := p.store.LogEvent(event); err != nil {
		log.Printf("log event: %v", err)
	}
	if p.eventSink != nil {
		p.eventSink(event)
	}
}

func (p *Poller) hasOptInLabel(task *asana.Task) bool {
	for _, tag := range task.Tags {
		if strings.EqualFold(tag.Name, p.cfg.AsanaOptInLabel) {
			return true
		}
	}
	return false
}

func inAllowedProject(task *asana.Task, allowed map[string]bool) bool {
	for _, proj := range task.Projects {
		if allowed[proj.GID] {
			return true
		}
	}
	return false
}

// save persists the run, logging (rather than dropping) any error.
func (p *Poller) save(run *state.TaskRun) {
	if err := p.store.UpsertTaskRun(run); err != nil {
		log.Printf("save task %s: %v", run.AsanaTaskGID, err)
	}
}

func (p *Poller) transition(run *state.TaskRun, to state.RunState) {
	run.State = to
	p.save(run)
}

func (p *Poller) markProcessed(run *state.TaskRun, commentID, sha string) {
	if err := p.store.AddProcessedThread(run.AsanaTaskGID, commentID, sha); err != nil {
		log.Printf("task %s: %v", run.AsanaTaskGID, err)
	}
}

// shuttingDown reports whether the process is stopping. Errors caused by
// shutdown leave the run's state untouched so it resumes on the next start.
func (p *Poller) shuttingDown(run *state.TaskRun, why string) bool {
	if p.root.Err() == nil {
		return false
	}
	log.Printf("task %s interrupted by shutdown in %s (%s); will resume on next start", run.AsanaTaskGID, run.State, why)
	return true
}

func (p *Poller) failRun(run *state.TaskRun, err error) {
	if p.shuttingDown(run, err.Error()) {
		return
	}
	log.Printf("task %s failed: %v", run.AsanaTaskGID, err)
	p.emit(run.AsanaTaskGID, "error", string(run.State), fmt.Sprintf("Task failed: %v", err), "")
	run.FailedFromState = run.State
	run.State = state.StateFailed
	run.LastError = err.Error()
	p.save(run)
}

func (p *Poller) pauseRun(run *state.TaskRun, reason string) {
	if p.shuttingDown(run, reason) {
		return
	}
	log.Printf("task %s paused: %s", run.AsanaTaskGID, reason)
	p.emit(run.AsanaTaskGID, "state_change", string(run.State), fmt.Sprintf("Task paused: %s", reason), "")
	run.FailedFromState = run.State
	run.State = state.StatePaused
	run.LastError = reason
	p.save(run)
}

func formatFindings(findings []agent.Finding) string {
	var sb strings.Builder
	for _, f := range findings {
		fmt.Fprintf(&sb, "- [%s] %s:%d — %s", f.Severity, f.File, f.Line, f.Summary)
		if f.ProposedFix != "" {
			fmt.Fprintf(&sb, "\n  Proposed fix: %s", f.ProposedFix)
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

// tail returns the last n bytes of s, where test failures usually are.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…(truncated)\n" + s[len(s)-n:]
}

// jsonMeta encodes audit-event metadata as JSON.
func jsonMeta(v map[string]any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
