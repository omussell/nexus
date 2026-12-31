package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

const (
	testCroid       = "SqZexjYKBxxnUh5jmFvNSpYGlsaCQ2m7"
	datasetCroid    = "YjK-YbgGERAeAntNFzsMz-Qw56BJfVeG"
	entityCroid     = "OZFf9vBJ7b5zHKUhVleUsf5TbZzb0sXQ"
	retractionCroid = "retractioncroidxxxxxxxxxxxxxxxxx"
	memberCroid     = "FWr7wRaALiGLEVa-NNkA42UXijRNvlSf"
)

const (
	aquiloBody = `{"croid":"` + testCroid + `","doi":"10.1000/xyz","record":"{\"title\":[\"A Study of Things\"],\"author\":[{\"given\":\"Ada\",\"family\":\"Lovelace\"}],\"container-title\":[\"Journal of Testing\"],\"issued\":{\"date-parts\":[[2024,3,5]]}}","funder_names":["NSF"],"affiliation_names":["Example University"]}`
	glebaBody  = `{"croid":"` + testCroid + `","doi":"10.1000/xyz","cited_by":5}`
	nexusBody  = `{"total":1,"entries":[{"croid":"` + testCroid + `","relationship":"funded_by","related_croid":"ROR1","created_at":"2024-01-02T03:04:05Z"}]}`

	datasetBody = `{"croid":"` + datasetCroid + `","source":"ror","version":"2.17","collected_at":"2026-12-29T16:00:49Z","initial_input":"ror/initial_input/in.zip","output":"ror/output/ror-2.17.json"}`
	datasetRels = `{"total":1,"entries":[{"croid":"` + datasetCroid + `","relationship":"funds","related_croid":"` + testCroid + `","created_at":"2026-12-29T16:08:51Z"}]}`

	entityBody = `{"croid":"` + entityCroid + `","source":"ror","entity_id":"https://ror.org/01gb56c55","name":"Fondazione Cariplo","country":"IT","status":"active"}`
	entityRels = `{"total":1,"entries":[{"croid":"` + entityCroid + `","relationship":"funds","related_croid":"` + testCroid + `","created_at":"2026-12-31T11:15:02Z"}]}`

	retractionBody = `{"croid":"` + retractionCroid + `","source":"retractionwatch","entity_id":"10.1016/j.jcv.2024.106123"}`
	retractionRels = `{"total":1,"entries":[{"croid":"` + retractionCroid + `","relationship":"retracts","related_croid":"` + testCroid + `","created_at":"2026-12-31T11:15:02Z"}]}`

	memberBody = `{"croid":"` + memberCroid + `","source":"member_info","entity_id":"140","name":"Emerald"}`
	memberRels = `{"total":1,"entries":[{"croid":"` + memberCroid + `","relationship":"deposits","related_croid":"` + testCroid + `","created_at":"2026-12-31T11:15:02Z"}]}`

	membersBody = `{"members":[{"id":140,"name":"Emerald","records":14362},{"id":78,"name":"Elsevier BV","records":4471}]}`
	reportBody  = `{"id":140,"name":"Emerald","location":"Leeds, United Kingdom","prefixes":["10.1108","10.1680"],` +
		`"counts":{"all":14362,"current":100,"backfile":14262},` +
		`"types":{"all":[{"type":"journal-article","records":14362},{"type":"peer-review","records":5}],` +
		`"current":[{"type":"journal-article","records":100},{"type":"peer-review","records":3}],` +
		`"backfile":[{"type":"journal-article","records":14262},{"type":"peer-review","records":2}]},` +
		`"years":[{"year":2024,"records":100},{"year":2001,"records":50}],` +
		`"coverage":{"all":{"journal-article":[{"element":"abstracts","present":100,"total":14362},{"element":"references","present":14000,"total":14362}],` +
		`"peer-review":[{"element":"affiliations","present":5,"total":5}]},` +
		`"current":{"journal-article":[{"element":"references","present":90,"total":100},{"element":"abstracts","present":50,"total":100}]},` +
		`"backfile":{"journal-article":[{"element":"references","present":13910,"total":14262}]}}}`
)

