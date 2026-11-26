package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestParseKeyValueList(t *testing.T) {
	got := parseKeyValueList(" vivaa:~/code/vivaa , other:/srv/other:extra,bad,:nokey,novalue: ")
	want := map[string]string{"vivaa": "~/code/vivaa", "other": "/srv/other:extra"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseKeyValueList = %v, want %v", got, want)
	}
}

func TestExpandHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	if got := ExpandHome("~/code/x"); got != filepath.Join(home, "code/x") {
		t.Errorf("ExpandHome(~/code/x) = %q", got)
	}
	if got := ExpandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("ExpandHome(/abs/path) = %q", got)
	}
}

func TestLoadDotEnvDoesNotOverrideEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	content := "# comment\nKKF_TEST_A=from-file   # trailing comment\nKKF_TEST_B=from-file\nnot a pair\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KKF_TEST_A", "")
	t.Setenv("KKF_TEST_B", "from-env")
	loadDotEnv(path)
	if got := os.Getenv("KKF_TEST_A"); got != "from-file" {
		t.Errorf("KKF_TEST_A = %q, want from-file", got)
	}
	if got := os.Getenv("KKF_TEST_B"); got != "from-env" {
		t.Errorf("KKF_TEST_B = %q, want from-env (env must win)", got)
	}
}

func TestLoadDefaultsAndValidate(t *testing.T) {
	chdirTemp(t) // no .env here
	for _, k := range []string{"POLL_INTERVAL", "TASK_TIMEOUT", "MAX_ATTEMPTS", "AGENT_IMAGE", "GITHUB_TOKEN", "ASANA_PAT", "ASANA_CLIENT_ID"} {
		t.Setenv(k, "")
	}
	t.Setenv("ASANA_PROJECT_GIDS", " 1, 2 ,,3 ")

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.PollInterval != 60*time.Second || c.TaskTimeout != 30*time.Minute || c.MaxAttempts != 3 {
		t.Errorf("unexpected defaults: %v %v %d", c.PollInterval, c.TaskTimeout, c.MaxAttempts)
	}
	if c.Agent.Image != DefaultAgentImage {
		t.Errorf("Agent.Image = %q", c.Agent.Image)
	}
	if !reflect.DeepEqual(c.AsanaProjectGIDs, []string{"1", "2", "3"}) {
		t.Errorf("AsanaProjectGIDs = %v", c.AsanaProjectGIDs)
	}
	if c.DryRun {
		t.Error("DryRun must default to false (it is only enabled by --dry-run)")
	}

	c.AsanaPAT, c.AsanaWorkspaceGID = "pat", "ws"
	c.DryRun = true
	if err := c.Validate(); err != nil {
		t.Errorf("dry-run config should validate without GitHub settings: %v", err)
	}
	c.DryRun = false
	if err := c.Validate(); err == nil {
		t.Error("expected GITHUB_TOKEN error outside dry-run")
	}
	c.DryRun, c.MaxAttempts = true, 0
	if err := c.Validate(); err == nil {
		t.Error("expected MAX_ATTEMPTS error")
	}
}

func TestLoadRejectsBadDuration(t *testing.T) {
	chdirTemp(t)
	t.Setenv("POLL_INTERVAL", "soon")
	if _, err := Load(); err == nil {
		t.Error("expected error for invalid POLL_INTERVAL")
	}
}

func TestResolveRepoPath(t *testing.T) {
	home, _ := os.UserHomeDir()
	c := &Config{RepoPath: "/default", RepoMap: map[string]string{"vivaa": "~/src/vivaa"}}
	if got := c.ResolveRepoPath(""); got != "/default" {
		t.Errorf("empty name = %q", got)
	}
	if got := c.ResolveRepoPath("vivaa"); got != filepath.Join(home, "src/vivaa") {
		t.Errorf("mapped = %q", got)
	}
	if got := c.ResolveRepoPath("other"); got != filepath.Join(home, "code/other") {
		t.Errorf("convention = %q", got)
	}
}

// chdirTemp moves into an empty temp dir (so no .env is loaded) for the test.
func chdirTemp(t *testing.T) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
}
