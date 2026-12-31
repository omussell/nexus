// Package server implements the gleba HTTP service: statistics about the
// loaded data, keyed by CROID, backed by the SQLite registry.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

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
//	GET /members         -> participation report member search (?q=, ?limit=)
//	GET /members/{id}    -> one member's participation report
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleRoot)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /stats/{croid}", s.handleStats)
	mux.HandleFunc("GET /members", s.handleMembers)
	mux.HandleFunc("GET /members/{id}", s.handleMember)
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
		"endpoints": "GET /stats/{croid}, GET /members, GET /members/{id}, GET /healthz",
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

// memberHitView is one member matching a participation search.
type memberHitView struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Records int64  `json:"records"`
}

// typeCountView is the record count of one work type in one period.
type typeCountView struct {
	Type    string `json:"type"`
	Records int64  `json:"records"`
}

// yearCountView is the record count of one issued year.
type yearCountView struct {
	Year    int   `json:"year"`
	Records int64 `json:"records"`
}

// coverageView is the score of one key metadata element: how many records
// of the selection carry it, over how many in total.
type coverageView struct {
	Element string `json:"element"`
	Present int64  `json:"present"`
	Total   int64  `json:"total"`
}

// memberReportView is one member's participation report.
type memberReportView struct {
	ID       int64                                 `json:"id"`
	Name     string                                `json:"name"`
	Location string                                `json:"location,omitempty"`
	Prefixes []string                              `json:"prefixes,omitempty"`
	Counts   map[string]int64                      `json:"counts"`
	Types    map[string][]typeCountView            `json:"types"`
	Years    []yearCountView                       `json:"years"`
	Coverage map[string]map[string][]coverageView  `json:"coverage"`
}

// handleMembers serves the participation member search: ?q= matches ids,
// names and DOI prefixes; ?limit= caps the hits (default 20, max 100).
func (s *Server) handleMembers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "limit must be a positive number"})
			return
		}
		limit = n
	}
	if limit > 100 {
		limit = 100
	}

	hits, err := s.store.SearchMembers(r.Context(), q, limit)
	if err != nil {
		s.logf("GET /members: %v", err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error"})
		return
	}
	out := make([]memberHitView, 0, len(hits))
	for _, h := range hits {
		out = append(out, memberHitView{ID: h.ID, Name: h.Name, Records: h.Records})
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out})
}

// handleMember serves one member's participation report.
func (s *Server) handleMember(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "member id must be a number"})
		return
	}

	rep, err := s.store.MemberReport(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no participation data for member: " + r.PathValue("id")})
		return
	}
	if err != nil {
		s.logf("GET /members/%d: %v", id, err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error"})
		return
	}

	view := memberReportView{
		ID:       rep.ID,
		Name:     rep.Name,
		Location: rep.Location,
		Prefixes: rep.Prefixes,
		Counts:   rep.Counts,
		Types:    map[string][]typeCountView{},
		Years:    make([]yearCountView, 0, len(rep.Years)),
		Coverage: map[string]map[string][]coverageView{},
	}
	for period, ts := range rep.Types {
		for _, t := range ts {
			view.Types[period] = append(view.Types[period], typeCountView{Type: t.Type, Records: t.Records})
		}
	}
	for _, y := range rep.Years {
		view.Years = append(view.Years, yearCountView{Year: y.Year, Records: y.Records})
	}
	for period, byType := range rep.Coverage {
		inner := map[string][]coverageView{}
		for typ, scores := range byType {
			views := make([]coverageView, 0, len(scores))
			for _, sc := range scores {
				views = append(views, coverageView{Element: sc.Element, Present: sc.Present, Total: sc.Total})
			}
			inner[typ] = views
		}
		view.Coverage[period] = inner
	}
	writeJSON(w, http.StatusOK, view)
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
