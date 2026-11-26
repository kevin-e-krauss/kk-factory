package agent

import (
	"reflect"
	"testing"
)

func TestParseReview(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantErr    bool
		wantCount  int
		wantPassed bool
	}{
		{name: "plain JSON, no findings", raw: `{"findings":[]}`, wantPassed: true},
		{name: "high finding fails", raw: `{"findings":[{"severity":"high","file":"a.go","line":1,"summary":"x"}]}`, wantCount: 1},
		{name: "severity is case-insensitive", raw: `{"findings":[{"severity":"HIGH","summary":"x"}]}`, wantCount: 1},
		{name: "only low findings pass", raw: `{"findings":[{"severity":"low","summary":"x"}]}`, wantCount: 1, wantPassed: true},
		{name: "code fence", raw: "```json\n{\"findings\":[]}\n```", wantPassed: true},
		{name: "surrounding prose", raw: "Here is my review:\n{\"findings\":[]}\nThanks!", wantPassed: true},
		// Fail closed: anything we can't confidently parse must not pass.
		{name: "no JSON", raw: "Looks good to me!", wantErr: true},
		{name: "empty", raw: "", wantErr: true},
		{name: "missing findings key", raw: `{"ok":true}`, wantErr: true},
		{name: "malformed", raw: `{"findings":[{]}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseReview(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got.Findings) != tt.wantCount || got.Passed != tt.wantPassed {
				t.Errorf("got %d findings, passed=%v; want %d, passed=%v", len(got.Findings), got.Passed, tt.wantCount, tt.wantPassed)
			}
		})
	}
}

func TestParsePorcelain(t *testing.T) {
	out := " M internal/a.go\n?? new/file.go\nA  added.go\nR  old.go -> renamed.go\n\"\"\n"
	got := parsePorcelain(out)
	want := []string{"internal/a.go", "new/file.go", "added.go", "renamed.go"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsePorcelain = %v, want %v", got, want)
	}
}
