package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testCroid       = "SqZexjYKBxxnUh5jmFvNSpYGlsaCQ2m7"
	datasetCroid    = "YjK-YbgGERAeAntNFzsMz-Qw56BJfVeG"
	entityCroid     = "OZFf9vBJ7b5zHKUhVleUsf5TbZzb0sXQ"
	retractionCroid = "retractioncroidxxxxxxxxxxxxxxxxx"
)

const (
	aquiloBody = `{"croid":"` + testCroid + `","doi":"10.1000/xyz","record":"{\"title\":[\"A Study of Things\"],\"author\":[{\"given\":\"Ada\",\"family\":\"Lovelace\"}],\"container-title\":[\"Journal of Testing\"],\"issued\":{\"date-parts\":[[2024,3,5]]}}","funder_names":["NSF"],"affiliation_names":["Example University"]}`
	glebaBody  = `{"croid":"` + testCroid + `","doi":"10.1000/xyz","cited_by":5}`
	nexusBody  = `[{"croid":"` + testCroid + `","relationship":"funded_by","related_croid":"ROR1","created_at":"2024-01-02T03:04:05Z"}]`

	datasetBody = `{"croid":"` + datasetCroid + `","source":"ror","version":"2.17","collected_at":"2026-12-29T16:00:49Z","initial_input":"ror/initial_input/in.zip","output":"ror/output/ror-2.17.json"}`
	datasetRels = `[{"croid":"` + datasetCroid + `","relationship":"funds","related_croid":"` + testCroid + `","created_at":"2026-12-29T16:08:51Z"}]`

	entityBody = `{"croid":"` + entityCroid + `","source":"ror","entity_id":"https://ror.org/01gb56c55","name":"Fondazione Cariplo","country":"IT","status":"active"}`
	entityRels = `[{"croid":"` + entityCroid + `","relationship":"funds","related_croid":"` + testCroid + `","created_at":"2026-12-31T11:15:02Z"}]`

	retractionBody = `{"croid":"` + retractionCroid + `","source":"retractionwatch","entity_id":"10.1016/j.jcv.2024.106123"}`
	retractionRels = `[{"croid":"` + retractionCroid + `","relationship":"retracts","related_croid":"` + testCroid + `","created_at":"2026-12-31T11:15:02Z"}]`
)

// stubUpstream serves body at status for any path with the given prefix and
// returns its base URL.
func stubUpstream(t *testing.T, prefix string, status int, body string) string {
	t.Helper()
	return stubHandler(t, func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, prefix) {
			return false
		}
		writeStub(w, status, body)
		return true
	})
}

// aquiloStub serves the article endpoint at (croidStatus, croidBody), the
// dataset endpoint at (dsStatus, dsBody), and the entity endpoint at
// (entStatus, entBody).
func aquiloStub(t *testing.T, croidStatus int, croidBody string, dsStatus int, dsBody string, entStatus int, entBody string) string {
	t.Helper()
	return stubHandler(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.HasPrefix(r.URL.Path, "/croid/"):
			writeStub(w, croidStatus, croidBody)
		case strings.HasPrefix(r.URL.Path, "/dataset/"):
			writeStub(w, dsStatus, dsBody)
		case strings.HasPrefix(r.URL.Path, "/entity/"):
			writeStub(w, entStatus, entBody)
		default:
			return false
		}
		return true
	})
}

func stubHandler(t *testing.T, fn func(http.ResponseWriter, *http.Request) bool) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fn(w, r) {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func writeStub(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func newTestServerConfig(t *testing.T, cfg Config) *Server {
	t.Helper()
	srv, err := New(cfg, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return srv
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	return newTestServerConfig(t, Config{
		AquiloURL: aquiloStub(t, http.StatusOK, aquiloBody, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusNotFound, `{"error":"entity not found"}`),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusOK, glebaBody),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusOK, nexusBody),
	})
}

func do(t *testing.T, srv *Server, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestHealth(t *testing.T) {
	rec := do(t, newTestServer(t), http.MethodGet, "/healthz")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("status = %q, want ok", body["status"])
	}
}

func TestHome(t *testing.T) {
	rec := do(t, newTestServer(t), http.MethodGet, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"<title>Pomus</title>",
		`action="/croid"`,
		`name="croid"`,
		"Test examples",
		"/croid/_NuKI31J0Nz5g42odvXxHtsV8vXnzM7a",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("home page missing %q", want)
		}
	}
}

func TestCroidPage(t *testing.T) {
	rec := do(t, newTestServer(t), http.MethodGet, "/croid/"+testCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), testCroid) {
		t.Error("croid page does not echo the croid")
	}
}

