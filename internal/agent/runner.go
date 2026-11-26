package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kevinkrauss/kk-factory/internal/config"
)

type Runner struct {
	repoPath    string
	projectRoot string
	cfg         config.AgentConfig
}

func NewRunner(repoPath, projectRoot string, cfg config.AgentConfig) *Runner {
	if cfg.Image == "" {
		cfg.Image = config.DefaultAgentImage
	}
	return &Runner{repoPath: repoPath, projectRoot: projectRoot, cfg: cfg}
}

type AgentResult struct {
	Summary      string   `json:"summary"`
	FilesChanged []string `json:"files_changed"`
	Error        string   `json:"error,omitempty"`
}

type TestResult struct {
	Passed bool   `json:"passed"`
	Output string `json:"output"`
}

type Finding struct {
	Severity    string `json:"severity"`
	File        string `json:"file"`
	Line        int    `json:"line"`
	Summary     string `json:"summary"`
	ProposedFix string `json:"proposed_fix"`
}

type ReviewResult struct {
	Findings  []Finding `json:"findings"`
	Passed    bool      `json:"passed"`
	EmptyDiff bool      `json:"empty_diff"`
	Output    string    `json:"output"`
}

// HighCount returns the number of high-severity findings.
func (r *ReviewResult) HighCount() int {
	n := 0
	for _, f := range r.Findings {
		if strings.EqualFold(f.Severity, "high") {
			n++
		}
	}
	return n
}

func (r *Runner) BuildAgentImage() error {
	cmd := exec.Command("docker", "build", "-f", "Dockerfile.agent", "-t", r.cfg.Image, ".")
	cmd.Dir = r.projectRoot
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("docker build: %w", err)
	}
	return nil
}

func (r *Runner) CreateBranch(baseBranch, newBranch string) error {
	if _, err := r.git("fetch", "origin", baseBranch); err != nil {
		return fmt.Errorf("fetch origin/%s: %w", baseBranch, err)
	}
	if _, err := r.git("checkout", "-B", newBranch, "origin/"+baseBranch); err != nil {
		return fmt.Errorf("checkout branch %s: %w", newBranch, err)
	}
	return nil
}

// RunCodingAgent runs claude with full permissions on the repo. The prompt is
// sent over stdin so large task contexts don't hit argv size limits.
func (r *Runner) RunCodingAgent(ctx context.Context, prompt string) (*AgentResult, error) {
	stdout, stderr, err := r.dockerRun(ctx, containerOpts{claude: true, stdin: prompt},
		"claude", "--print", "--dangerously-skip-permissions")
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("coding agent interrupted: %w", ctxErr)
	}
	if err != nil {
		return &AgentResult{Error: fmt.Sprintf("agent exited: %v\nstderr: %s", err, stderr)}, nil
	}
	return &AgentResult{
		Summary:      strings.TrimSpace(stdout),
		FilesChanged: changedFiles(r.repoPath),
	}, nil
}

func (r *Runner) RunTests(ctx context.Context) (*TestResult, error) {
	var testArgs []string
	switch detectToolchain(r.repoPath) {
	case "go":
		testArgs = []string{"go", "test", "./..."}
	case "node":
		testArgs = []string{"npm", "test", "--", "--passWithNoTests"}
	default:
		return &TestResult{Passed: true, Output: "no recognized toolchain"}, nil
	}

	stdout, stderr, err := r.dockerRun(ctx, containerOpts{}, testArgs...)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("tests interrupted: %w", ctxErr)
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return nil, fmt.Errorf("start test container: %w", err)
	}
	return &TestResult{Passed: err == nil, Output: stdout + stderr}, nil
}

const reviewPrompt = `Review this diff for correctness issues.
Respond with a single JSON object and nothing else (no prose, no code fences), in this exact shape:
{"findings":[{"severity":"high|medium|low","file":"...","line":0,"summary":"...","proposed_fix":"..."}]}
Use an empty findings array if there are no issues.

Diff:

`

// RunReview reviews all changes on the branch relative to origin/baseBranch,
// including uncommitted and untracked files. It fails closed: if the reviewer's
// output can't be parsed, an error is returned rather than a passing result.
func (r *Runner) RunReview(ctx context.Context, baseBranch string) (*ReviewResult, error) {
	// Stage everything so new files appear in the diff. The publisher commits
	// with `git add -A` anyway, so this doesn't change what gets published.
	if _, err := r.git("add", "-A"); err != nil {
		return nil, fmt.Errorf("stage changes for review: %w", err)
	}
	diff, err := r.git("diff", "--cached", "origin/"+baseBranch)
	if err != nil {
		return nil, fmt.Errorf("git diff: %w", err)
	}
	if strings.TrimSpace(diff) == "" {
		return &ReviewResult{EmptyDiff: true, Output: "no changes relative to origin/" + baseBranch}, nil
	}

	stdout, stderr, err := r.dockerRun(ctx, containerOpts{claude: true, stdin: reviewPrompt + diff},
		"claude", "--print")
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("review interrupted: %w", ctxErr)
	}
	if err != nil {
		return nil, fmt.Errorf("review agent exited: %v\nstderr: %s", err, stderr)
	}
	return ParseReview(stdout)
}

