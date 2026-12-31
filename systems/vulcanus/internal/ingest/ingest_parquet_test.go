package ingest

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestIngestParquetRor(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "test.duckdb")
	pqPath := filepath.Join(tmp, "ror.parquet")

	db, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	defer db.Close()

	// Build a parquet file with fulgora's ROR schema, including a row with
	// NULL country/status/names.
	_, err = db.ExecContext(ctx, `
		COPY (
			SELECT 'https://ror.org/02d439m40' AS ror_id,
				'University Mental Health Research Institute' AS name,
				'GR' AS country,
				'active' AS status,
				['UMHRI', 'University Mental Health Research Institute'] AS names
			UNION ALL
			SELECT 'https://ror.org/00000002', 'Beta Institute',
				CAST(NULL AS VARCHAR), CAST(NULL AS VARCHAR), CAST(NULL AS VARCHAR[])
		) TO '`+pqPath+`' (FORMAT PARQUET)`)
	if err != nil {
		t.Fatalf("write parquet: %v", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := ensureRorTable(ctx, tx); err != nil {
		t.Fatalf("ensureRorTable: %v", err)
	}
	n, err := ingestParquetRor(ctx, tx, pqPath, testLogger())
	if err != nil {
		t.Fatalf("ingestParquetRor: %v", err)
	}
	if n != 2 {
		t.Errorf("rows = %d, want 2", n)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	var nameCount int
	if err := db.QueryRowContext(ctx,
		`SELECT json_array_length(names) FROM ror WHERE ror_id = 'https://ror.org/02d439m40'`).Scan(&nameCount); err != nil {
		t.Fatalf("query ror: %v", err)
	}
	if nameCount != 2 {
		t.Errorf("names length = %d, want 2", nameCount)
	}
	var country, status string
	if err := db.QueryRowContext(ctx,
		`SELECT country, status FROM ror WHERE ror_id = 'https://ror.org/02d439m40'`).Scan(&country, &status); err != nil {
		t.Fatalf("query ror: %v", err)
	}
	if country != "GR" || status != "active" {
		t.Errorf("country/status = %q/%q, want GR/active", country, status)
	}

	var nullCountry, nullStatus string
	var nullNames int
	if err := db.QueryRowContext(ctx,
		`SELECT country, status, json_array_length(names) FROM ror WHERE ror_id = 'https://ror.org/00000002'`).
		Scan(&nullCountry, &nullStatus, &nullNames); err != nil {
		t.Fatalf("query ror null row: %v", err)
	}
	if nullCountry != "" || nullStatus != "" || nullNames != 0 {
		t.Errorf("null row = %q/%q/names=%d, want ''/''/0", nullCountry, nullStatus, nullNames)
	}
}

func TestIngestParquetRetractionWatch(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "test.duckdb")
	pqPath := filepath.Join(tmp, "retractionwatch.parquet")

	db, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	defer db.Close()

	_, err = db.ExecContext(ctx, `
		COPY (
			SELECT '10.1/orig' AS original_paper_doi, '10.1/retr' AS retraction_doi,
				'A Study' AS paper_title
			UNION ALL
			SELECT CAST(NULL AS VARCHAR), '10.1/retr2', CAST(NULL AS VARCHAR)
		) TO '`+pqPath+`' (FORMAT PARQUET)`)
	if err != nil {
		t.Fatalf("write parquet: %v", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := ensureRetractionWatchTable(ctx, tx); err != nil {
		t.Fatalf("ensureRetractionWatchTable: %v", err)
	}
	if _, err := ingestParquetRetractionWatch(ctx, tx, pqPath, testLogger()); err != nil {
		t.Fatalf("ingestParquetRetractionWatch: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	var origDOI, retrDOI string
	if err := db.QueryRowContext(ctx,
		`SELECT original_paper_doi, retraction_doi FROM retractionwatch WHERE retraction_doi = '10.1/retr'`).
		Scan(&origDOI, &retrDOI); err != nil {
		t.Fatalf("query retractionwatch: %v", err)
	}
	if origDOI != "10.1/orig" {
		t.Errorf("original_paper_doi = %q, want 10.1/orig", origDOI)
	}

	var nullOrig string
	if err := db.QueryRowContext(ctx,
		`SELECT original_paper_doi FROM retractionwatch WHERE retraction_doi = '10.1/retr2'`).
		Scan(&nullOrig); err != nil {
		t.Fatalf("query retractionwatch null row: %v", err)
	}
	if nullOrig != "" {
		t.Errorf("null original_paper_doi = %q, want ''", nullOrig)
	}
}

func TestIngestParquetMemberInfo(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "test.duckdb")
	pqPath := filepath.Join(tmp, "member_info.parquet")

	db, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	defer db.Close()

	// Build a parquet file with fulgora's member_info schema, including a row
	// with NULL primary_name and NULL names.
	_, err = db.ExecContext(ctx, `
		COPY (
			SELECT 2895 AS id, 'Elsevier' AS primary_name,
				['Elsevier', 'RELX'] AS names
			UNION ALL
			SELECT 1, CAST(NULL AS VARCHAR), CAST(NULL AS VARCHAR[])
		) TO '`+pqPath+`' (FORMAT PARQUET)`)
	if err != nil {
		t.Fatalf("write parquet: %v", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := ensureMemberInfoTable(ctx, tx); err != nil {
		t.Fatalf("ensureMemberInfoTable: %v", err)
	}
	n, err := ingestParquetMemberInfo(ctx, tx, pqPath, testLogger())
	if err != nil {
		t.Fatalf("ingestParquetMemberInfo: %v", err)
	}
	if n != 2 {
		t.Errorf("rows = %d, want 2", n)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// The member id must be stored as text so it matches the string member id
	// carried in nauvis records.
	var memberID, name string
	var nameCount int
	if err := db.QueryRowContext(ctx,
		`SELECT member_id, primary_name, json_array_length(names) FROM member_info WHERE member_id = '2895'`).
		Scan(&memberID, &name, &nameCount); err != nil {
		t.Fatalf("query member_info: %v", err)
	}
	if memberID != "2895" || name != "Elsevier" || nameCount != 2 {
		t.Errorf("member_id/name/names = %q/%q/%d, want 2895/Elsevier/2", memberID, name, nameCount)
	}

	var nullName string
	var nullNames int
	if err := db.QueryRowContext(ctx,
		`SELECT primary_name, json_array_length(names) FROM member_info WHERE member_id = '1'`).
		Scan(&nullName, &nullNames); err != nil {
		t.Fatalf("query member_info null row: %v", err)
	}
	if nullName != "" || nullNames != 0 {
		t.Errorf("null row = %q/names=%d, want ''/0", nullName, nullNames)
	}
}
