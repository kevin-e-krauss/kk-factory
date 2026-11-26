package state

import (
	"path/filepath"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestUpsertAndGetRoundTrip(t *testing.T) {
	s := openTestStore(t)
	run := &TaskRun{
		AsanaTaskGID: "1", TaskTitle: "t", State: StateReviewing, MaxAttempts: 3,
		Branch: "factory/1", Summary: "did things", FailedFromState: StateImplementing,
	}
	if err := s.UpsertTaskRun(run); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTaskRun("1")
	if err != nil || got == nil {
		t.Fatalf("GetTaskRun: %v %v", got, err)
	}
	if got.Summary != "did things" || got.State != StateReviewing || got.Source != "asana" || got.FailedFromState != StateImplementing {
		t.Errorf("round trip mismatch: %+v", got)
	}
	if missing, err := s.GetTaskRun("nope"); missing != nil || err != nil {
		t.Errorf("missing run = %v, %v; want nil, nil", missing, err)
	}
}

func TestListActiveRunsExcludesTerminalAndPaused(t *testing.T) {
	s := openTestStore(t)
	for gid, st := range map[string]RunState{
		"a": StateImplementing, "b": StateMonitoring, "c": StateDone, "d": StateFailed, "e": StatePaused,
	} {
		if err := s.UpsertTaskRun(&TaskRun{AsanaTaskGID: gid, State: st}); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := s.ListActiveRuns()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range runs {
		got[r.AsanaTaskGID] = true
	}
	if len(got) != 2 || !got["a"] || !got["b"] {
		t.Errorf("active runs = %v, want a and b", got)
	}
}

func TestProcessedThreads(t *testing.T) {
	s := openTestStore(t)
	if done, err := s.IsThreadProcessed("1", "c1"); err != nil || done {
		t.Fatalf("before add: %v %v", done, err)
	}
	if err := s.AddProcessedThread("1", "c1", "sha"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddProcessedThread("1", "c1", "sha2"); err != nil {
		t.Fatalf("duplicate add should be ignored: %v", err)
	}
	if done, err := s.IsThreadProcessed("1", "c1"); err != nil || !done {
		t.Errorf("after add: %v %v", done, err)
	}
}

func TestBootstrapPRRunResetsFailure(t *testing.T) {
	s := openTestStore(t)
	gid := "pr-acme-widgets-1"
	if err := s.UpsertTaskRun(&TaskRun{AsanaTaskGID: gid, Source: "pr", State: StateFailed, LastError: "boom", AttemptCount: 3, FailedFromState: StateMonitoring}); err != nil {
		t.Fatal(err)
	}
	if err := s.BootstrapPRRun(&TaskRun{AsanaTaskGID: gid, State: StateMonitoring, PRNumber: 1, Branch: "b"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetTaskRun(gid)
	if got.State != StateMonitoring || got.LastError != "" || got.AttemptCount != 0 || got.FailedFromState != "" {
		t.Errorf("bootstrap did not reset run: %+v", got)
	}
}

func TestAcquireLock(t *testing.T) {
	s := openTestStore(t)
	ok, release := s.AcquireLock("x")
	if !ok {
		t.Fatal("first acquire failed")
	}
	if ok2, _ := s.AcquireLock("x"); ok2 {
		t.Fatal("second acquire should fail while held")
	}
	release()
	if ok3, _ := s.AcquireLock("x"); !ok3 {
		t.Fatal("acquire after release failed")
	}
}