// glebaStub serves the citation statistic at /stats/, the member search at
// /members, and the member report at /members/{id}.
func glebaStub(t *testing.T, statsStatus int, statsBody string, membersStatus int, membersBody string, reportStatus int, reportBody string) string {
	t.Helper()
	return stubHandler(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.HasPrefix(r.URL.Path, "/stats/"):
			writeStub(w, statsStatus, statsBody)
		case r.URL.Path == "/members":
			writeStub(w, membersStatus, membersBody)
		case strings.HasPrefix(r.URL.Path, "/members/"):
			writeStub(w, reportStatus, reportBody)
		default:
			return false
		}
		return true
	})
}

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

// croidStub serves identity resolutions: each key is the decoded path after
// /identity/ ("cro_type/system/cro_value", DOIs and ROR URLs decoded) and the
// value the CROID to answer with; an identity absent from the map 404s.
func croidStub(t *testing.T, resolutions map[string]string) string {
	t.Helper()
	return stubHandler(t, func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/identity/") {
			return false
		}
		croid, ok := resolutions[strings.TrimPrefix(r.URL.Path, "/identity/")]
		if !ok {
			writeStub(w, http.StatusNotFound, `{"error":"identity not found"}`)
			return true
		}
		writeStub(w, http.StatusOK, `{"croid":"`+croid+`"}`)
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
		CroidURL:  croidStub(t, nil),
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
		"<code>_NuKI31J0Nz5g42odvXxHtsV8vXnzM7a</code>",
		// The identifier lookup list below the CROID search.
		"<h2>Look up by identifier</h2>",
		`action="/lookup"`,
		`name="type" value="doi"`,
		`name="type" value="ror"`,
		`name="type" value="member"`,
		`name="type" value="retraction"`,
		">DOI</label>",
		">ROR ID</label>",
		">Member ID</label>",
		">Retraction DOI</label>",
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
	html := rec.Body.String()
	if !strings.Contains(html, testCroid) {
		t.Error("croid page does not echo the croid")
	}
	for _, want := range []string{
		"<h1>Article</h1>",
		`<h2 class="croid-sub">CROID: <a href="/croid/` + testCroid + `"><code>` + testCroid + `</code></a></h2>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page missing %q", want)
		}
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
	nexusWithProv := `{"total":2,"entries":[` +
		`{"croid":"` + testCroid + `","relationship":"is-funded-by","related_croid":"ROR1","created_at":"2024-01-02T03:04:05Z","evidence":{"source":"ror","dataset_version":"2.17","dataset_croid":"` + datasetCroid + `"}},` +
		`{"croid":"` + testCroid + `","relationship":"ror_affiliation","related_croid":"ROR2","created_at":"2024-01-02T03:04:05Z"}]}`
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
		"ROR 2.17",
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
		"<h1>ROR</h1>",
		"<h2 class=\"croid-sub\">CROID: <a href=\"/croid/" + entityCroid + "\"><code>" + entityCroid + "</code></a></h2>",
		"<dt>Source</dt><dd>ROR</dd>",
		"<dt>Name</dt><dd>Fondazione Cariplo</dd>",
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
		"<h1>Retraction</h1>",
		"<h2 class=\"croid-sub\">CROID: <a href=\"/croid/" + retractionCroid + "\"><code>" + retractionCroid + "</code></a></h2>",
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

func TestMemberEntityPage(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusOK, memberBody),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, `{"error":"not found"}`),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusOK, memberRels),
	}
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+memberCroid)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"<title>Emerald · Entity " + memberCroid,
		"<h1>Member</h1>",
		"<h2 class=\"croid-sub\">CROID: <a href=\"/croid/" + memberCroid + "\"><code>" + memberCroid + "</code></a></h2>",
		"<dt>Source</dt><dd>Crossref members</dd>",
		"<dt>Name</dt><dd>Emerald</dd>",
		"<dt>Member ID</dt>",
		`<a href="/members/140">140</a>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("member entity page missing %q", want)
		}
	}
	if !strings.Contains(html, "deposits") {
		t.Error("member entity page should list its deposits relationships")
	}
	if strings.Contains(html, "ROR ID") {
		t.Error("member entity page should not show a ROR ID")
	}
}

