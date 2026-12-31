package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/nexus/gleba/internal/vulcanus"
)

// newTestServer returns a Server over a fresh registry seeded with one
// citation statistic.
func newTestServer(t *testing.T) *Server {
	t.Helper()
	ctx := context.Background()
	s, err := New(ctx, filepath.Join(t.TempDir(), "gleba.db"), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	runID, err := s.store.BeginRun(ctx, "citations", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := s.store.ReplaceCitations(ctx, runID, []vulcanus.Citation{
		{Doi: "10.1/a", Croid: "croid-a", CitedBy: 5},
	}); err != nil {
		t.Fatalf("replace citations: %v", err)
	}
	if err := s.store.FinishRun(ctx, runID, 1); err != nil {
		t.Fatalf("finish run: %v", err)
	}
	return s
}

func get(t *testing.T, hs http.Handler, path string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	hs.ServeHTTP(rec, req)
	var body map[string]any
	if len(rec.Body.Bytes()) > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
	}
	return rec.Code, body
}

func TestStatsByCroid(t *testing.T) {
	s := newTestServer(t)
	code, body := get(t, s.Handler(), "/stats/croid-a")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %v)", code, body)
	}
	if body["croid"] != "croid-a" || body["doi"] != "10.1/a" {
		t.Errorf("body = %v, want croid-a / 10.1/a", body)
	}
	if body["cited_by"] != float64(5) {
		t.Errorf("cited_by = %v, want 5", body["cited_by"])
	}
	if _, ok := body["run"]; ok {
		t.Errorf("body exposes internal run id: %v", body)
	}
}

func TestStatsUnknownCroid(t *testing.T) {
	s := newTestServer(t)
	code, body := get(t, s.Handler(), "/stats/unknown")
	if code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", code)
	}
	if _, ok := body["error"].(string); !ok {
		t.Errorf("body = %v, want an error object", body)
	}
}

func TestHealthz(t *testing.T) {
	s := newTestServer(t)
	code, body := get(t, s.Handler(), "/healthz")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if body["status"] != "ok" {
		t.Errorf("body = %v, want status ok", body)
	}
}

func TestRoot(t *testing.T) {
	s := newTestServer(t)
	code, body := get(t, s.Handler(), "/")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if body["service"] != "gleba" {
		t.Errorf("body = %v, want service gleba", body)
	}
}
