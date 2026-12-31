package ingest

import (
	"context"
	"path/filepath"
	"testing"
)

// TestStampAndReadProvenance checks that stampProvenance records the dataset
// version and CROID on every row of a table and that tableProvenance reads
// them back as a single constant pair.
func TestStampAndReadProvenance(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := openDuckDB(filepath.Join(tmp, "test.duckdb"))
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := ensureRorTable(ctx, tx); err != nil {
		t.Fatalf("ensureRorTable: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO ror (record, ror_id) VALUES ('{}', 'a'), ('{}', 'b')`); err != nil {
		t.Fatalf("insert ror: %v", err)
	}
	if err := stampProvenance(ctx, tx, "ror", "2.17", "ror-croid-xyz"); err != nil {
		t.Fatalf("stampProvenance: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	version, croid := tableProvenance(ctx, db, "ror")
	if version != "2.17" || croid != "ror-croid-xyz" {
		t.Fatalf("tableProvenance = %q/%q, want 2.17/ror-croid-xyz", version, croid)
	}

	var stamped int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ror WHERE dataset_version = '2.17' AND dataset_croid = 'ror-croid-xyz'`).Scan(&stamped); err != nil {
		t.Fatalf("count stamped: %v", err)
	}
	if stamped != 2 {
		t.Fatalf("stamped rows = %d, want 2", stamped)
	}
}

// TestTableProvenanceBestEffort checks that tableProvenance degrades to empty
// strings when the columns are missing (a table ingested before provenance
// stamping existed) or when the table holds no rows.
func TestTableProvenanceBestEffort(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := openDuckDB(filepath.Join(tmp, "test.duckdb"))
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(ctx, `CREATE TABLE ror (record JSON, ror_id TEXT)`); err != nil {
		t.Fatalf("create ror: %v", err)
	}
	version, croid := tableProvenance(ctx, db, "ror")
	if version != "" || croid != "" {
		t.Fatalf("tableProvenance on old-schema table = %q/%q, want ''/''", version, croid)
	}

	if _, err := db.ExecContext(ctx, `DROP TABLE ror`); err != nil {
		t.Fatalf("drop ror: %v", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := ensureRorTable(ctx, tx); err != nil {
		t.Fatalf("ensureRorTable: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	version, croid = tableProvenance(ctx, db, "ror")
	if version != "" || croid != "" {
		t.Fatalf("tableProvenance on empty table = %q/%q, want ''/''", version, croid)
	}
}