func TestRelationshipsPagination(t *testing.T) {
	// Nexus holds 25 deposits edges; the table shows relsPageSize per page.
	const total = 25
	edges := make([]string, 0, total)
	for i := 0; i < total; i++ {
		edges = append(edges, fmt.Sprintf(`{"croid":"%s","relationship":"deposits","related_croid":"w%029d","created_at":"2026-12-31T11:15:02Z"}`, memberCroid, i))
	}
	nexusURL := stubHandler(t, func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/croid/") {
			return false
		}
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		if limit <= 0 || offset > total {
			limit = total
		}
		end := offset + limit
		if end > total {
			end = total
		}
		writeStub(w, http.StatusOK, `{"total":`+strconv.Itoa(total)+`,"entries":[`+strings.Join(edges[offset:end], ",")+`]}`)
		return true
	})
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusOK, memberBody),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, `{"error":"not found"}`),
		NexusURL:  nexusURL,
	}

	page1 := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+memberCroid)
	html := page1.Body.String()
	for _, want := range []string{
		"Showing 1–20 of 25.",
		`href="?page=2"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page 1 missing %q", want)
		}
	}
	if n := strings.Count(html, `class="off"`); n != 2 {
		t.Errorf("page 1 disabled buttons = %d, want 2 (first, previous)", n)
	}
	if !strings.Contains(html, `href="?page=2"`) {
		t.Error("page 1 should offer next and last links pointing at page 2")
	}
	if n := strings.Count(html, "<td>deposits</td>"); n != 20 {
		t.Errorf("page 1 rows = %d, want 20", n)
	}

	page2 := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/croid/"+memberCroid+"?page=2")
	html = page2.Body.String()
	for _, want := range []string{
		"Showing 21–25 of 25.",
		`href="?page=1"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page 2 missing %q", want)
		}
	}
	if !strings.Contains(html, `href="?page=1"`) {
		t.Error("page 2 should offer first and previous links")
	}
	if n := strings.Count(html, `class="off"`); n != 2 {
		t.Errorf("page 2 disabled buttons = %d, want 2 (next, last)", n)
	}
	if n := strings.Count(html, "<td>deposits</td>"); n != 5 {
		t.Errorf("page 2 rows = %d, want 5", n)
	}
}

