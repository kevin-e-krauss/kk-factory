package publisher

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/kevinkrauss/kk-factory/internal/github"
	"github.com/kevinkrauss/kk-factory/internal/state"
)

// maxBodyLen keeps PR bodies under GitHub's 65,536-character limit.
const maxBodyLen = 60000

type Publisher struct {
	gh       *github.Client
	repoPath string
	owner    string
	repo     string
	base     string
}

func New(gh *github.Client, repoPath, owner, repo, base string) *Publisher {
	return &Publisher{
		gh:       gh,
		repoPath: repoPath,
		owner:    owner,
		repo:     repo,
		base:     base,
	}
}

// Commit stages and commits all pending changes. It reports whether a commit
// was created (false means the working tree had nothing to commit).
func (p *Publisher) Commit(commitMsg string) (bool, error) {
	if _, err := p.git("add", "-A"); err != nil {
		return false, fmt.Errorf("git add: %w", err)
	}
	// `diff --cached --quiet` exits 0 when nothing is staged.
	if err := exec.Command("git", "-C", p.repoPath, "diff", "--cached", "--quiet").Run(); err == nil {
		return false, nil
	}
	if _, err := p.git("commit", "-m", commitMsg); err != nil {
		return false, fmt.Errorf("git commit: %w", err)
	}
	return true, nil
}

// Push pushes the branch to origin. It's safe to call when there's nothing new,
// so a commit whose earlier push failed still gets published on retry.
func (p *Publisher) Push(branch string) error {
	if _, err := p.git("push", "-u", "origin", branch); err != nil {
		return fmt.Errorf("git push: %w", err)
	}
	return nil
}

// HeadSHA returns the commit SHA of the local HEAD.
func (p *Publisher) HeadSHA() (string, error) {
	out, err := p.git("rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}

// CommitsAhead returns how many commits HEAD has that origin/<base> doesn't.
func (p *Publisher) CommitsAhead() (int, error) {
	out, err := p.git("rev-list", "--count", "origin/"+p.base+"..HEAD")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

func (p *Publisher) OpenOrUpdateDraftPR(run *state.TaskRun, agentSummary string) error {
	if strings.TrimSpace(agentSummary) == "" {
		agentSummary = run.TaskTitle
	}
	if len(agentSummary) > maxBodyLen {
		agentSummary = agentSummary[:maxBodyLen] + "\n\n…(truncated)"
	}
	body := fmt.Sprintf("## Summary\n\n%s\n\n", agentSummary)
	if run.TaskURL != "" {
		body += fmt.Sprintf("Task: %s\n\n", run.TaskURL)
	}
	body += "---\n\n*Automated draft opened by kk-factory. Do not merge without human review.*"

	if run.PRNumber == 0 {
		// A previous attempt may have opened the PR but crashed before saving its number.
		existing, err := p.gh.FindOpenPR(p.owner, p.repo, run.Branch)
		if err != nil {
			return err
		}
		run.PRNumber = existing
	}
	if run.PRNumber > 0 {
		return p.gh.UpdatePRBody(p.owner, p.repo, run.PRNumber, body)
	}

	title := fmt.Sprintf("[factory] %s", run.TaskTitle)
	prNum, err := p.gh.CreateDraftPR(p.owner, p.repo, title, body, run.Branch, p.base)
	if err != nil {
		return fmt.Errorf("create draft pr: %w", err)
	}
	run.PRNumber = prNum
	return nil
}

func (p *Publisher) GHClient() *github.Client { return p.gh }
func (p *Publisher) Owner() string            { return p.owner }
func (p *Publisher) Repo() string             { return p.repo }

func (p *Publisher) git(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", p.repoPath}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		stderr := ""
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, stderr)
	}
	return string(out), nil
}
