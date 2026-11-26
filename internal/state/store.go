package state

import (
	"database/sql"
	"fmt"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type RunState string

const (
	StateDiscovered   RunState = "discovered"
	StateInspecting   RunState = "inspecting"
	StateImplementing RunState = "implementing"
	StateReviewing    RunState = "reviewing"
	StatePublishing   RunState = "publishing"
	StateMonitoring   RunState = "monitoring"
	StateDone         RunState = "done"
	StateFailed       RunState = "failed"
	StatePaused       RunState = "paused"
)

type TaskRun struct {
	AsanaTaskGID    string    `json:"asana_task_gid"`
	TaskTitle       string    `json:"task_title"`
	TaskURL         string    `json:"task_url"`
	TaskUpdatedAt   string    `json:"task_updated_at"`
	State           RunState  `json:"state"`
	Source          string    `json:"source"` // "asana" or "pr"
	AttemptCount    int       `json:"attempt_count"`
	MaxAttempts     int       `json:"max_attempts"`
	Repo            string    `json:"repo"`
	Branch          string    `json:"branch"`
	PRNumber        int       `json:"pr_number"`
	PRHeadSHA       string    `json:"pr_head_sha"`
	LocalRepoPath   string    `json:"local_repo_path"` // resolved local path, e.g. /Users/x/code/vivaa
	Summary         string    `json:"summary"`         // latest coding-agent summary, used as the PR body
	LastError       string    `json:"last_error"`
	FailedFromState RunState  `json:"failed_from_state"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type Store struct {
	db    *sql.DB
	locks sync.Map
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.EnsureSchema(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

type AuditEvent struct {
	ID        int64     `json:"id"`
	TaskGID   string    `json:"task_gid"`
	EventType string    `json:"event_type"`
	Phase     string    `json:"phase"`
	Message   string    `json:"message"`
	Metadata  string    `json:"metadata"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) EnsureSchema() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS task_runs (
			asana_task_gid  TEXT PRIMARY KEY,
			task_title      TEXT NOT NULL DEFAULT '',
			task_url        TEXT NOT NULL DEFAULT '',
			task_updated_at TEXT NOT NULL DEFAULT '',
			state           TEXT NOT NULL DEFAULT 'discovered',
			source          TEXT NOT NULL DEFAULT 'asana',
			attempt_count   INTEGER NOT NULL DEFAULT 0,
			max_attempts    INTEGER NOT NULL DEFAULT 3,
			repo            TEXT NOT NULL DEFAULT '',
			branch          TEXT NOT NULL DEFAULT '',
			pr_number       INTEGER NOT NULL DEFAULT 0,
			pr_head_sha     TEXT NOT NULL DEFAULT '',
			local_repo_path TEXT NOT NULL DEFAULT '',
			last_error      TEXT NOT NULL DEFAULT '',
			created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);
		CREATE TABLE IF NOT EXISTS processed_threads (
			asana_task_gid  TEXT NOT NULL,
			thread_id       TEXT NOT NULL,
			pr_head_sha     TEXT NOT NULL DEFAULT '',
			processed_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(asana_task_gid, thread_id)
		);
		CREATE TABLE IF NOT EXISTS audit_events (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			task_gid    TEXT NOT NULL DEFAULT '',
			event_type  TEXT NOT NULL,
			phase       TEXT NOT NULL DEFAULT '',
			message     TEXT NOT NULL,
			metadata    TEXT NOT NULL DEFAULT '{}',
			created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_audit_task_gid ON audit_events(task_gid);
		CREATE INDEX IF NOT EXISTS idx_audit_created_at ON audit_events(created_at);
	`)
	if err != nil {
		return fmt.Errorf("ensure schema: %w", err)
	}
	// migrate existing DBs — ignore duplicate column errors
	_, _ = s.db.Exec(`ALTER TABLE task_runs ADD COLUMN source TEXT NOT NULL DEFAULT 'asana'`)
	_, _ = s.db.Exec(`ALTER TABLE task_runs ADD COLUMN local_repo_path TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE task_runs ADD COLUMN failed_from_state TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE task_runs ADD COLUMN summary TEXT NOT NULL DEFAULT ''`)
	return nil
}

func (s *Store) LogEvent(event *AuditEvent) error {
	if event.Metadata == "" {
		event.Metadata = "{}"
	}
	_, err := s.db.Exec(
		`INSERT INTO audit_events (task_gid, event_type, phase, message, metadata) VALUES (?, ?, ?, ?, ?)`,
		event.TaskGID, event.EventType, event.Phase, event.Message, event.Metadata,
	)
	if err != nil {
		return fmt.Errorf("log event: %w", err)
	}
	return nil
}

func (s *Store) ListEvents(taskGID string, limit int) ([]*AuditEvent, error) {
	rows, err := s.db.Query(
		`SELECT id, task_gid, event_type, phase, message, metadata, created_at
		 FROM audit_events WHERE task_gid = ? ORDER BY id DESC LIMIT ?`,
		taskGID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	defer rows.Close()
	return scanAuditEvents(rows)
}

func (s *Store) ListRecentEvents(limit int) ([]*AuditEvent, error) {
	rows, err := s.db.Query(
		`SELECT id, task_gid, event_type, phase, message, metadata, created_at
		 FROM audit_events ORDER BY id DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list recent events: %w", err)
	}
	defer rows.Close()
	return scanAuditEvents(rows)
}

