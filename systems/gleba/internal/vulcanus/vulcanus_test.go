package vulcanus

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/duckdb/duckdb-go/v2"
)

// newFixtureDB creates a DuckDB file at path with the vulcanus schema and a
// small set of records, mirroring what vulcanus writes. The with* flags
// control which derived tables the fixture builds: withView the retractions
// view, withMatches the ROR match tables, withCitations the citation_matches
// table.
func newFixtureDB(t *testing.T, path string, withView, withMatches, withCitations bool) {
	t.Helper()
	conn, err := duckdb.NewConnector(path, nil)
	if err != nil {
		t.Fatalf("open duckdb: %v", err)
	}
	db := sql.OpenDB(conn)
	defer db.Close()

	stmts := []string{
		`CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT, funder_names JSON, affiliation_names JSON)`,
		`CREATE TABLE ror (record JSON, ror_id TEXT, country TEXT, status TEXT, names JSON)`,
		`CREATE TABLE retractionwatch (record JSON, original_paper_doi TEXT, retraction_doi TEXT)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	navis := []struct{ doi, croid, record string }{
		{"10.1/a", "croid-a", `{"DOI":"10.1/A","is-referenced-by-count":5,"type":"journal-article"}`},
		{"10.1/b", "croid-b", `{"DOI":"10.1/B","is-referenced-by-count":0,"type":"journal-article"}`},
		{"10.1/c", "", `{"DOI":"10.1/C","type":"journal-article"}`}, // no citation count
	}
	for _, r := range navis {
		if _, err := db.Exec(`INSERT INTO nauvis (record, doi, croid) VALUES (?, ?, ?)`, r.record, r.doi, r.croid); err != nil {
			t.Fatalf("insert nauvis: %v", err)
		}
	}
	if _, err := db.Exec(`INSERT INTO ror (record, ror_id) VALUES ('{}', '0abc1')`); err != nil {
		t.Fatalf("insert ror: %v", err)
	}
	if _, err := db.Exec(
		`INSERT INTO retractionwatch (record, original_paper_doi, retraction_doi) VALUES (?, ?, ?)`,
		`{"RetractionDOI":"10.2/retr"}`, "10.1/a", "10.2/retr",
	); err != nil {
		t.Fatalf("insert retractionwatch: %v", err)
	}

	if withView {
		if _, err := db.Exec(`
			CREATE VIEW retractions AS
			SELECT n.record AS nauvis_record, r.record AS retractionwatch_record,
			       r.retraction_doi AS retraction_notice_doi
			FROM nauvis n INNER JOIN retractionwatch r ON n.doi = r.original_paper_doi
			WHERE json_extract_string(n.record, '$.type') = 'journal-article'
		`); err != nil {
			t.Fatalf("create view: %v", err)
		}
	}

	if withMatches {
		if _, err := db.Exec(`
			CREATE TABLE ror_funder_matches (
				nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE)
		`); err != nil {
			t.Fatalf("create funder matches: %v", err)
		}
		if _, err := db.Exec(`
			CREATE TABLE ror_affiliation_matches (
				nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE)
		`); err != nil {
			t.Fatalf("create affiliation matches: %v", err)
		}
		if _, err := db.Exec(
			`INSERT INTO ror_funder_matches VALUES ('10.1/a', 'F', '0abc1', 'Funder', 0.9)`,
		); err != nil {
			t.Fatalf("insert funder match: %v", err)
		}
		if _, err := db.Exec(
			`INSERT INTO ror_affiliation_matches VALUES ('10.1/a', 'Uni', '0abc2', 'University', 0.7)`,
		); err != nil {
			t.Fatalf("insert affiliation match: %v", err)
		}
	}

	if withCitations {
		if _, err := db.Exec(`
			CREATE TABLE citation_matches (
				citing_doi TEXT, cited_doi TEXT, reference TEXT, method TEXT, confidence DOUBLE)
		`); err != nil {
			t.Fatalf("create citation_matches: %v", err)
		}
		if _, err := db.Exec(
			`INSERT INTO citation_matches VALUES ('10.1/x', '10.1/a', 'ref one', 'doi', 100)`,
		); err != nil {
			t.Fatalf("insert citation: %v", err)
		}
		if _, err := db.Exec(
			`INSERT INTO citation_matches VALUES ('10.1/y', '10.1/a', 'ref two', 'title', 97)`,
		); err != nil {
			t.Fatalf("insert citation: %v", err)
		}
	}
}

func openFixture(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vulcanus.duckdb")
	newFixtureDB(t, path, true, true, true)
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestCitations(t *testing.T) {
	st := openFixture(t)
	cs, ok, err := st.Citations(context.Background())
	if err != nil {
		t.Fatalf("citations: %v", err)
	}
	if !ok {
		t.Fatal("citation_matches reported missing")
	}
	// Every nauvis record with a DOI appears; cited_by counts the edges
	// recorded against it (10.1/a has two, the others none).
	if len(cs) != 3 {
		t.Fatalf("got %d citations, want 3: %+v", len(cs), cs)
	}
	if cs[0].Doi != "10.1/a" || cs[0].Croid != "croid-a" || cs[0].CitedBy != 2 {
		t.Errorf("first citation = %+v, want {10.1/a croid-a 2}", cs[0])
	}
	if cs[1].Doi != "10.1/b" || cs[1].CitedBy != 0 {
		t.Errorf("second citation = %+v, want {10.1/b 0}", cs[1])
	}
	if cs[2].Doi != "10.1/c" || cs[2].CitedBy != 0 {
		t.Errorf("third citation = %+v, want {10.1/c 0}", cs[2])
	}
}

func TestCitationsNoTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vulcanus.duckdb")
	newFixtureDB(t, path, false, false, false)
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	_, ok, err := st.Citations(context.Background())
	if err != nil {
		t.Fatalf("citations: %v", err)
	}
	if ok {
		t.Error("citation_matches reported present, want missing")
	}
}

func TestVolumeAndFingerprint(t *testing.T) {
	st := openFixture(t)
	vs, err := st.Volume(context.Background())
	if err != nil {
		t.Fatalf("volume: %v", err)
	}
	// Only tables with a record column: nauvis, retractionwatch, ror. The
	// match tables have no record column and are excluded.
	want := []SourceVolume{
		{"nauvis", 3},
		{"retractionwatch", 1},
		{"ror", 1},
	}
	if len(vs) != len(want) {
		t.Fatalf("got %d sources, want %d: %+v", len(vs), len(want), vs)
	}
	for i, w := range want {
		if vs[i] != w {
			t.Errorf("source %d = %+v, want %+v", i, vs[i], w)
		}
	}

	fp, err := st.Fingerprint(context.Background())
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	if want := "nauvis=3;retractionwatch=1;ror=1"; fp != want {
		t.Errorf("fingerprint = %q, want %q", fp, want)
	}
}

func TestRetractionStats(t *testing.T) {
	st := openFixture(t)
	rs, ok, err := st.RetractionStats(context.Background())
	if err != nil {
		t.Fatalf("retraction stats: %v", err)
	}
	if !ok {
		t.Fatal("retractions view reported missing")
	}
	if rs.Notices != 1 || rs.Papers != 1 {
		t.Errorf("stats = %+v, want {Papers:1 Notices:1}", rs)
	}
}

func TestRetractionStatsNoView(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vulcanus.duckdb")
	newFixtureDB(t, path, false, false, false)
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	_, ok, err := st.RetractionStats(context.Background())
	if err != nil {
		t.Fatalf("retraction stats: %v", err)
	}
	if ok {
		t.Error("retractions view reported present, want missing")
	}
}

func TestRORMatchStats(t *testing.T) {
	st := openFixture(t)
	ms, err := st.RORMatchStats(context.Background())
	if err != nil {
		t.Fatalf("ror match stats: %v", err)
	}
	if len(ms) != 2 {
		t.Fatalf("got %d summaries, want 2: %+v", len(ms), ms)
	}
	if ms[0].Kind != "funder" || ms[0].Matches != 1 || ms[0].Items != 1 || ms[0].AvgConfidence != 0.9 {
		t.Errorf("funder summary = %+v, want {funder 1 1 0.9}", ms[0])
	}
	if ms[1].Kind != "affiliation" || ms[1].Matches != 1 || ms[1].Items != 1 || ms[1].AvgConfidence != 0.7 {
		t.Errorf("affiliation summary = %+v, want {affiliation 1 1 0.7}", ms[1])
	}
}

func TestRORMatchStatsNoTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vulcanus.duckdb")
	newFixtureDB(t, path, false, false, false)
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	ms, err := st.RORMatchStats(context.Background())
	if err != nil {
		t.Fatalf("ror match stats: %v", err)
	}
	if len(ms) != 0 {
		t.Errorf("got %d summaries, want 0: %+v", len(ms), ms)
	}
}
