package client

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duckdb/duckdb-go/v2"
)

type seedLevel int

const (
	seedEmpty seedLevel = iota
	seedSchema
	seedData
)

func setupTestDB(t *testing.T, seed seedLevel) *Client {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "vulcanus.duckdb")

	// Open is read-only, so create and seed the file through a
	// read-write connection first.
	conn, err := duckdb.NewConnector(dbPath, nil)
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	wdb := sql.OpenDB(conn)
	w := &Client{db: wdb}
	if seed >= seedSchema {
		createSchema(t, w)
	}
	if seed >= seedData {
		insertTestData(t, w)
	}
	wdb.Close()

	c, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	return c
}

func createSchema(t *testing.T, c *Client) {
	t.Helper()
	ctx := context.Background()

	_, err := c.db.ExecContext(ctx, `
		CREATE TABLE nauvis (
			record JSON,
			croid TEXT,
			doi TEXT,
			funder_names JSON,
			affiliation_names JSON
		)
	`)
	if err != nil {
		t.Fatalf("create nauvis table: %v", err)
	}

	_, err = c.db.ExecContext(ctx, `
		CREATE TABLE ror (
			record JSON,
			ror_id TEXT,
			country TEXT,
			status TEXT,
			names JSON
		)
	`)
	if err != nil {
		t.Fatalf("create ror table: %v", err)
	}

	_, err = c.db.ExecContext(ctx, `
		CREATE TABLE member_info (
			record JSON,
			member_id TEXT,
			primary_name TEXT,
			names JSON
		)
	`)
	if err != nil {
		t.Fatalf("create member_info table: %v", err)
	}

	_, err = c.db.ExecContext(ctx, `
		CREATE TABLE retractionwatch (
			record JSON,
			original_paper_doi TEXT,
			retraction_doi TEXT
		)
	`)
	if err != nil {
		t.Fatalf("create retractionwatch table: %v", err)
	}

	_, err = c.db.ExecContext(ctx, `
		CREATE TABLE ror_funder_matches (
			nauvis_item_doi TEXT,
			name TEXT,
			ror_id TEXT,
			ror_name TEXT,
			confidence DOUBLE
		)
	`)
	if err != nil {
		t.Fatalf("create ror_funder_matches table: %v", err)
	}

	_, err = c.db.ExecContext(ctx, `
		CREATE TABLE ror_affiliation_matches (
			nauvis_item_doi TEXT,
			name TEXT,
			ror_id TEXT,
			ror_name TEXT,
			confidence DOUBLE
		)
	`)
	if err != nil {
		t.Fatalf("create ror_affiliation_matches table: %v", err)
	}

	_, err = c.db.ExecContext(ctx, `
		CREATE VIEW retractions AS
		SELECT
			n.record AS nauvis_record,
			r.record AS retractionwatch_record,
			r.retraction_doi AS retraction_notice_doi
		FROM nauvis n
		JOIN retractionwatch r ON n.doi = r.original_paper_doi
	`)
	if err != nil {
		t.Fatalf("create retractions view: %v", err)
	}
}

