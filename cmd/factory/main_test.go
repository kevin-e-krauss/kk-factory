package main

import "testing"

func TestParsePRURL(t *testing.T) {
	tests := []struct {
		in        string
		owner     string
		repo      string
		num       int
		wantError bool
	}{
		{in: "https://github.com/acme/widgets/pull/123", owner: "acme", repo: "widgets", num: 123},
		{in: "https://github.com/acme/widgets/pull/7/files", owner: "acme", repo: "widgets", num: 7},
		{in: "  https://github.com/acme/widgets/pull/9/  ", owner: "acme", repo: "widgets", num: 9},
		{in: "https://github.com/acme/widgets/issues/123", wantError: true},
		{in: "https://github.com/acme/widgets/pull/abc", wantError: true},
		{in: "https://github.com/acme/widgets/pull/0", wantError: true},
		{in: "https://gitlab.com/acme/widgets/pull/1", wantError: true},
		{in: "https://github.com/acme", wantError: true},
	}
	for _, tt := range tests {
		owner, repo, num, err := parsePRURL(tt.in)
		if tt.wantError {
			if err == nil {
				t.Errorf("parsePRURL(%q): expected error, got %s/%s#%d", tt.in, owner, repo, num)
			}
			continue
		}
		if err != nil {
			t.Errorf("parsePRURL(%q): unexpected error: %v", tt.in, err)
			continue
		}
		if owner != tt.owner || repo != tt.repo || num != tt.num {
			t.Errorf("parsePRURL(%q) = %s/%s#%d, want %s/%s#%d", tt.in, owner, repo, num, tt.owner, tt.repo, tt.num)
		}
	}
}
