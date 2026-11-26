package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/kevinkrauss/kk-factory/internal/config"
	"github.com/kevinkrauss/kk-factory/internal/state"
)

func newTestServer(t *testing.T) (*Server, *state.Store) {
	t.Helper()
	store, err := state.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return New(store, &config.Config{}, nil), store
}

func retry(t *testing.T, srv *Server, gid string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tasks/"+gid+"/retry", nil))
	return rec.Code
}

func TestRetryPausedMonitoringRunKeepsPR(t *testing.T) {
	srv, store := newTestServer(t)
	store.UpsertTaskRun(&state.TaskRun{
		AsanaTaskGID: "1", State: state.StatePaused, FailedFromState: state.StateMonitoring,
		PRNumber: 42, Branch: "factory/1", AttemptCount: 3, LastError: "x",
	})
	if code := retry(t, srv, "1"); code != http.StatusOK {
		t.Fatalf("retry status = %d", code)
	}
	got, _ := store.GetTaskRun("1")
	if got.State != state.StateMonitoring || got.PRNumber != 42 || got.AttemptCount != 0 || got.LastError != "" {
		t.Errorf("unexpected run after retry: %+v", got)
	}
}

func TestRetryEarlyFailureRestartsFromScratch(t *testing.T) {
	srv, store := newTestServer(t)
	store.UpsertTaskRun(&state.TaskRun{
		AsanaTaskGID: "1", State: state.StateFailed, FailedFromState: state.StateInspecting,
		Branch: "factory/1", Summary: "old",
	})
	retry(t, srv, "1")
	got, _ := store.GetTaskRun("1")
	if got.State != state.StateDiscovered || got.Branch != "" || got.Summary != "" {
		t.Errorf("unexpected run after retry: %+v", got)
	}
}

func TestRetryRejectsActiveAndMissingRuns(t *testing.T) {
	srv, store := newTestServer(t)
	store.UpsertTaskRun(&state.TaskRun{AsanaTaskGID: "1", State: state.StateImplementing})
	if code := retry(t, srv, "1"); code != http.StatusConflict {
		t.Errorf("active run retry = %d, want 409", code)
	}
	if code := retry(t, srv, "missing"); code != http.StatusNotFound {
		t.Errorf("missing run retry = %d, want 404", code)
	}
}