func TestCroidPageWired(t *testing.T) {
	rec := do(t, newTestServer(t), http.MethodGet, "/croid/"+testCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"A Study of Things",
		"Lovelace, Ada",
		"Journal of Testing",
		"2024-03-05",
		"10.1000/xyz",
		"NSF",
		"Example University",
		"Cited by <strong>5</strong>",
		"funded_by",
		`href="/croid/ROR1"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page missing %q", want)
		}
	}
}

func TestRelationshipsProvenance(t *testing.T) {
	// One edge carries provenance evidence; the other carries none.
	nexusWithProv := `[{"croid":"` + testCroid + `","relationship":"is-funded-by","related_croid":"ROR1","created_at":"2024-01-02T03:04:05Z","evidence":{"source":"ror","dataset_version":"2.17","dataset_croid":"` + datasetCroid + `"}},` +
		`{"croid":"` + testCroid + `","relationship":"ror_affiliation","related_croid":"ROR2","created_at":"2024-01-02T03:04:05Z"}]`
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusOK, aquiloBody, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusNotFound, `{"error":"entity not found"}`),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusOK, glebaBody),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusOK, nexusWithProv),
	}
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+testCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"Derived from",
		`href="/croid/` + datasetCroid + `"`,
		"ror 2.17",
		"<td>—</td>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page missing %q", want)
		}
	}
}

func TestDatasetPage(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusOK, datasetBody, http.StatusNotFound, `{"error":"entity not found"}`),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, `{"error":"not found"}`),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusOK, datasetRels),
	}
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+datasetCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"<title>Dataset " + datasetCroid,
		"<h1>Dataset",
		"ror",
		"2.17",
		"2026-12-29T16:00:49Z",
		"ror/output/ror-2.17.json",
		"funds",
		`href="/croid/` + testCroid + `"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("dataset page missing %q", want)
		}
	}
	if strings.Contains(html, "Cited by") {
		t.Error("dataset page should not have a statistics section")
	}
	if strings.Contains(html, "not found") {
		t.Error("dataset page should not show not-found notices")
	}
}

func TestEntityPage(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusOK, entityBody),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, `{"error":"not found"}`),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusOK, entityRels),
	}
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+entityCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"<title>Fondazione Cariplo · Entity " + entityCroid,
		"<h1>Fondazione Cariplo",
		"ROR ID",
		`href="https://ror.org/01gb56c55"`,
		"<dt>Country</dt><dd>IT</dd>",
		"<dt>Status</dt><dd>active</dd>",
		"funds",
		`href="/croid/` + testCroid + `"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("entity page missing %q", want)
		}
	}
	if strings.Contains(html, "Cited by") {
		t.Error("entity page should not have a statistics section")
	}
	if strings.Contains(html, "not found") {
		t.Error("entity page should not show not-found notices")
	}
}

func TestEntityPageRetractionNotice(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusOK, retractionBody),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, `{"error":"not found"}`),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusOK, retractionRels),
	}
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+retractionCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"<title>Entity " + retractionCroid,
		"<h1>Entity",
		"Retraction DOI",
		`href="https://doi.org/10.1016/j.jcv.2024.106123"`,
		"retracts",
		`href="/croid/` + testCroid + `"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("retraction notice page missing %q", want)
		}
	}
	if strings.Contains(html, "ROR ID") {
		t.Error("retraction notice page should not show a ROR ID")
	}
}

func TestCroidUpstreamDown(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusInternalServerError, "", http.StatusInternalServerError, "", http.StatusInternalServerError, ""),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusInternalServerError, ""),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusInternalServerError, ""),
	}
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+testCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if n := strings.Count(rec.Body.String(), "unavailable"); n != 3 {
		t.Errorf("unavailable notices = %d, want 3", n)
	}
}

func TestCroidAquiloNotFound(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusNotFound, `{"error":"entity not found"}`),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusOK, glebaBody),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusOK, nexusBody),
	}
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+testCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	if !strings.Contains(html, "aquilo holds no record") {
		t.Error("metadata section does not report the missing record")
	}
	if !strings.Contains(html, "Cited by <strong>5</strong>") {
		t.Error("statistics section should still render when only aquilo 404s")
	}
}

func TestCroidEscaping(t *testing.T) {
	rec := do(t, newTestServer(t), http.MethodGet, "/croid/%3Cb%3E")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<b>") {
		t.Error("croid is not escaped in the page")
	}
	if !strings.Contains(body, "&lt;b&gt;") {
		t.Error("escaped croid missing from the page")
	}
}

func TestCroidRedirect(t *testing.T) {
	rec := do(t, newTestServer(t), http.MethodGet, "/croid?croid=abc123")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/croid/abc123" {
		t.Errorf("Location = %q, want /croid/abc123", got)
	}

	rec = do(t, newTestServer(t), http.MethodGet, "/croid")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "/" {
		t.Errorf("Location = %q, want /", got)
	}
}

func TestNotFound(t *testing.T) {
	rec := do(t, newTestServer(t), http.MethodGet, "/nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Not found") {
		t.Error("404 page missing its heading")
	}
}

func TestStatic(t *testing.T) {
	srv := newTestServer(t)
	for target, ct := range map[string]string{
		"/static/pomus.css": "text/css",
		"/static/htmx.js":   "javascript",
	} {
		rec := do(t, srv, http.MethodGet, target)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", target, rec.Code)
			continue
		}
		got := rec.Header().Get("Content-Type")
		if !strings.Contains(got, ct) {
			t.Errorf("%s: Content-Type = %q, want it to contain %q", target, got, ct)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("%s: empty body", target)
		}
	}
}