func TestRelationshipsHxPartial(t *testing.T) {
	// An HTMX swap answers with the partial alone: no page shell, so the
	// browser keeps its scroll position.
	const total = 25
	edges := make([]string, 0, total)
	for i := 0; i < total; i++ {
		edges = append(edges, fmt.Sprintf(`{"croid":"%s","relationship":"deposits","related_croid":"w%029d","created_at":"2026-12-31T11:15:02Z"}`, memberCroid, i))
	}
	nexusURL := stubHandler(t, func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/croid/") {
			return false
		}
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		if limit <= 0 || offset > total {
			limit = total
		}
		end := offset + limit
		if end > total {
			end = total
		}
		writeStub(w, http.StatusOK, `{"total":`+strconv.Itoa(total)+`,"entries":[`+strings.Join(edges[offset:end], ",")+`]}`)
		return true
	})
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusOK, memberBody),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, `{"error":"not found"}`),
		NexusURL:  nexusURL,
	}

	req := httptest.NewRequest(http.MethodGet, "/croid/"+memberCroid+"?page=2", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	newTestServerConfig(t, cfg).Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	if strings.Contains(html, "<!DOCTYPE") {
		t.Error("HX-Request should answer with the partial, not the page")
	}
	for _, want := range []string{
		"Showing 21–25 of 25.",
		`hx-target="#rels-table"`,
		`<td>deposits</td>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("partial missing %q", want)
		}
	}
	if n := strings.Count(html, "<td>deposits</td>"); n != 5 {
		t.Errorf("partial rows = %d, want 5", n)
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

func TestLookupRedirects(t *testing.T) {
	// Every identifier type resolves through croid to its CROID page: DOIs
	// normalise (resolver URLs stripped, lower-cased), ROR IDs expand to the
	// entity ID form fulgora minted CROIDs for.
	res := map[string]string{
		"DOI/nauvis/10.1000/xyz":                            testCroid,
		"ror/fulgora/https://ror.org/01gb56c55":             entityCroid,
		"member_info/fulgora/140":                           memberCroid,
		"retractionwatch/fulgora/10.1016/j.jcv.2024.106123": retractionCroid,
	}
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, "", http.StatusNotFound, "", http.StatusNotFound, ""),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, ""),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusNotFound, ""),
		CroidURL:  croidStub(t, res),
	}
	srv := newTestServerConfig(t, cfg)
	for _, tc := range []struct{ target, want string }{
		{"/lookup?type=doi&id=10.1000/xyz", "/croid/" + testCroid},
		{"/lookup?type=doi&id=https://doi.org/10.1000/XYZ", "/croid/" + testCroid},
		{"/lookup?type=ror&id=01gb56c55", "/croid/" + entityCroid},
		{"/lookup?type=ror&id=https://ror.org/01gb56c55", "/croid/" + entityCroid},
		{"/lookup?type=member&id=140", "/croid/" + memberCroid},
		{"/lookup?type=retraction&id=10.1016/j.jcv.2024.106123", "/croid/" + retractionCroid},
	} {
		rec := do(t, srv, http.MethodGet, tc.target)
		if rec.Code != http.StatusFound {
			t.Fatalf("%s: status = %d, want 302", tc.target, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != tc.want {
			t.Errorf("%s: Location = %q, want %q", tc.target, got, tc.want)
		}
	}
}

func TestLookupEmptyAndUnknownType(t *testing.T) {
	srv := newTestServer(t)
	for _, target := range []string{"/lookup", "/lookup?type=doi", "/lookup?type=nope&id=x"} {
		rec := do(t, srv, http.MethodGet, target)
		if rec.Code != http.StatusFound {
			t.Fatalf("%s: status = %d, want 302", target, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != "/" {
			t.Errorf("%s: Location = %q, want /", target, got)
		}
	}
}

func TestLookupNotFound(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, "", http.StatusNotFound, "", http.StatusNotFound, ""),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, ""),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusNotFound, ""),
		CroidURL:  croidStub(t, nil),
	}
	srv := newTestServerConfig(t, cfg)

	rec := do(t, srv, http.MethodGet, "/lookup?type=doi&id=10.9999/nope")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	want := "/?lookup_err=notfound&lookup_type=doi&lookup_id=10.9999%2Fnope"
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}

	// The notice renders on the home page.
	rec = do(t, srv, http.MethodGet, want)
	if rec.Code != http.StatusOK {
		t.Fatalf("home status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, s := range []string{"no match", "no DOI found", "10.9999/nope"} {
		if !strings.Contains(html, s) {
			t.Errorf("home page missing %q", s)
		}
	}

	// An identifier that is not valid in its family (a DOI typed as a ROR
	// ID) fails normalization and reports not-found without calling croid.
	rec = do(t, srv, http.MethodGet, "/lookup?type=ror&id=10.9999/nope")
	if rec.Code != http.StatusFound {
		t.Fatalf("ror status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); !strings.Contains(got, "lookup_err=notfound") {
		t.Errorf("Location = %q, want it to carry lookup_err=notfound", got)
	}
}

func TestLookupServiceDown(t *testing.T) {
	croidURL := stubHandler(t, func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/identity/") {
			return false
		}
		writeStub(w, http.StatusInternalServerError, "")
		return true
	})
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, "", http.StatusNotFound, "", http.StatusNotFound, ""),
		GlebaURL:  stubUpstream(t, "/stats/", http.StatusNotFound, ""),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusNotFound, ""),
		CroidURL:  croidURL,
	}
	srv := newTestServerConfig(t, cfg)

	rec := do(t, srv, http.MethodGet, "/lookup?type=member&id=140")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, "lookup_err=error") {
		t.Fatalf("Location = %q, want it to carry lookup_err=error", loc)
	}
	rec = do(t, srv, http.MethodGet, loc)
	if !strings.Contains(rec.Body.String(), "could not be reached") {
		t.Error("home page does not report the unreachable service")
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

func membersTestConfig(t *testing.T, statsStatus int, membersStatus int, membersBody string, reportStatus int, reportBody string) Config {
	t.Helper()
	return Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusNotFound, `{"error":"entity not found"}`),
		GlebaURL:  glebaStub(t, statsStatus, `{"error":"not found"}`, membersStatus, membersBody, reportStatus, reportBody),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusNotFound, `{"error":"not found"}`),
		CroidURL:  croidStub(t, nil),
	}
}

func TestMembersSearchPage(t *testing.T) {
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusOK, membersBody, http.StatusNotFound, "")
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members?q=emerald")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"<title>Members · Pomus</title>",
		`action="/members"`,
		`value="emerald"`,
		`href="/members/140"`,
		"Emerald",
		"14362",
		"Elsevier BV",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("members page missing %q", want)
		}
	}
}

func TestMemberReportPage(t *testing.T) {
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusNotFound, "", http.StatusOK, reportBody)
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members/140")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		"<title>Emerald · Member 140 · Pomus</title>",
		"Leeds, United Kingdom · DOI prefixes 10.1108, 10.1680",
		// The upstream default: current records, the type with the most
		// records, one card per element with a single percentage.
		`<p class="member-total">100 <small>Total registered records</small></p>`,
		`href="/members/140?period=all&type=journal-article"`,
		`<a href="/members/140?period=current&type=journal-article" aria-current="page">Current records</a>`,
		`href="/members/140?period=backfile&type=journal-article"`,
		`<a class="chip" href="/members/140?period=current&type=journal-article" aria-current="true">Journal Articles: 100</a>`,
		`>Peer Reviews: 3</a>`,
		"<h3 class=\"coverage-label\">References</h3>",
		"<span class=\"coverage-value\">90%</span>", // 90/100
		"<span class=\"coverage-value\">50%</span>", // 50/100
		"<span class=\"coverage-value\">0%</span>",  // an element with no score
		"Issued years",
		"<td>2024</td><td>100</td>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("member page missing %q", want)
		}
	}
	// Canonical element order: references before abstracts.
	if i, j := strings.Index(html, ">References</h3>"), strings.Index(html, ">Abstracts</h3>"); i > j || i < 0 {
		t.Error("coverage elements are not in report order")
	}
	// The old table format is gone.
	if strings.Contains(html, "<th>Present</th>") || strings.Contains(html, "<th>Coverage</th>") {
		t.Error("member page still renders the present/total/coverage table")
	}
	// The nexus stub knows no entity CROIDs: no CROID line.
	if strings.Contains(html, "croid-sub") {
		t.Error("member page should not show a CROID line when nexus holds none")
	}
}

func TestMemberReportPageCroid(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusNotFound, `{"error":"croid not found"}`, http.StatusNotFound, `{"error":"dataset not found"}`, http.StatusNotFound, `{"error":"entity not found"}`),
		GlebaURL:  glebaStub(t, http.StatusNotFound, `{"error":"not found"}`, http.StatusNotFound, "", http.StatusOK, reportBody),
		NexusURL: stubHandler(t, func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/entity/member_info/140" {
				writeStub(w, http.StatusOK, `{"source":"member_info","entity_id":"140","croid":"`+memberCroid+`"}`)
				return true
			}
			return false
		}),
	}
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members/140")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	want := `<h2 class="croid-sub">CROID: <a href="/croid/` + memberCroid + `"><code>` + memberCroid + `</code></a></h2>`
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("member page missing %q", want)
	}
}

func TestMemberReportPeriodAll(t *testing.T) {
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusNotFound, "", http.StatusOK, reportBody)
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members/140?period=all")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	for _, want := range []string{
		`<p class="member-total">14,362 <small>Total registered records</small></p>`,
		`<a href="/members/140?period=all&type=journal-article" aria-current="page">All time</a>`,
		"<span class=\"coverage-value\">97%</span>", // 14000/14362 rounds down
		"<span class=\"coverage-value\">1%</span>",  // 100/14362 rounds up
	} {
		if !strings.Contains(html, want) {
			t.Errorf("all-time page missing %q", want)
		}
	}
}

func TestMemberReportTypeFilter(t *testing.T) {
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusNotFound, "", http.StatusOK, reportBody)
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members/140?period=all&type=peer-review")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	// Peer reviews score on the identity elements only.
	for _, want := range []string{
		"<span class=\"coverage-value\">100%</span>", // 5/5 affiliations
		">ORCID iDs</h3>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("peer-review page missing %q", want)
		}
	}
	for _, notWant := range []string{">Abstracts</h3>", ">Funder Registry IDs</h3>"} {
		if strings.Contains(html, notWant) {
			t.Errorf("peer-review page shows an element that is not relevant: %q", notWant)
		}
	}
}

func TestMemberReportTypeFallback(t *testing.T) {
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusNotFound, "", http.StatusOK, reportBody)
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members/140?period=current&type=nope")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	// An unavailable type falls back to the type with the most records.
	if html := rec.Body.String(); !strings.Contains(html, `aria-current="true">Journal Articles: 100</a>`) {
		t.Error("page does not fall back to the most common work type")
	}
}

func TestMemberReportNoData(t *testing.T) {
	body := `{"id":1,"name":"Empty","counts":{"all":5},"types":{"all":[{"type":"report","records":5}]},` +
		`"coverage":{"all":{"report":[{"element":"references","present":5,"total":5}]}}}`
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusNotFound, "", http.StatusOK, body)
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members/1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if html := rec.Body.String(); !strings.Contains(html, "No data available for this selection.") {
		t.Error("page does not report the empty selection")
	}
}

func TestCoveragePercent(t *testing.T) {
	cases := []struct {
		present, total int64
		want           int
	}{
		{90, 100, 90},
		{14000, 14362, 97}, // 97.48 rounds down below 99
		{100, 100, 100},
		{996, 1000, 99}, // 99.6 floors, never 100
		{989, 1000, 99}, // 98.9 rounds up
		{1, 3, 33},
		{0, 0, 0},
	}
	for _, c := range cases {
		if got := coveragePercent(c.present, c.total); got != c.want {
			t.Errorf("coveragePercent(%d, %d) = %d, want %d", c.present, c.total, got, c.want)
		}
	}
}

func TestMemberReportNotFound(t *testing.T) {
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusNotFound, "", http.StatusNotFound, `{"error":"no participation data for member: 999"}`)
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members/999")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	if !strings.Contains(html, "gleba holds no participation report for member 999") {
		t.Error("member page does not report the missing report")
	}
}

func TestMembersUpstreamDown(t *testing.T) {
	cfg := Config{
		AquiloURL: aquiloStub(t, http.StatusInternalServerError, "", http.StatusInternalServerError, "", http.StatusInternalServerError, ""),
		GlebaURL:  glebaStub(t, http.StatusInternalServerError, "", http.StatusInternalServerError, "", http.StatusInternalServerError, ""),
		NexusURL:  stubUpstream(t, "/croid/", http.StatusInternalServerError, ""),
	}
	srv := newTestServerConfig(t, cfg)
	for _, target := range []string{"/members", "/members/140"} {
		rec := do(t, srv, http.MethodGet, target)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", target, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "gleba could not be reached") {
			t.Errorf("%s: page does not report the unreachable service", target)
		}
	}
}

func TestMemberInvalidID(t *testing.T) {
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusOK, membersBody, http.StatusOK, reportBody)
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members/abc")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "member id must be a number") {
		t.Error("page does not report the invalid member id")
	}
}

func TestMemberNameEscaping(t *testing.T) {
	body := `{"members":[{"id":1,"name":"<b>Emerald</b>","records":5}]}`
	cfg := membersTestConfig(t, http.StatusNotFound, http.StatusOK, body, http.StatusOK, reportBody)
	rec := do(t, newTestServerConfig(t, cfg), http.MethodGet, "/members")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if html := rec.Body.String(); strings.Contains(html, "<b>Emerald</b>") {
		t.Error("member name is not escaped")
	}
}
