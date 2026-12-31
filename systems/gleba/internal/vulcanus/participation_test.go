package vulcanus

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/duckdb/duckdb-go/v2"
)

// newParticipationDB creates a DuckDB file at path with a nauvis table and
// the given record JSON values.
func newParticipationDB(t *testing.T, path string, records ...string) {
	t.Helper()
	conn, err := duckdb.NewConnector(path, nil)
	if err != nil {
		t.Fatalf("open duckdb: %v", err)
	}
	db := sql.OpenDB(conn)
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT, funder_names JSON, affiliation_names JSON)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	for _, rec := range records {
		if _, err := db.Exec(`INSERT INTO nauvis (record) VALUES (?)`, rec); err != nil {
			t.Fatalf("insert nauvis: %v", err)
		}
	}
}

func TestParticipation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vulcanus.duckdb")
	newParticipationDB(t, path,
		// A journal article with every element present.
		`{"member":"140","type":"journal-article","issued":{"date-parts":[[2024]]},
		  "abstract":"An abstract","reference":[{"key":"b1"}],
		  "author":[{"ORCID":"http://orcid.org/0000-0001-2345-6789",
		             "affiliation":[{"name":"Universe University",
		                            "id":[{"id":"https://ror.org/012345678","id-type":"ROR"}]}]},
		           {"given":"No","family":"ID"}],
		  "funder":[{"DOI":"10.13039/50110000003","name":"Funder","award":["A1"]}],
		  "link":[{"URL":"https://example.org/full","intended-application":"text-mining"},
		          {"URL":"https://example.org/sim","intended-application":"similarity-checking"}],
		  "update-policy":"http://dx.doi.org/10.1403/elsevier_cm_policy",
		  "license":[{"URL":"https://example.org/license"}]}`,
		// A backfile paper with nothing but references.
		`{"member":"140","type":"journal-article","issued":{"date-parts":[[2001]]},
		  "reference":[{"key":"b1"}]}`,
		// A record with no member: skipped.
		`{"type":"journal-article"}`,
	)

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	recs, err := st.Participation(context.Background())
	if err != nil {
		t.Fatalf("participation: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("records = %d, want 2 (memberless record skipped)", len(recs))
	}

	full := recs[0]
	if full.Member != 140 || full.Type != "journal-article" || full.Year != 2024 {
		t.Errorf("record = %+v, want member 140, journal-article, 2024", full)
	}
	for i, element := range CoverageElements {
		if !full.Coverage[i] {
			t.Errorf("element %q not detected on the fully covered record", element)
		}
	}

	back := recs[1]
	if back.Year != 2001 {
		t.Errorf("year = %d, want 2001", back.Year)
	}
	if !back.Coverage[elementIndex("references")] {
		t.Error("references not detected on the backfile record")
	}
	for i, element := range CoverageElements {
		if element == "references" {
			continue
		}
		if back.Coverage[i] {
			t.Errorf("element %q detected on the backfile record, want only references", element)
		}
	}
}

func TestParticipationRorInStringAffiliation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vulcanus.duckdb")
	newParticipationDB(t, path,
		`{"member":"78","type":"journal-article",
		  "author":[{"affiliation":["See https://ror.org/021qx4204 for details"]}]}`,
	)

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	recs, err := st.Participation(context.Background())
	if err != nil {
		t.Fatalf("participation: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("records = %d, want 1", len(recs))
	}
	if !recs[0].Coverage[elementIndex("ror-ids")] {
		t.Error("ror-ids not detected in a string affiliation carrying a ror.org URL")
	}
	if !recs[0].Coverage[elementIndex("affiliations")] {
		t.Error("affiliations not detected")
	}
}
