// Package server implements the Nexus HTTP service: it serves relationship
// data for a given CROID (both incoming and outgoing) as JSON.
//
// Reciprocal relationship pairs are stored as two directed edges (e.g.
// "A is-funded-by B" and "B funds A"). When listing the relationships of one
// CROID, the incoming phrasing of a pair is suppressed: the outgoing row
// already states the fact from the queried entity's perspective, and showing
// both would read as if the queried entity performed the inverse action.
package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"database/sql"

	"github.com/nexus/nexus/internal/store"
)

// Server is the Nexus HTTP service.
type Server struct {
	store *store.Store
	logf  func(format string, args ...any)
}

// New builds a Server backed by the given store.
func New(st *store.Store, logf func(format string, args ...any)) *Server {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Server{store: st, logf: logf}
}

// Handler returns the http.Handler exposing:
//
//	GET /croid/{croid}              -> relationships page (200) or 404; optional
//	                                   ?limit=&offset= paginate (limit 0 = all),
//	                                   the response carries the full total
//	GET /entity/{source}/{entity_id} -> the fulgora entity CROID the fetch resolved (200) or 404
//	GET /healthz                    -> liveness probe
//	GET /                           -> service banner
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleRoot)
	mux.HandleFunc("GET /croid/{croid}", s.handleCroid)
	mux.HandleFunc("GET /entity/{source}/{entity_id}", s.handleEntity)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	return withLogging(mux, s.logf)
}

// -- request / response types ------------------------------------------------

type relEntry struct {
	Croid        string          `json:"croid"`
	Relationship string          `json:"relationship"`
	RelatedCroid string          `json:"related_croid"`
	CreatedAt    string          `json:"created_at"`
	Evidence     json.RawMessage `json:"evidence,omitempty"`
}

// croidPage is one page of a CROID's relationships: the entries on this page,
// the full count nexus holds, and the window that was served.
type croidPage struct {
	Croid   string     `json:"croid"`
	Total   int        `json:"total"`
	Limit   int        `json:"limit"`
	Offset  int        `json:"offset"`
	Entries []relEntry `json:"entries"`
}

type errorBody struct {
	Error string `json:"error"`
}

// -- handlers ----------------------------------------------------------------

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"service":   "nexus",
		"endpoints": "GET /croid/{croid}, GET /entity/{source}/{entity_id}",
	})
}

type entityView struct {
	Source   string `json:"source"`
	EntityID string `json:"entity_id"`
	Croid    string `json:"croid"`
}

func (s *Server) handleEntity(w http.ResponseWriter, r *http.Request) {
	source := r.PathValue("source")
	entityID := r.PathValue("entity_id")
	croid, err := s.store.EntityCroid(r.Context(), source, entityID)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "entity not found"})
		return
	}
	if err != nil {
		s.logf("GET /entity/%s/%s: %v", source, entityID, err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error"})
		return
	}
	writeJSON(w, http.StatusOK, entityView{Source: source, EntityID: entityID, Croid: croid})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleCroid(w http.ResponseWriter, r *http.Request) {
	c := r.PathValue("croid")

	// Fetch relationships where this CROID is the source.
	outgoing, err := s.store.ListBySource(r.Context(), c)
	if err != nil && err != sql.ErrNoRows {
		s.logf("GET /croid/%s: list outgoing: %v", c, err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error"})
		return
	}

	// Fetch relationships where this CROID is the target.
	incoming, err := s.store.ListByTarget(r.Context(), c)
	if err != nil && err != sql.ErrNoRows {
		s.logf("GET /croid/%s: list incoming: %v", c, err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error"})
		return
	}

	// Check if the CROID exists and return 404 if absent.
	_, err = s.store.GetCroidMeta(r.Context(), c)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "croid not found"})
		return
	}

	limit, offset, bad := parseLimitOffset(r)
	if bad {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid limit or offset"})
		return
	}

	entries := toFlatEntries(c, outgoing, incoming)
	if entries == nil {
		entries = []relEntry{}
	}
	total := len(entries)
	if limit > 0 {
		if offset >= total {
			entries = []relEntry{}
		} else if end := offset + limit; end < total {
			entries = entries[offset:end]
		} else {
			entries = entries[offset:]
		}
	} else {
		offset = 0
	}
	writeJSON(w, http.StatusOK, croidPage{Croid: c, Total: total, Limit: limit, Offset: offset, Entries: entries})
}

// parseLimitOffset reads the optional ?limit= and ?offset= query parameters.
// A missing or zero limit means "no limit"; a negative or unparsable value is
// reported as bad so the caller can answer 400.
func parseLimitOffset(r *http.Request) (limit, offset int, bad bool) {
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, 0, true
		}
		limit = n
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, 0, true
		}
		offset = n
	}
	return limit, offset, false
}

// -- helpers -----------------------------------------------------------------

// reciprocalRelationship maps each relationship type to the type stating the
// same fact from the other side. Types without an entry (e.g.
// ror_affiliation) are one-directional and never suppressed.
var reciprocalRelationship = map[string]string{
	"is-funded-by":    "funds",
	"funds":           "is-funded-by",
	"is-retracted-by": "retracts",
	"retracts":        "is-retracted-by",
	"is-deposited-by": "deposits",
	"deposits":        "is-deposited-by",
}

func toFlatEntries(croid string, outgoing, incoming []store.Relationship) []relEntry {
	outKeys := make(map[string]bool, len(outgoing))
	for _, r := range outgoing {
		outKeys[r.Target+"\x00"+r.Relationship] = true
	}

	entries := make([]relEntry, 0, len(outgoing)+len(incoming))
	for _, r := range outgoing {
		entries = append(entries, relEntry{
			Croid:        croid,
			Relationship: r.Relationship,
			RelatedCroid: r.Target,
			CreatedAt:    r.CreatedAt.Format(time.RFC3339),
			Evidence:     evidenceRaw(r.Evidence),
		})
	}
	for _, r := range incoming {
		// Drop the incoming phrasing of a reciprocal pair: the outgoing
		// rows already carry it from this CROID's perspective.
		if rec, ok := reciprocalRelationship[r.Relationship]; ok && outKeys[r.Source+"\x00"+rec] {
			continue
		}
		entries = append(entries, relEntry{
			Croid:        croid,
			Relationship: r.Relationship,
			RelatedCroid: r.Source,
			CreatedAt:    r.CreatedAt.Format(time.RFC3339),
			Evidence:     evidenceRaw(r.Evidence),
		})
	}
	return entries
}

// evidenceRaw returns s as a JSON object for the response, or nil when s is
// empty or not valid JSON (so one malformed row cannot break the endpoint).
func evidenceRaw(s string) json.RawMessage {
	if s == "" || !json.Valid([]byte(s)) {
		return nil
	}
	return json.RawMessage(s)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":"marshal failed"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func withLogging(next http.Handler, logf func(string, ...any)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if logf != nil {
			logf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}
