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

func seedParticipation(t *testing.T, s *Server) {
	t.Helper()
	ctx := context.Background()
	recs := []vulcanus.ParticipationRecord{
		{Member: 140, Type: "journal-article", Year: 2024},
		{Member: 140, Type: "journal-article", Year: 2001},
	}
	recs[0].Coverage[0] = true // references
	runID, err := s.store.BeginRun(ctx, "participation", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := s.store.ReplaceParticipation(ctx, runID, recs, 2026); err != nil {
		t.Fatalf("replace participation: %v", err)
	}
	if err := s.store.ReplaceMembers(ctx, []vulcanus.Member{
		{ID: 140, Name: "Emerald", Location: "London, UK", Prefixes: "10.1108"},
	}); err != nil {
		t.Fatalf("replace members: %v", err)
	}
}

func TestMembersSearch(t *testing.T) {
	s := newTestServer(t)
	seedParticipation(t, s)

	code, body := get(t, s.Handler(), "/members")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	members, _ := body["members"].([]any)
	if len(members) != 1 {
		t.Fatalf("members = %v, want one", body["members"])
	}
	hit := members[0].(map[string]any)
	if hit["id"] != float64(140) || hit["name"] != "Emerald" || hit["records"] != float64(2) {
		t.Errorf("hit = %v, want 140 Emerald 2 records", hit)
	}

	code, body = get(t, s.Handler(), "/members?q=emeral")
	members, _ = body["members"].([]any)
	if code != http.StatusOK || len(members) != 1 {
		t.Errorf("name search = %d %v, want 200 with one member", code, body)
	}

	code, body = get(t, s.Handler(), "/members?q=nope")
	members, _ = body["members"].([]any)
	if code != http.StatusOK || len(members) != 0 {
		t.Errorf("no-match search = %d %v, want 200 with none", code, body)
	}

	code, _ = get(t, s.Handler(), "/members?limit=-1")
	if code != http.StatusBadRequest {
		t.Errorf("negative limit = %d, want 400", code)
	}
}

func TestMemberReport(t *testing.T) {
	s := newTestServer(t)
	seedParticipation(t, s)

	code, body := get(t, s.Handler(), "/members/140")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if body["name"] != "Emerald" || body["location"] != "London, UK" {
		t.Errorf("identity = %v, want Emerald / London, UK", body)
	}
	counts := body["counts"].(map[string]any)
	if counts["all"] != float64(2) || counts["current"] != float64(1) || counts["backfile"] != float64(1) {
		t.Errorf("counts = %v, want all 2, current 1, backfile 1", counts)
	}
	cov, ok := body["coverage"].(map[string]any)["all"].(map[string]any)["journal-article"].([]any)
	if !ok || len(cov) != len(vulcanus.CoverageElements) {
		t.Fatalf("coverage = %v, want %d elements", body["coverage"], len(vulcanus.CoverageElements))
	}
	for _, e := range cov {
		ev := e.(map[string]any)
		if ev["total"] != float64(2) {
			t.Errorf("coverage element %v has total != 2", ev)
		}
	}

	code, _ = get(t, s.Handler(), "/members/999")
	if code != http.StatusNotFound {
		t.Errorf("unknown member = %d, want 404", code)
	}

	code, _ = get(t, s.Handler(), "/members/abc")
	if code != http.StatusBadRequest {
		t.Errorf("non-numeric member = %d, want 400", code)
	}
}
