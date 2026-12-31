// Package server implements the gleba HTTP service: statistics about the
// loaded data, keyed by CROID, backed by the SQLite registry.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/nexus/gleba/internal/store"
)

// Server is the gleba HTTP service.
type Server struct {
	store *store.Store
	logf  func(format string, args ...any)
}

// New opens the gleba SQLite registry at dbPath, applies the schema, and
// returns a ready Server. Call Close to release the underlying connection.
func New(ctx context.Context, dbPath string, logf func(format string, args ...any)) (*Server, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return nil, err
	}
	if err := st.Migrate(ctx); err != nil {
		st.Close()
		return nil, err
	}
	return &Server{store: st, logf: logf}, nil
}

// Close releases the SQLite connection.
func (s *Server) Close() error {
	return s.store.Close()
}

// Handler returns the http.Handler exposing:
//
//	GET /                -> service banner
//	GET /healthz         -> liveness probe
//	GET /stats/{croid}   -> the citation statistic for one CROID
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleRoot)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /stats/{croid}", s.handleStats)
	return withLogging(mux, s.logf)
}

type statsView struct {
	Croid   string `json:"croid"`
	Doi     string `json:"doi"`
	CitedBy int64  `json:"cited_by"`
}

type errorBody struct {
	Error string `json:"error"`
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"service":   "gleba",
		"endpoints": "GET /stats/{croid}, GET /healthz",
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	croid := r.PathValue("croid")
	info, err := s.store.CitationsByCroid(r.Context(), croid)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no stats for croid: " + croid})
		return
	}
	if err != nil {
		s.logf("GET /stats/%s: %v", croid, err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error"})
		return
	}
	writeJSON(w, http.StatusOK, statsView{
		Croid:   croid,
		Doi:     info.Doi,
		CitedBy: info.CitedBy,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		return
	}
}

func withLogging(next http.Handler, logf func(string, ...any)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if logf != nil {
			logf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}
