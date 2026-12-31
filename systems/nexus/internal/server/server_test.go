package server_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nexus/nexus/internal/db"
	"github.com/nexus/nexus/internal/migrate"
	"github.com/nexus/nexus/internal/server"
	"github.com/nexus/nexus/internal/store"
	_ "modernc.org/sqlite"
)

func openNexusStore(t *testing.T, path string) *store.Store {
	t.Helper()
	conn, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	conn.SetMaxOpenConns(1)
	if err := migrate.Apply(context.Background(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := store.New(conn, db.New(conn))
	if err != nil {
		t.Fatalf("store new: %v", err)
	}
	return s
}

type relEntry struct {
	Croid        string          `json:"croid"`
	Relationship string          `json:"relationship"`
	RelatedCroid string          `json:"related_croid"`
	CreatedAt    string          `json:"created_at"`
	Evidence     json.RawMessage `json:"evidence,omitempty"`
}

type croidPage struct {
	Croid   string     `json:"croid"`
	Total   int        `json:"total"`
	Limit   int        `json:"limit"`
	Offset  int        `json:"offset"`
	Entries []relEntry `json:"entries"`
}

func TestHandleCroid_404(t *testing.T) {
	tmpDir := t.TempDir()
	st := openNexusStore(t, tmpDir+"/nexus.db")

	srv := server.New(st, nil)
	handler := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/croid/nonexistent", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}

	if !json.Valid(rec.Body.Bytes()) {
		t.Fatal("expected valid JSON response")
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("parse JSON: %v", err)
	}
	if body["error"] != "croid not found" {
		t.Fatalf("expected 'croid not found', got %v", body["error"])
	}
}

func TestHandleCroid_WithData(t *testing.T) {
	tmpDir := t.TempDir()
	st := openNexusStore(t, tmpDir+"/nexus.db")

	ctx := context.Background()

	// Insert a couple of relationships.
	croidA := "testcroidaaaaaaaaaaaaaaaaaaaaaaaaaa"
	croidB := "testcroidbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	croidC := "testcroidcccccccccccccccccccccccccccc"

	_, _, err := st.Insert(ctx, store.Relationship{
		Source:       croidA,
		Target:       croidB,
		Relationship: "cites",
		Evidence:     `{"source":"nauvis","dataset_version":"1.0"}`,
	})
	if err != nil {
		t.Fatalf("insert cites: %v", err)
	}

	_, _, err = st.Insert(ctx, store.Relationship{
		Source:       croidB,
		Target:       croidA,
		Relationship: "cited-by",
	})
	if err != nil {
		t.Fatalf("insert cited-by: %v", err)
	}

	// Malformed evidence must not break the endpoint; it is omitted.
	_, _, err = st.Insert(ctx, store.Relationship{
		Source:       croidA,
		Target:       croidC,
		Relationship: "supplements",
		Evidence:     "not json",
	})
	if err != nil {
		t.Fatalf("insert supplements: %v", err)
	}

	srv := server.New(st, nil)
	handler := srv.Handler()

	// GET /croid/<croidA>
	req := httptest.NewRequest(http.MethodGet, "/croid/"+croidA, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var page croidPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("parse JSON: %v", err)
	}
	entries := page.Entries

	if page.Total != 3 {
		t.Fatalf("expected total 3, got %d", page.Total)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}

	// All entries should reference the queried CROID.
	for i, e := range entries {
		if e.Croid != croidA {
			t.Fatalf("entry %d: croid = %q, want %q", i, e.Croid, croidA)
		}
	}

	// Verify the two outgoing and one incoming relationships are present.
	rels := make(map[string]string)     // relationship -> other croid
	evidence := make(map[string]string) // relationship -> evidence JSON ("" if absent)
	for _, e := range entries {
		rels[e.Relationship] = e.RelatedCroid
		evidence[e.Relationship] = string(e.Evidence)
	}
	if rels["cites"] != croidB {
		t.Fatalf("expected cites -> %q, got %q", croidB, rels["cites"])
	}
	if rels["supplements"] != croidC {
		t.Fatalf("expected supplements -> %q, got %q", croidC, rels["supplements"])
	}
	if rels["cited-by"] != croidB {
		t.Fatalf("expected cited-by from %q, got %q", croidB, rels["cited-by"])
	}

	// Valid evidence is exposed; malformed and absent evidence are omitted.
	if evidence["cites"] != `{"source":"nauvis","dataset_version":"1.0"}` {
		t.Fatalf("cites evidence = %q, want the source JSON", evidence["cites"])
	}
	if evidence["supplements"] != "" {
		t.Fatalf("supplements evidence = %q, want omitted (malformed)", evidence["supplements"])
	}
	if evidence["cited-by"] != "" {
		t.Fatalf("cited-by evidence = %q, want omitted (absent)", evidence["cited-by"])
	}
}

func TestHandleCroid_Pagination(t *testing.T) {
	tmpDir := t.TempDir()
	st := openNexusStore(t, tmpDir+"/nexus.db")
	ctx := context.Background()

	croid := "testcroidaaaaaaaaaaaaaaaaaaaaaaaaaa"
	// Five outgoing edges; ids order the list deterministically.
	for i := 0; i < 5; i++ {
		target := fmt.Sprintf("testcroidother%018d", i)
		if _, _, err := st.Insert(ctx, store.Relationship{Source: croid, Target: target, Relationship: "cites"}); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}

	srv := server.New(st, nil)
	handler := srv.Handler()

	get := func(query string) croidPage {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/croid/"+croid+"?"+query, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var page croidPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("parse JSON: %v", err)
		}
		return page
	}

	if page := get(""); page.Total != 5 || len(page.Entries) != 5 || page.Offset != 0 {
		t.Errorf("no params: total = %d, entries = %d, offset = %d; want 5/5/0", page.Total, len(page.Entries), page.Offset)
	}
	if page := get("limit=2"); page.Total != 5 || len(page.Entries) != 2 || page.Limit != 2 || page.Offset != 0 {
		t.Errorf("limit=2: total = %d, entries = %d, limit = %d, offset = %d; want 5/2/2/0", page.Total, len(page.Entries), page.Limit, page.Offset)
	}
	if page := get("limit=2&offset=4"); page.Total != 5 || len(page.Entries) != 1 || page.Offset != 4 {
		t.Errorf("limit=2&offset=4: total = %d, entries = %d, offset = %d; want 5/1/4", page.Total, len(page.Entries), page.Offset)
	}
	if page := get("limit=2&offset=5"); page.Total != 5 || len(page.Entries) != 0 {
		t.Errorf("limit=2&offset=5: total = %d, entries = %d; want 5/0", page.Total, len(page.Entries))
	}
	// Consecutive pages do not overlap.
	first, second := get("limit=2&offset=0"), get("limit=2&offset=2")
	if first.Entries[1].RelatedCroid == second.Entries[0].RelatedCroid {
		t.Errorf("page boundary: both pages carry %q", first.Entries[1].RelatedCroid)
	}
}

func TestHandleCroid_BadPageParams(t *testing.T) {
	tmpDir := t.TempDir()
	st := openNexusStore(t, tmpDir+"/nexus.db")
	ctx := context.Background()

	croid := "testcroidaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, _, err := st.Insert(ctx, store.Relationship{Source: croid, Target: "testcroidbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Relationship: "cites"}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	srv := server.New(st, nil)
	handler := srv.Handler()

	for _, query := range []string{"limit=abc", "limit=-1", "offset=-1", "offset=x"} {
		req := httptest.NewRequest(http.MethodGet, "/croid/"+croid+"?"+query, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", query, rec.Code)
		}
	}
}