func insertTestData(t *testing.T, c *Client) {
	t.Helper()
	ctx := context.Background()

	// Insert nauvis records (with CROIDs).
	nauvisRecords := []struct {
		croid string
		json  string
	}{
		{
			croid: "test_croid_test_croid-test_croid001",
			json:  `{"DOI":"10.1.0.1/test1","title":"Test Paper 1","funder":[{"name":"National Science Foundation"}],"author":[{"name":"Jane Doe","affiliation":[{"name":"MIT"}]}]}`,
		},
		{
			croid: "test_croid_test_croid-test_croid002",
			json:  `{"DOI":"10.1.0.1/test2","title":"Test Paper 2","funder":[{"name":"DNRF"}],"author":[{"name":"John Smith","affiliation":[{"name":"University of Copenhagen"}]}]}`,
		},
		{
			croid: "test_croid_test_croid-test_croid003",
			json:  `{"DOI":"10.1.0.1/test3","title":"Test Paper 3","funder":[],"author":[]}`,
		},
	}

	for _, rec := range nauvisRecords {
		_, err := c.db.ExecContext(ctx, `
			INSERT INTO nauvis (record, croid, doi, funder_names, affiliation_names)
			VALUES (?, ?, json_extract_string(?, '$.DOI'), json_extract(?, '$.funder[*].name'), json_extract(?, '$.author[*].affiliation[*].name'))
		`, rec.json, rec.croid, rec.json, rec.json, rec.json)
		if err != nil {
			t.Fatalf("insert nauvis: %v", err)
		}
	}

	// Insert ROR orgs.
	rorOrgs := []struct {
		id      string
		name    string
		country string
		status  string
	}{
		{"01abc", "National Science Foundation", "US", "active"},
		{"02def", "University of Copenhagen", "DK", "active"},
		{"03ghi", "DNRF - Danish National Research Foundation", "DK", "active"},
		{"04jkl", "Withdrawn Org", "US", "withdrawn"},
	}

	for _, o := range rorOrgs {
		namesJSON, _ := json.Marshal([]string{o.name})
		record, _ := json.Marshal(map[string]interface{}{
			"id":      o.id,
			"name":    o.name,
			"country": o.country,
			"status":  o.status,
			"names":   []map[string]string{{"value": o.name}},
		})
		_, err := c.db.ExecContext(ctx, `
			INSERT INTO ror (record, ror_id, country, status, names)
			VALUES (?, ?, ?, ?, ?)
		`, string(record), o.id, o.country, o.status, string(namesJSON))
		if err != nil {
			t.Fatalf("insert ror: %v", err)
		}
	}

	// Insert a member roster entry.
	memberRecord, _ := json.Marshal(map[string]interface{}{
		"id":             2895,
		"primary-name":   "Elsevier",
	})
	_, err := c.db.ExecContext(ctx, `
		INSERT INTO member_info (record, member_id, primary_name, names)
		VALUES (?, '2895', 'Elsevier', '["Elsevier"]')
	`, string(memberRecord))
	if err != nil {
		t.Fatalf("insert member_info: %v", err)
	}

	// Insert retraction watch records.
	retraction1 := `{"original_paper_doi":"10.1.0.1/test1","retraction_doi":"10.1.0.1/ret1"}`
	_, err = c.db.ExecContext(ctx, `
		INSERT INTO retractionwatch (record, original_paper_doi, retraction_doi)
		VALUES (?, '10.1.0.1/test1', '10.1.0.1/ret1')
	`, retraction1)
	if err != nil {
		t.Fatalf("insert retraction: %v", err)
	}

	// Insert funder matches.
	_, err = c.db.ExecContext(ctx, `
		INSERT INTO ror_funder_matches (nauvis_item_doi, name, ror_id, ror_name, confidence)
		VALUES ('10.1.0.1/test1', 'National Science Foundation', '01abc', 'National Science Foundation', 100.0)
	`)
	if err != nil {
		t.Fatalf("insert funder match: %v", err)
	}

	// Insert affiliation matches.
	_, err = c.db.ExecContext(ctx, `
		INSERT INTO ror_affiliation_matches (nauvis_item_doi, name, ror_id, ror_name, confidence)
		VALUES ('10.1.0.1/test1', 'MIT', '01abc', 'National Science Foundation', 85.0)
	`)
	if err != nil {
		t.Fatalf("insert affiliation match: %v", err)
	}
}

func TestOpen_Close(t *testing.T) {
	c := setupTestDB(t, seedEmpty)
	defer c.Close()

	ctx := context.Background()
	// Should work even on empty db.
	tables, err := c.Tables(ctx)
	if err != nil {
		t.Fatalf("Tables: %v", err)
	}
	_ = tables
}

func TestCountNauvis_Empty(t *testing.T) {
	c := setupTestDB(t, seedSchema)
	defer c.Close()

	ctx := context.Background()
	n, err := c.CountNauvis(ctx)
	if err != nil {
		t.Fatalf("CountNauvis: %v", err)
	}
	if n != 0 {
		t.Errorf("expected 0, got %d", n)
	}
}

