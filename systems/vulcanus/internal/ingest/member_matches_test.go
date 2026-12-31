package ingest

import (
	"context"
	"path/filepath"
	"testing"
)

func TestRunMemberMatches_BuildsView(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "test.duckdb")

	db, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE nauvis (record JSON, doi TEXT)`); err != nil {
		t.Fatalf("create nauvis: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO nauvis VALUES ('{"DOI":"10.1/paper","member":"2895","type":"journal-article"}', '10.1/paper')`); err != nil {
		t.Fatalf("insert nauvis: %v", err)
	}
	// A record whose member is not in the roster must not appear in the view.
	if _, err := db.ExecContext(ctx, `INSERT INTO nauvis VALUES ('{"DOI":"10.1/unknown","member":"999999"}', '10.1/unknown')`); err != nil {
		t.Fatalf("insert nauvis unmatched: %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE member_info (record JSON, member_id TEXT, primary_name TEXT, names JSON, dataset_version TEXT, dataset_croid TEXT)`); err != nil {
		t.Fatalf("create member_info: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO member_info VALUES ('{"id":2895,"primary-name":"Elsevier"}', '2895', 'Elsevier', '["Elsevier"]', '2026-12-31', 'member-croid-xyz')`); err != nil {
		t.Fatalf("insert member_info: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	if err := RunMemberMatches(ctx, dbPath); err != nil {
		t.Fatalf("RunMemberMatches: %v", err)
	}
	// Re-running must replace the table, not duplicate its rows.
	if err := RunMemberMatches(ctx, dbPath); err != nil {
		t.Fatalf("RunMemberMatches (rerun): %v", err)
	}

	db2, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("reopen DuckDB: %v", err)
	}
	defer db2.Close()

	var name string
	if err := db2.QueryRowContext(ctx, `SELECT member_name FROM member_records WHERE doi = '10.1/paper'`).Scan(&name); err != nil {
		t.Fatalf("query member_records view: %v", err)
	}
	if name != "Elsevier" {
		t.Fatalf("member_name = %q, want Elsevier", name)
	}

	var unmatched int
	if err := db2.QueryRowContext(ctx, `SELECT COUNT(*) FROM member_records WHERE doi = '10.1/unknown'`).Scan(&unmatched); err != nil {
		t.Fatalf("count unmatched: %v", err)
	}
	if unmatched != 0 {
		t.Fatalf("records without a roster member must not appear in the view")
	}

	var mid, mname, version, croid string
	if err := db2.QueryRowContext(ctx, `SELECT member_id, member_name, dataset_version, dataset_croid FROM member_work_matches WHERE nauvis_item_doi = '10.1/paper'`).Scan(&mid, &mname, &version, &croid); err != nil {
		t.Fatalf("query member_work_matches: %v", err)
	}
	if mid != "2895" || mname != "Elsevier" || version != "2026-12-31" || croid != "member-croid-xyz" {
		t.Fatalf("member_work_matches row = %q/%q/%q/%q, want 2895/Elsevier/2026-12-31/member-croid-xyz", mid, mname, version, croid)
	}
	if err := db2.QueryRowContext(ctx, `SELECT COUNT(*) FROM member_work_matches WHERE nauvis_item_doi = '10.1/unknown'`).Scan(&unmatched); err != nil {
		t.Fatalf("count unmatched table rows: %v", err)
	}
	if unmatched != 0 {
		t.Fatalf("records without a roster member must not appear in member_work_matches")
	}
	var rows int
	if err := db2.QueryRowContext(ctx, `SELECT COUNT(*) FROM member_work_matches`).Scan(&rows); err != nil {
		t.Fatalf("count member_work_matches: %v", err)
	}
	if rows != 1 {
		t.Fatalf("member_work_matches rows = %d, want 1 (rerun must not duplicate)", rows)
	}
}

func TestRunMemberMatches_NoOpWhenTablesMissing(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "test.duckdb")

	db, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE nauvis (record JSON)`); err != nil {
		t.Fatalf("create nauvis: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	if err := RunMemberMatches(ctx, dbPath); err != nil {
		t.Fatalf("RunMemberMatches must be a no-op without both tables: %v", err)
	}

	db2, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("reopen DuckDB: %v", err)
	}
	defer db2.Close()

	var count int
	if err := db2.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.views WHERE table_name = 'member_records' AND table_schema = 'main'`).Scan(&count); err != nil {
		t.Fatalf("lookup view member_records: %v", err)
	}
	if count != 0 {
		t.Fatalf("view member_records must not exist when a source table is missing")
	}
	if err := db2.QueryRowContext(ctx, `SELECT COUNT(*) FROM duckdb_tables() WHERE table_name = 'member_work_matches' AND schema_name = 'main'`).Scan(&count); err != nil {
		t.Fatalf("lookup table member_work_matches: %v", err)
	}
	if count != 0 {
		t.Fatalf("table member_work_matches must not exist when a source table is missing")
	}
}