// ParseReview extracts the findings JSON from reviewer output. It tolerates
// surrounding prose and markdown code fences, but returns an error if no valid
// object with a "findings" key can be found.
func ParseReview(raw string) (*ReviewResult, error) {
	raw = strings.TrimSpace(raw)
	start, end := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("review output contains no JSON object: %s", truncate(raw, 500))
	}
	var parsed struct {
		Findings *[]Finding `json:"findings"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &parsed); err != nil {
		return nil, fmt.Errorf("parse review JSON: %w: %s", err, truncate(raw, 500))
	}
	if parsed.Findings == nil {
		return nil, fmt.Errorf("review JSON missing \"findings\": %s", truncate(raw, 500))
	}
	result := &ReviewResult{Findings: *parsed.Findings, Output: raw}
	result.Passed = result.HighCount() == 0
	return result, nil
}

type containerOpts struct {
	claude bool   // mount Claude/gcloud credentials and pass model env vars
	stdin  string // piped to the container's stdin when non-empty
}

// dockerRun runs a command in the agent image with the repo mounted at /repo.
// Each container gets a unique name and is force-removed if ctx is cancelled,
// because killing the `docker run` client alone doesn't stop the container.
func (r *Runner) dockerRun(ctx context.Context, opts containerOpts, command ...string) (stdout, stderr string, err error) {
	name := fmt.Sprintf("kk-agent-%d", time.Now().UnixNano())
	args := []string{"run", "--rm", "--name", name,
		"-v", r.repoPath + ":/repo",
		"-w", "/repo",
		"--network=host",
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
	}
	if opts.claude {
		homeDir, _ := os.UserHomeDir()
		args = append(args,
			"-v", homeDir+"/.claude:/home/agent/.claude",
			"-v", homeDir+"/.config/gcloud:/home/agent/.config/gcloud:ro",
			"-e", "HOME=/home/agent",
			"-e", "CLAUDE_CODE_USE_VERTEX=1",
			"-e", "ANTHROPIC_VERTEX_PROJECT_ID="+r.cfg.VertexProjectID,
			"-e", "ANTHROPIC_DEFAULT_SONNET_MODEL="+r.cfg.SonnetModel,
			"-e", "ANTHROPIC_DEFAULT_HAIKU_MODEL="+r.cfg.HaikuModel,
			"-e", "ANTHROPIC_DEFAULT_OPUS_MODEL="+r.cfg.OpusModel,
			"-e", "GOOGLE_APPLICATION_CREDENTIALS=/home/agent/.config/gcloud/application_default_credentials.json",
		)
	} else {
		// Non-root user with no home in the image: keep tool caches writable.
		args = append(args,
			"-e", "HOME=/tmp",
			"-e", "GOCACHE=/tmp/go-cache",
			"-e", "GOPATH=/tmp/go",
			"-e", "npm_config_cache=/tmp/npm-cache",
		)
	}
	if opts.stdin != "" {
		args = append(args, "-i")
	}
	args = append(args, r.cfg.Image)
	args = append(args, command...)

	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Cancel = func() error {
		_ = exec.Command("docker", "rm", "-f", name).Run()
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 15 * time.Second
	if opts.stdin != "" {
		cmd.Stdin = strings.NewReader(opts.stdin)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

// changedFiles lists modified, added, and untracked files in the working tree.
func changedFiles(repoPath string) []string {
	cmd := exec.Command("git", "status", "--porcelain", "--untracked-files=all")
	cmd.Dir = repoPath
	out, _ := cmd.Output()
	return parsePorcelain(string(out))
}

func parsePorcelain(out string) []string {
	var files []string
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 4 {
			continue
		}
		path := line[3:]
		if _, after, ok := strings.Cut(path, " -> "); ok {
			path = after
		}
		files = append(files, strings.Trim(path, `"`))
	}
	return files
}

func detectToolchain(repoPath string) string {
	if _, err := os.Stat(filepath.Join(repoPath, "go.mod")); err == nil {
		return "go"
	}
	if _, err := os.Stat(filepath.Join(repoPath, "package.json")); err == nil {
		return "node"
	}
	return "unknown"
}

func (r *Runner) git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = r.repoPath
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return stdout.String(), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