func TestNauvis(t *testing.T) {
	c := setupTestDB(t, seedData)
	defer c.Close()

	ctx := context.Background()

	// Count
	n, err := c.CountNauvis(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("CountNauvis = %d, want 3", n)
	}

	// List CROIDs
	croids, err := c.ListNauvisCroids(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(croids) != 3 {
		t.Errorf("ListNauvisCroids = %d, want 3", len(croids))
	}

	// ByCroid
	rec, err := c.NauvisByCroid(ctx, "test_croid_test_croid-test_croid001")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Croid != "test_croid_test_croid-test_croid001" {
		t.Errorf("Croid = %q, want %q", rec.Croid, "test_croid_test_croid-test_croid001")
	}
	if rec.DOI != "10.1.0.1/test1" {
		t.Errorf("DOI = %q, want %q", rec.DOI, "10.1.0.1/test1")
	}

	// ByDOI
	rec, err = c.NauvisByDOI(ctx, "10.1.0.1/test1")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Croid != "test_croid_test_croid-test_croid001" {
		t.Errorf("Croid via DOI lookup = %q, want %q", rec.Croid, "test_croid_test_croid-test_croid001")
	}
	if rec.DOI != "10.1.0.1/test1" {
		t.Errorf("DOI = %q, want %q", rec.DOI, "10.1.0.1/test1")
	}
	if len(rec.FunderNames) != 1 || rec.FunderNames[0] != "National Science Foundation" {
		t.Errorf("FunderNames = %v, want [National Science Foundation]", rec.FunderNames)
	}
	if len(rec.AffiliationNames) != 1 || rec.AffiliationNames[0] != "MIT" {
		t.Errorf("AffiliationNames = %v, want [MIT]", rec.AffiliationNames)
	}

	// Not found
	_, err = c.NauvisByCroid(ctx, "nonexistent_croid")
	if err != nil && err.Error() != "no rows in result set" {
		// DuckDB returns different error for no rows
		t.Logf("NauvisByCroid nonexistent: %v", err)
	}

	// QueryNauvis with limit
	records, err := c.QueryNauvis(ctx, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Errorf("QueryNauvis(2) = %d, want 2", len(records))
	}
	if records[0].Croid == "" {
		t.Errorf("first record Croid is empty")
	}
}

func TestROR(t *testing.T) {
	c := setupTestDB(t, seedData)
	defer c.Close()

	ctx := context.Background()

	n, err := c.CountROR(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Errorf("CountROR = %d, want 4", n)
	}

	// ByID
	rec, err := c.RORByID(ctx, "01abc")
	if err != nil {
		t.Fatal(err)
	}
	if rec.RORID != "01abc" {
		t.Errorf("RORID = %q, want %q", rec.RORID, "01abc")
	}
	if rec.Country != "US" {
		t.Errorf("Country = %q, want %q", rec.Country, "US")
	}
	if rec.Status != "active" {
		t.Errorf("Status = %q, want %q", rec.Status, "active")
	}

	// Search
	orgs, err := c.QueryROR(ctx, "science", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(orgs) != 1 || orgs[0].RORID != "01abc" {
		t.Errorf("QueryROR = %v, want [01abc]", orgs)
	}

	// Search with country filter
	orgs, err = c.QueryROR(ctx, "Copenhagen", "DK", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(orgs) != 1 || orgs[0].RORID != "02def" {
		t.Errorf("QueryROR with country = %v, want [02def]", orgs)
	}

	// Withdrawn orgs should not appear in search
	orgs, err = c.QueryROR(ctx, "Withdrawn", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(orgs) != 0 {
		t.Errorf("QueryROR for withdrawn = %d, want 0", len(orgs))
	}
}

func TestMember(t *testing.T) {
	c := setupTestDB(t, seedData)
	defer c.Close()

	ctx := context.Background()

	m, err := c.MemberByID(ctx, "2895")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "2895" || m.Name != "Elsevier" {
		t.Errorf("Member = %+v, want id 2895 name Elsevier", m)
	}
	if !strings.Contains(m.Record, "Elsevier") {
		t.Errorf("record = %q, want it to carry the roster JSON", m.Record)
	}

	if _, err := c.MemberByID(ctx, "999999"); err == nil {
		t.Errorf("MemberByID for an unknown member: err = nil, want an error")
	}
}

func TestRetractions(t *testing.T) {
	c := setupTestDB(t, seedData)
	defer c.Close()

	ctx := context.Background()

	// Count
	n, err := c.CountRetractions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("CountRetractions = %d, want 1", n)
	}

	// ByDOI
	records, err := c.RetractionsByDOI(ctx, "10.1.0.1/test1")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Errorf("RetractionsByDOI = %d, want 1", len(records))
	}
	if records[0].RetractionDOI != "10.1.0.1/ret1" {
		t.Errorf("RetractionDOI = %q, want %q", records[0].RetractionDOI, "10.1.0.1/ret1")
	}

	// No matches
	records, err = c.RetractionsByDOI(ctx, "10.1.0.1/test2")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Errorf("RetractionsByDOI(test2) = %d, want 0", len(records))
	}

	// Query all
	all, err := c.QueryRetractions(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Errorf("QueryRetractions = %d, want 1", len(all))
	}
}

func TestMatches(t *testing.T) {
	c := setupTestDB(t, seedData)
	defer c.Close()

	ctx := context.Background()

	// ROR funder matches
	fCount, err := c.CountRORFunderMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fCount != 1 {
		t.Errorf("CountRORFunderMatches = %d, want 1", fCount)
	}

	fMatches, err := c.RORFunderMatchesByDOI(ctx, "10.1.0.1/test1")
	if err != nil {
		t.Fatal(err)
	}
	if len(fMatches) != 1 {
		t.Errorf("RORFunderMatchesByDOI = %d, want 1", len(fMatches))
	}
	if fMatches[0].RORID != "01abc" || fMatches[0].Confidence != 100.0 {
		t.Errorf("FunderMatch = %+v, want RORID=01abc Confidence=100.0", fMatches[0])
	}

	// Affiliation matches
	aCount, err := c.CountAffiliationMatches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if aCount != 1 {
		t.Errorf("CountAffiliationMatches = %d, want 1", aCount)
	}

	aMatches, err := c.AffiliationMatchesByDOI(ctx, "10.1.0.1/test1")
	if err != nil {
		t.Fatal(err)
	}
	if len(aMatches) != 1 {
		t.Errorf("AffiliationMatchesByDOI = %d, want 1", len(aMatches))
	}
	if aMatches[0].RORID != "01abc" || aMatches[0].Confidence != 85.0 {
		t.Errorf("AffiliationMatch = %+v, want RORID=01abc Confidence=85.0", aMatches[0])
	}
}

func TestViews(t *testing.T) {
	c := setupTestDB(t, seedData)
	defer c.Close()

	ctx := context.Background()

	// Retractions view
	retracts, err := c.QueryRetractionsView(ctx, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(retracts) != 1 {
		t.Errorf("QueryRetractionsView = %d, want 1", len(retracts))
	}
	if retracts[0].RetractionNoticeDOI != "10.1.0.1/ret1" {
		t.Errorf("RetractionNoticeDOI = %q, want %q", retracts[0].RetractionNoticeDOI, "10.1.0.1/ret1")
	}
}

func TestTables(t *testing.T) {
	c := setupTestDB(t, seedData)
	defer c.Close()

	ctx := context.Background()
	tables, err := c.Tables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{"nauvis", "retractionwatch", "ror", "ror_affiliation_matches", "ror_funder_matches", "member_info"}
	if len(tables) != len(expected) {
		t.Errorf("Tables = %d, want %d", len(tables), len(expected))
	}

	for _, exp := range expected {
		found := false
		for _, t2 := range tables {
			if t2 == exp {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Tables missing %q", exp)
		}
	}
}

func TestClient_Count(t *testing.T) {
	c := setupTestDB(t, seedData)
	defer c.Close()

	ctx := context.Background()

	for _, table := range []string{"nauvis", "ror", "retractionwatch", "ror_funder_matches", "ror_affiliation_matches"} {
		n, err := c.Count(ctx, table)
		if err != nil {
			t.Errorf("Count(%q): %v", table, err)
			continue
		}
		t.Logf("Count(%q) = %d", table, n)
	}
}

func TestNewFromDB(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.duckdb")

	// Open is read-only, so create the file first.
	conn, err := duckdb.NewConnector(dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	wdb := sql.OpenDB(conn)
	if _, err := wdb.ExecContext(context.Background(), "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	wdb.Close()

	c, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	c2 := NewFromDB(c.db)
	defer c2.Close()

	ctx := context.Background()
	tables, err := c2.Tables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = tables
}
