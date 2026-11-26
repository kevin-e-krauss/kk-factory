package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kevinkrauss/kk-factory/internal/agent"
	"github.com/kevinkrauss/kk-factory/internal/asana"
	"github.com/kevinkrauss/kk-factory/internal/atlassian"
	"github.com/kevinkrauss/kk-factory/internal/config"
	"github.com/kevinkrauss/kk-factory/internal/github"
	"github.com/kevinkrauss/kk-factory/internal/poller"
	"github.com/kevinkrauss/kk-factory/internal/server"
	"github.com/kevinkrauss/kk-factory/internal/state"
)

var version = "dev"

func main() {
	dryRun := flag.Bool("dry-run", false, "list eligible tasks only; no agent execution or GitHub writes")
	once := flag.Bool("once", false, "run one poll cycle (and the work it starts) then exit")
	taskGID := flag.String("task-gid", "", "process only this Asana task GID")
	port := flag.String("port", "8080", "dashboard HTTP port")
	build := flag.Bool("build", false, "build the agent Docker image and exit")
	prURL := flag.String("pr", "", "bootstrap the agent loop from an existing PR URL (e.g. https://github.com/owner/repo/pull/123)")
	flag.Parse()

	if *taskGID != "" && *prURL != "" {
		log.Fatal("--task-gid and --pr are mutually exclusive")
	}

	projectRoot, err := resolveProjectRoot()
	if err != nil {
		log.Fatalf("resolve project root: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	if *build {
		if err := agent.NewRunner("", projectRoot, cfg.Agent).BuildAgentImage(); err != nil {
			log.Fatalf("build agent image: %v", err)
		}
		fmt.Println("agent image built successfully")
		return
	}

	if *dryRun {
		cfg.DryRun = true
	}
	if err := cfg.Validate(); err != nil {
		log.Fatalf("config validate: %v", err)
	}

	log.Printf("kk-factory %s | dry-run=%v | repo=%s | db=%s", version, cfg.DryRun, cfg.RepoPath, cfg.DBPath)

	store, err := state.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer store.Close()

	bootstrapFn := func(prURL string) (string, error) {
		owner, repo, prNum, err := parsePRURL(prURL)
		if err != nil {
			return "", err
		}
		return bootstrapPRJob(cfg, store, github.NewClient(cfg.TokenFor(owner)), owner, repo, prNum)
	}

	srv := server.New(store, cfg, func(u string) error { _, err := bootstrapFn(u); return err })
	go func() {
		if err := srv.Start("localhost:" + *port); err != nil {
			log.Printf("dashboard server: %v", err)
		}
	}()

	asanaClient := asana.NewClient(cfg.AsanaPAT)

	var confClient *atlassian.Client
	if cfg.AtlassianToken != "" && cfg.AtlassianBaseURL != "" {
		confClient = atlassian.NewClient(cfg.AtlassianBaseURL, cfg.AtlassianEmail, cfg.AtlassianToken)
	}

	p := poller.New(cfg, store, asanaClient, confClient, github.NewClient(cfg.GitHubToken), projectRoot, srv.BroadcastEvent)

	switch {
	case *prURL != "":
		gid, err := bootstrapFn(*prURL)
		if err != nil {
			log.Fatalf("bootstrap PR: %v", err)
		}
		p.OnlyTask(gid)
		p.SkipDiscovery()
		log.Printf("bootstrapped %s — entering monitoring loop", *prURL)
	case *taskGID != "":
		p.OnlyTask(*taskGID)
		log.Printf("processing only task %s", *taskGID)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if *once {
		p.RunOnce(ctx)
	} else {
		p.Run(ctx) // returns after ctx is cancelled and in-flight runs have stopped
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("dashboard shutdown: %v", err)
	}
}

// bootstrapPRJob creates (or resets) a run that monitors an existing PR and
// returns the run's ID.
func bootstrapPRJob(cfg *config.Config, store *state.Store, gh *github.Client, owner, repo string, prNumber int) (string, error) {
	detail, err := gh.GetPRDetail(owner, repo, prNumber)
	if err != nil {
		return "", fmt.Errorf("fetch PR: %w", err)
	}
	if detail.State != "open" {
		return "", fmt.Errorf("PR #%d is %s, not open", prNumber, detail.State)
	}
	run := &state.TaskRun{
		AsanaTaskGID:  prRunID(owner, repo, prNumber),
		TaskTitle:     detail.Title,
		TaskURL:       detail.URL,
		Source:        "pr",
		State:         state.StateMonitoring,
		MaxAttempts:   cfg.MaxAttempts,
		Repo:          owner + "/" + repo,
		Branch:        detail.HeadBranch,
		PRNumber:      prNumber,
		PRHeadSHA:     detail.HeadSHA,
		LocalRepoPath: cfg.ResolveRepoPath(repo),
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}
	return run.AsanaTaskGID, store.BootstrapPRRun(run)
}

func prRunID(owner, repo string, prNumber int) string {
	return fmt.Sprintf("pr-%s-%s-%d", owner, repo, prNumber)
}

func parsePRURL(raw string) (owner, repo string, number int, err error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", "", 0, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Host != "" && u.Host != "github.com" && u.Host != "www.github.com" {
		return "", "", 0, fmt.Errorf("not a github.com URL: %s", raw)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	// Allow trailing segments such as /files or /commits.
	if len(parts) < 4 || parts[2] != "pull" {
		return "", "", 0, fmt.Errorf("expected https://github.com/{owner}/{repo}/pull/{number}")
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil || n <= 0 {
		return "", "", 0, fmt.Errorf("invalid PR number %q", parts[3])
	}
	return parts[0], parts[1], n, nil
}

func resolveProjectRoot() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		// fall back to cwd
		return os.Getwd()
	}
	return filepath.Dir(exe), nil
}
