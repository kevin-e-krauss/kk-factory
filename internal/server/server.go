package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	webstatic "github.com/kevinkrauss/kk-factory/web"

	"github.com/kevinkrauss/kk-factory/internal/config"
	"github.com/kevinkrauss/kk-factory/internal/state"
)

type Server struct {
	store       *state.Store
	cfg         *config.Config
	mux         *http.ServeMux
	clients     sync.Map // keyed by chan string
	bootstrapFn func(prURL string) error
	httpServer  *http.Server
	done        chan struct{} // closed on Shutdown to end SSE streams
	closeOnce   sync.Once
}

func New(store *state.Store, cfg *config.Config, bootstrapFn func(string) error) *Server {
	s := &Server{
		store:       store,
		cfg:         cfg,
		mux:         http.NewServeMux(),
		bootstrapFn: bootstrapFn,
		done:        make(chan struct{}),
	}
	s.registerRoutes()
	return s
}

// Start serves the dashboard until Shutdown is called.
func (s *Server) Start(addr string) error {
	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           s.mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: /api/stream is a long-lived SSE connection.
	}
	log.Printf("dashboard listening on http://%s", addr)
	if err := s.httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown ends SSE streams and gracefully stops the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.closeOnce.Do(func() { close(s.done) })
	if s.httpServer == nil {
		return nil
	}
	return s.httpServer.Shutdown(ctx)
}

func (s *Server) BroadcastEvent(event *state.AuditEvent) {
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	msg := fmt.Sprintf("data: %s\n\n", data)
	s.clients.Range(func(key, _ any) bool {
		ch := key.(chan string)
		select {
		case ch <- msg:
		default:
		}
		return true
	})
}

func (s *Server) registerRoutes() {
	sub, err := fs.Sub(webstatic.FS, "dist")
	if err != nil {
		log.Printf("web static sub: %v", err)
		sub = webstatic.FS // fall back to root; placeholder page still served
	}
	var fileServer http.Handler = http.FileServer(http.FS(sub))
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		// Binary was built without `make build-web`; say so instead of a blank page.
		fileServer = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "dashboard not built: run `make build-web` and rebuild the binary (the API under /api still works)", http.StatusServiceUnavailable)
		})
	}

	s.mux.HandleFunc("GET /api/tasks", s.handleListTasks)
	s.mux.HandleFunc("GET /api/tasks/{gid}", s.handleGetTask)
	s.mux.HandleFunc("GET /api/tasks/{gid}/events", s.handleTaskEvents)
	s.mux.HandleFunc("POST /api/tasks/{gid}/retry", s.handleRetryTask)
	s.mux.HandleFunc("GET /api/events", s.handleRecentEvents)
	s.mux.HandleFunc("GET /api/stream", s.handleSSE)
	s.mux.HandleFunc("POST /api/pr-bootstrap", s.handlePRBootstrap)
	s.mux.Handle("/", fileServer)
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	runs, err := s.store.ListAllRuns()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, runs)
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	gid := r.PathValue("gid")
	run, err := s.store.GetTaskRun(gid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if run == nil {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, run)
}

func (s *Server) handleTaskEvents(w http.ResponseWriter, r *http.Request) {
	gid := r.PathValue("gid")
	limit := queryInt(r, "limit", 100)
	events, err := s.store.ListEvents(gid, limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, events)
}

func (s *Server) handleRecentEvents(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 50)
	events, err := s.store.ListRecentEvents(limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, events)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	ch := make(chan string, 16)
	s.clients.Store(ch, struct{}{})
	defer s.clients.Delete(ch)

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		case msg := <-ch:
			fmt.Fprint(w, msg)
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ":\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleRetryTask(w http.ResponseWriter, r *http.Request) {
	gid := r.PathValue("gid")
	run, err := s.store.GetTaskRun(gid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if run == nil {
		http.NotFound(w, r)
		return
	}
	if run.State != state.StateFailed && run.State != state.StatePaused {
		http.Error(w, "task is not in a retryable state", http.StatusConflict)
		return
	}
	resumeState := run.FailedFromState
	if resumeState == "" || resumeState == state.StateDiscovered || resumeState == state.StateInspecting {
		resumeState = state.StateDiscovered
		run.Branch = ""
		run.PRNumber = 0
		run.PRHeadSHA = ""
		run.Summary = ""
	}
	run.AttemptCount = 0
	run.State = resumeState
	run.LastError = ""
	run.FailedFromState = ""
	if err := s.store.UpsertTaskRun(run); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handlePRBootstrap(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PRURL string `json:"pr_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	if body.PRURL == "" {
		http.Error(w, "pr_url is required", http.StatusBadRequest)
		return
	}
	if s.bootstrapFn == nil {
		http.Error(w, "bootstrap not configured (missing GitHub token?)", http.StatusServiceUnavailable)
		return
	}
	if err := s.bootstrapFn(body.PRURL); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "pr_url": body.PRURL})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if v == nil {
		w.Write([]byte("[]"))
		return
	}
	json.NewEncoder(w).Encode(v)
}

func queryInt(r *http.Request, key string, def int) int {
	if v := r.URL.Query().Get(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