func TestHandleRoot(t *testing.T) {
	tmpDir := t.TempDir()
	st := openNexusStore(t, tmpDir+"/nexus.db")

	srv := server.New(st, nil)
	handler := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("parse JSON: %v", err)
	}
	if body["service"] != "nexus" {
		t.Fatalf("expected service nexus, got %q", body["service"])
	}
}

func TestHandleHealth(t *testing.T) {
	tmpDir := t.TempDir()
	st := openNexusStore(t, tmpDir+"/nexus.db")

	srv := server.New(st, nil)
	handler := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("parse JSON: %v", err)
	}
	if body["status"] != "ok" {
		t.Fatalf("expected status ok, got %q", body["status"])
	}
}

func TestHandleCroid_ReciprocalSuppression(t *testing.T) {
	tmpDir := t.TempDir()
	st := openNexusStore(t, tmpDir+"/nexus.db")
	ctx := context.Background()

	article := "testcroidaaaaaaaaaaaaaaaaaaaaaaaaaa"
	org := "testcroidbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	work := "testcroidcccccccccccccccccccccccccc"
	member := "testcroiddddddddddddddddddddddddddd"

	// The fact "the article is funded by the org" is stored as a pair.
	if _, _, err := st.Insert(ctx, store.Relationship{Source: article, Target: org, Relationship: "is-funded-by"}); err != nil {
		t.Fatalf("insert is-funded-by: %v", err)
	}
	if _, _, err := st.Insert(ctx, store.Relationship{Source: org, Target: article, Relationship: "funds"}); err != nil {
		t.Fatalf("insert funds: %v", err)
	}
	// A one-directional relationship.
	if _, _, err := st.Insert(ctx, store.Relationship{Source: article, Target: org, Relationship: "ror_affiliation"}); err != nil {
		t.Fatalf("insert ror_affiliation: %v", err)
	}
	// The fact "the work is deposited by the member" is stored as a pair.
	if _, _, err := st.Insert(ctx, store.Relationship{Source: work, Target: member, Relationship: "is-deposited-by"}); err != nil {
		t.Fatalf("insert is-deposited-by: %v", err)
	}
	if _, _, err := st.Insert(ctx, store.Relationship{Source: member, Target: work, Relationship: "deposits"}); err != nil {
		t.Fatalf("insert deposits: %v", err)
	}

	srv := server.New(st, nil)
	handler := srv.Handler()

	get := func(croid string) map[string]string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/croid/"+croid, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var page croidPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("parse JSON: %v", err)
		}
		entries := page.Entries
		rels := make(map[string]string, len(entries))
		for _, e := range entries {
			rels[e.Relationship] = e.RelatedCroid
		}
		return rels
	}

	// The article page states the fact from the article's perspective.
	rels := get(article)
	if rels["is-funded-by"] != org {
		t.Errorf("article: is-funded-by = %q, want %q", rels["is-funded-by"], org)
	}
	if _, ok := rels["funds"]; ok {
		t.Error("article: the funds phrasing should be suppressed")
	}
	if rels["ror_affiliation"] != org {
		t.Errorf("article: ror_affiliation = %q, want %q", rels["ror_affiliation"], org)
	}

	// The org page states the fact from the org's perspective.
	rels = get(org)
	if rels["funds"] != article {
		t.Errorf("org: funds = %q, want %q", rels["funds"], article)
	}
	if _, ok := rels["is-funded-by"]; ok {
		t.Error("org: the is-funded-by phrasing should be suppressed")
	}
	if rels["ror_affiliation"] != article {
		t.Errorf("org: ror_affiliation = %q, want %q (one-directional, kept)", rels["ror_affiliation"], article)
	}

	// The work page states the fact from the work's perspective.
	rels = get(work)
	if rels["is-deposited-by"] != member {
		t.Errorf("work: is-deposited-by = %q, want %q", rels["is-deposited-by"], member)
	}
	if _, ok := rels["deposits"]; ok {
		t.Error("work: the deposits phrasing should be suppressed")
	}

	// The member page states the fact from the member's perspective.
	rels = get(member)
	if rels["deposits"] != work {
		t.Errorf("member: deposits = %q, want %q", rels["deposits"], work)
	}
	if _, ok := rels["is-deposited-by"]; ok {
		t.Error("member: the is-deposited-by phrasing should be suppressed")
	}
}

func TestHandleEntity(t *testing.T) {
	tmpDir := t.TempDir()
	st := openNexusStore(t, tmpDir+"/nexus.db")
	ctx := context.Background()

	const memberCroid = "testcroideeeeeeeeeeeeeeeeeeeeeeee"
	if err := st.ReplaceEntityCroids(ctx, "member_info", map[string]string{"140": memberCroid}); err != nil {
		t.Fatalf("ReplaceEntityCroids: %v", err)
	}

	srv := server.New(st, nil)
	handler := srv.Handler()

	get := func(path string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("parse JSON: %v", err)
		}
		return rec.Code, body
	}

	code, body := get("/entity/member_info/140")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if body["source"] != "member_info" || body["entity_id"] != "140" || body["croid"] != memberCroid {
		t.Errorf("body = %v, want member_info/140/%s", body, memberCroid)
	}

	code, body = get("/entity/member_info/999999")
	if code != http.StatusNotFound {
		t.Fatalf("unknown entity: status = %d, want 404", code)
	}
	if body["error"] != "entity not found" {
		t.Errorf("unknown entity error = %v, want 'entity not found'", body["error"])
	}
}