func (s *Store) BootstrapPRRun(run *TaskRun) error {
	now := time.Now()
	if run.Source == "" {
		run.Source = "pr"
	}
	_, err := s.db.Exec(`
		INSERT INTO task_runs
			(asana_task_gid, task_title, task_url, task_updated_at, state, source,
			 attempt_count, max_attempts, repo, branch, pr_number, pr_head_sha,
			 local_repo_path, last_error, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)
		ON CONFLICT(asana_task_gid) DO UPDATE SET
			task_title      = excluded.task_title,
			task_url        = excluded.task_url,
			state           = excluded.state,
			source          = excluded.source,
			pr_number       = excluded.pr_number,
			pr_head_sha     = excluded.pr_head_sha,
			local_repo_path = excluded.local_repo_path,
			branch          = excluded.branch,
			attempt_count   = 0,
			last_error      = '',
			failed_from_state = '',
			updated_at      = excluded.updated_at
	`,
		run.AsanaTaskGID, run.TaskTitle, run.TaskURL, "", string(run.State), run.Source,
		run.AttemptCount, run.MaxAttempts, run.Repo, run.Branch, run.PRNumber, run.PRHeadSHA,
		run.LocalRepoPath, now, now,
	)
	if err != nil {
		return fmt.Errorf("bootstrap pr run: %w", err)
	}
	return nil
}

