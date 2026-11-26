package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AsanaPAT          string
	AsanaClientID     string
	AsanaClientSecret string
	AsanaWorkspaceGID string
	AsanaProjectGIDs  []string
	AsanaOptInLabel   string

	AtlassianEmail   string
	AtlassianToken   string
	AtlassianBaseURL string

	GitHubToken      string
	GitHubTokenMap   map[string]string // owner → token overrides
	GitHubOwner      string
	GitHubRepo       string
	GitHubBaseBranch string

	PollInterval time.Duration
	MaxAttempts  int
	TaskTimeout  time.Duration
	DryRun       bool
	DBPath       string
	RepoPath     string
	RepoMap      map[string]string // repo name → local path overrides

	Agent AgentConfig
}

// AgentConfig holds settings passed through to the agent container.
type AgentConfig struct {
	Image           string
	VertexProjectID string
	SonnetModel     string
	HaikuModel      string
	OpusModel       string
}

// TokenFor returns the GitHub token for a given owner, falling back to the default token.
func (c *Config) TokenFor(owner string) string {
	if t, ok := c.GitHubTokenMap[owner]; ok && t != "" {
		return t
	}
	return c.GitHubToken
}

// ResolveRepoPath returns the local path for a given repo name.
// Priority: RepoMap override → ~/code/<name> convention → default RepoPath.
func (c *Config) ResolveRepoPath(repoName string) string {
	if repoName == "" {
		return c.RepoPath
	}
	if p, ok := c.RepoMap[repoName]; ok {
		return ExpandHome(p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return c.RepoPath
	}
	return filepath.Join(home, "code", repoName)
}

// ExpandHome replaces a leading "~/" with the user's home directory.
func ExpandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		return filepath.Join(home, path[2:])
	}
	return path
}

func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if idx := strings.Index(v, " #"); idx != -1 {
			v = strings.TrimSpace(v[:idx])
		}
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
}

// DefaultAgentImage is the Docker image used when AGENT_IMAGE is unset.
const DefaultAgentImage = "kk-factory-agent:latest"

func Load() (*Config, error) {
	loadDotEnv(".env")
	c := &Config{
		AsanaPAT:          os.Getenv("ASANA_PAT"),
		AsanaClientID:     os.Getenv("ASANA_CLIENT_ID"),
		AsanaClientSecret: os.Getenv("ASANA_CLIENT_SECRET"),
		AsanaWorkspaceGID: os.Getenv("ASANA_WORKSPACE_GID"),
		AsanaOptInLabel:   envOrDefault("ASANA_OPT_IN_LABEL", "ai-ready"),

		AtlassianEmail:   os.Getenv("ATLASSIAN_EMAIL"),
		AtlassianToken:   os.Getenv("ATLASSIAN_TOKEN"),
		AtlassianBaseURL: os.Getenv("ATLASSIAN_BASE_URL"),

		GitHubToken:      os.Getenv("GITHUB_TOKEN"),
		GitHubOwner:      os.Getenv("GITHUB_OWNER"),
		GitHubRepo:       os.Getenv("GITHUB_REPO"),
		GitHubBaseBranch: envOrDefault("GITHUB_BASE_BRANCH", "main"),

		DBPath:   envOrDefault("DB_PATH", "./factory.db"),
		RepoPath: ExpandHome(envOrDefault("REPO_PATH", "~/code/vivaa")),

		Agent: AgentConfig{
			Image:           envOrDefault("AGENT_IMAGE", DefaultAgentImage),
			VertexProjectID: os.Getenv("ANTHROPIC_VERTEX_PROJECT_ID"),
			SonnetModel:     os.Getenv("ANTHROPIC_DEFAULT_SONNET_MODEL"),
			HaikuModel:      os.Getenv("ANTHROPIC_DEFAULT_HAIKU_MODEL"),
			OpusModel:       os.Getenv("ANTHROPIC_DEFAULT_OPUS_MODEL"),
		},
	}

	c.GitHubTokenMap = parseKeyValueList(os.Getenv("GITHUB_TOKEN_MAP"))
	c.RepoMap = parseKeyValueList(os.Getenv("REPO_MAP"))

	if raw := os.Getenv("ASANA_PROJECT_GIDS"); raw != "" {
		for _, g := range strings.Split(raw, ",") {
			if g = strings.TrimSpace(g); g != "" {
				c.AsanaProjectGIDs = append(c.AsanaProjectGIDs, g)
			}
		}
	}

	var err error
	c.PollInterval, err = parseDuration("POLL_INTERVAL", "60s")
	if err != nil {
		return nil, err
	}
	c.TaskTimeout, err = parseDuration("TASK_TIMEOUT", "30m")
	if err != nil {
		return nil, err
	}
	c.MaxAttempts, err = parseInt("MAX_ATTEMPTS", "3")
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) Validate() error {
	if c.AsanaPAT == "" && c.AsanaClientID == "" {
		return fmt.Errorf("ASANA_PAT or ASANA_CLIENT_ID required")
	}
	if c.AsanaWorkspaceGID == "" {
		return fmt.Errorf("ASANA_WORKSPACE_GID required")
	}
	if len(c.AsanaProjectGIDs) == 0 {
		return fmt.Errorf("ASANA_PROJECT_GIDS required (comma-separated)")
	}
	if c.MaxAttempts < 1 {
		return fmt.Errorf("MAX_ATTEMPTS must be >= 1")
	}
	if c.PollInterval <= 0 || c.TaskTimeout <= 0 {
		return fmt.Errorf("POLL_INTERVAL and TASK_TIMEOUT must be positive")
	}
	if !c.DryRun {
		if c.GitHubToken == "" {
			return fmt.Errorf("GITHUB_TOKEN required")
		}
		if c.GitHubOwner == "" {
			return fmt.Errorf("GITHUB_OWNER required")
		}
		if c.GitHubRepo == "" {
			return fmt.Errorf("GITHUB_REPO required")
		}
	}
	return nil
}

// parseKeyValueList parses "k1:v1,k2:v2". Only the first ':' separates key and value.
func parseKeyValueList(raw string) map[string]string {
	out := map[string]string{}
	for _, entry := range strings.Split(raw, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(entry), ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if ok && k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func parseDuration(key, def string) (time.Duration, error) {
	raw := envOrDefault(key, def)
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: invalid duration %q: %w", key, raw, err)
	}
	return d, nil
}

func parseInt(key, def string) (int, error) {
	raw := envOrDefault(key, def)
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: invalid int %q: %w", key, raw, err)
	}
	return n, nil
}
