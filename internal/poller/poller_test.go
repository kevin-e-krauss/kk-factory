package poller

import (
	"strings"
	"testing"

	"github.com/kevinkrauss/kk-factory/internal/agent"
	"github.com/kevinkrauss/kk-factory/internal/state"
)

func TestParseGitHubRemote(t *testing.T) {
	tests := []struct {
		in          string
		owner, repo string
		ok          bool
	}{
		{"git@github.com:acme/widgets.git", "acme", "widgets", true},
		{"https://github.com/acme/widgets.git", "acme", "widgets", true},
		{"https://github.com/acme/widgets", "acme", "widgets", true},
		{"ssh://git@github.com/acme/widgets.git", "acme", "widgets", true},
		{"https://gitlab.com/acme/widgets.git", "", "", false},
		{"git@github.com:acme", "", "", false},
	}
	for _, tt := range tests {
		owner, repo, ok := parseGitHubRemote(tt.in)
		if owner != tt.owner || repo != tt.repo || ok != tt.ok {
			t.Errorf("parseGitHubRemote(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.in, owner, repo, ok, tt.owner, tt.repo, tt.ok)
		}
	}
}

// A run's state names the phase in progress, so resuming must re-run that
// phase rather than skip to the next one.
func TestStepForResumesCurrentPhase(t *testing.T) {
	tests := map[state.RunState]step{
		state.StateDiscovered:   stepInspect,
		state.StateInspecting:   stepInspect,
		state.StateImplementing: stepImplement,
		state.StateReviewing:    stepReview,
		state.StatePublishing:   stepPublish,
		state.StateMonitoring:   stepMonitor,
		state.StateDone:         stepNone,
		state.StateFailed:       stepNone,
		state.StatePaused:       stepNone,
	}
	for s, want := range tests {
		if got := stepFor(s); got != want {
			t.Errorf("stepFor(%s) = %d, want %d", s, got, want)
		}
	}
}

func TestTail(t *testing.T) {
	if got := tail("short", 10); got != "short" {
		t.Errorf("tail(short) = %q", got)
	}
	got := tail("0123456789", 4)
	if !strings.HasSuffix(got, "6789") || !strings.Contains(got, "truncated") {
		t.Errorf("tail = %q, want truncated suffix 6789", got)
	}
}

func TestFormatFindings(t *testing.T) {
	out := formatFindings([]agent.Finding{
		{Severity: "high", File: "a.go", Line: 3, Summary: "nil deref", ProposedFix: "check nil"},
		{Severity: "low", File: "b.go", Line: 9, Summary: "typo"},
	})
	for _, want := range []string{"[high] a.go:3 — nil deref", "Proposed fix: check nil", "[low] b.go:9 — typo"} {
		if !strings.Contains(out, want) {
			t.Errorf("formatFindings output missing %q:\n%s", want, out)
		}
	}
}

func TestJSONMetaIsValidJSON(t *testing.T) {
	got := jsonMeta(map[string]any{"files": []string{`a "quoted".go`}})
	if got != `{"files":["a \"quoted\".go"]}` {
		t.Errorf("jsonMeta = %s", got)
	}
}