func (s *Store) ListAllRuns() ([]*TaskRun, error) {
	rows, err := s.db.Query(`
		SELECT asana_task_gid, task_title, task_url, task_updated_at, state, source,
		       attempt_count, max_attempts, repo, branch, pr_number, pr_head_sha,
		       local_repo_path, summary, last_error, failed_from_state, created_at, updated_at
		FROM task_runs ORDER BY updated_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list all runs: %w", err)
	}
	defer rows.Close()
	return scanTaskRuns(rows)
}

func scanAuditEvents(rows *sql.Rows) ([]*AuditEvent, error) {
	var events []*AuditEvent
	for rows.Next() {
		var e AuditEvent
		if err := rows.Scan(&e.ID, &e.TaskGID, &e.EventType, &e.Phase, &e.Message, &e.Metadata, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}
		events = append(events, &e)
	}
	return events, rows.Err()
}

func (s *Store) UpsertTaskRun(run *TaskRun) error {
	now := time.Now()
	run.UpdatedAt = now
	if run.Source == "" {
		run.Source = "asana"
	}
	_, err := s.db.Exec(`
		INSERT INTO task_runs
			(asana_task_gid, task_title, task_url, task_updated_at, state, source,
			 attempt_count, max_attempts, repo, branch, pr_number, pr_head_sha,
			 local_repo_path, summary, last_error, failed_from_state, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(asana_task_gid) DO UPDATE SET
			task_title        = excluded.task_title,
			task_url          = excluded.task_url,
			task_updated_at   = excluded.task_updated_at,
			state             = excluded.state,
			source            = excluded.source,
			attempt_count     = excluded.attempt_count,
			max_attempts      = excluded.max_attempts,
			repo              = excluded.repo,
			branch            = excluded.branch,
			pr_number         = excluded.pr_number,
			pr_head_sha       = excluded.pr_head_sha,
			local_repo_path   = excluded.local_repo_path,
			summary           = excluded.summary,
			last_error        = excluded.last_error,
			failed_from_state = excluded.failed_from_state,
			updated_at        = excluded.updated_at
	`,
		run.AsanaTaskGID, run.TaskTitle, run.TaskURL, run.TaskUpdatedAt, string(run.State), run.Source,
		run.AttemptCount, run.MaxAttempts, run.Repo, run.Branch, run.PRNumber, run.PRHeadSHA,
		run.LocalRepoPath, run.Summary, run.LastError, string(run.FailedFromState), now, now,
	)
	if err != nil {
		return fmt.Errorf("upsert task run %s: %w", run.AsanaTaskGID, err)
	}
	return nil
}

func (s *Store) GetTaskRun(gid string) (*TaskRun, error) {
	row := s.db.QueryRow(`
		SELECT asana_task_gid, task_title, task_url, task_updated_at, state, source,
		       attempt_count, max_attempts, repo, branch, pr_number, pr_head_sha,
		       local_repo_path, summary, last_error, failed_from_state, created_at, updated_at
		FROM task_runs WHERE asana_task_gid = ?`, gid)
	return scanTaskRun(row)
}

func (s *Store) ListActiveRuns() ([]*TaskRun, error) {
	rows, err := s.db.Query(`
		SELECT asana_task_gid, task_title, task_url, task_updated_at, state, source,
		       attempt_count, max_attempts, repo, branch, pr_number, pr_head_sha,
		       local_repo_path, summary, last_error, failed_from_state, created_at, updated_at
		FROM task_runs
		WHERE state NOT IN ('done', 'failed', 'paused')
		ORDER BY created_at ASC`)
	if err != nil {
		return nil, fmt.Errorf("list active runs: %w", err)
	}
	defer rows.Close()
	return scanTaskRuns(rows)
}

func (s *Store) ListDiscovered() ([]*TaskRun, error) {
	rows, err := s.db.Query(`
		SELECT asana_task_gid, task_title, task_url, task_updated_at, state, source,
		       attempt_count, max_attempts, repo, branch, pr_number, pr_head_sha,
		       local_repo_path, summary, last_error, failed_from_state, created_at, updated_at
		FROM task_runs WHERE state = 'discovered' ORDER BY created_at ASC`)
	if err != nil {
		return nil, fmt.Errorf("list discovered: %w", err)
	}
	defer rows.Close()
	return scanTaskRuns(rows)
}

func (s *Store) AddProcessedThread(gid, threadID, headSHA string) error {
	_, err := s.db.Exec(`
		INSERT OR IGNORE INTO processed_threads (asana_task_gid, thread_id, pr_head_sha)
		VALUES (?, ?, ?)`, gid, threadID, headSHA)
	if err != nil {
		return fmt.Errorf("add processed thread: %w", err)
	}
	return nil
}

func (s *Store) IsThreadProcessed(gid, threadID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM processed_threads WHERE asana_task_gid=? AND thread_id=?`,
		gid, threadID).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("check processed thread: %w", err)
	}
	return n > 0, nil
}

// AcquireLock returns (true, release) if the lock was acquired for gid, (false, nil) otherwise.
// Uses an in-memory sync.Map; SQLite single-connection serialises DB writes.
func (s *Store) AcquireLock(gid string) (bool, func()) {
	_, loaded := s.locks.LoadOrStore(gid, struct{}{})
	if loaded {
		return false, nil
	}
	return true, func() { s.locks.Delete(gid) }
}

func scanTaskRun(row *sql.Row) (*TaskRun, error) {
	var r TaskRun
	var state, failedFrom string
	err := row.Scan(
		&r.AsanaTaskGID, &r.TaskTitle, &r.TaskURL, &r.TaskUpdatedAt, &state, &r.Source,
		&r.AttemptCount, &r.MaxAttempts, &r.Repo, &r.Branch, &r.PRNumber, &r.PRHeadSHA,
		&r.LocalRepoPath, &r.Summary, &r.LastError, &failedFrom, &r.CreatedAt, &r.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan task run: %w", err)
	}
	r.State = RunState(state)
	r.FailedFromState = RunState(failedFrom)
	return &r, nil
}

func scanTaskRuns(rows *sql.Rows) ([]*TaskRun, error) {
	var runs []*TaskRun
	for rows.Next() {
		var r TaskRun
		var state, failedFrom string
		if err := rows.Scan(
			&r.AsanaTaskGID, &r.TaskTitle, &r.TaskURL, &r.TaskUpdatedAt, &state, &r.Source,
			&r.AttemptCount, &r.MaxAttempts, &r.Repo, &r.Branch, &r.PRNumber, &r.PRHeadSHA,
			&r.LocalRepoPath, &r.Summary, &r.LastError, &failedFrom, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan task run row: %w", err)
		}
		r.State = RunState(state)
		r.FailedFromState = RunState(failedFrom)
		runs = append(runs, &r)
	}
	return runs, rows.Err()
}
