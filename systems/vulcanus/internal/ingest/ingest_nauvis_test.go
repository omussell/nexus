package ingest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/nexus/vulcanus/internal/fulgora"
	"github.com/nexus/vulcanus/internal/nauvis"
)

// newNauvisTestStore creates a nauvis SQLite database with the given registry
// rows (doi, croid, file) and returns an opened Store.
func newNauvisTestStore(t *testing.T, path string, rows ...[3]string) *nauvis.Store {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE nauvis (doi TEXT, croid TEXT, file TEXT)`); err != nil {
		t.Fatalf("create nauvis table: %v", err)
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO nauvis (doi, croid, file) VALUES (?, ?, ?)`, r[0], r[1], r[2]); err != nil {
			t.Fatalf("insert registry row: %v", err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close sqlite: %v", err)
	}
	store, err := nauvis.Open(path)
	if err != nil {
		t.Fatalf("open nauvis store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestRunNauvisNDJSONUsesRegistry checks that NDJSON ingest reads the files the
// registry records (relative to the data root) and ignores unregistered files
// in the directory, and that DOIs are stored lower-cased.
func TestRunNauvisNDJSONUsesRegistry(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "root")

	writeFile(t, filepath.Join(root, "out", "0.json"),
		`{"DOI":"10.1/A","funder":[{"name":"F"}],"author":[]}`+"\n"+
			`{"DOI":"10.2/b"}`+"\n")
	writeFile(t, filepath.Join(root, "stray.json"), `{"DOI":"10.9/c"}`+"\n")

	store := newNauvisTestStore(t, filepath.Join(tmp, "nauvis.db"),
		[3]string{"10.1/a", "croid1", "out/0.json"},
		[3]string{"10.2/b", "", "out/0.json"},
	)

	dbPath := filepath.Join(tmp, "v.duckdb")
	n, err := Run(ctx, store, root, dbPath, false, testLogger())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if n != 2 {
		t.Errorf("ingested %d rows, want 2 (stray root file must be ignored)", n)
	}

	db, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	defer db.Close()

	rows, err := db.QueryContext(ctx, `SELECT doi, croid FROM nauvis ORDER BY doi`)
	if err != nil {
		t.Fatalf("query nauvis: %v", err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var doi, croid string
		if err := rows.Scan(&doi, &croid); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, doi+"/"+croid)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	want := []string{"10.1/a/croid1", "10.2/b/"}
	if len(got) != len(want) {
		t.Fatalf("nauvis rows = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestRunNauvisParquetUsesParquetSubdir checks that parquet ingest finds the
// CROID-named files under <data root>/parquet.
func TestRunNauvisParquetUsesParquetSubdir(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "root")

	store := newNauvisTestStore(t, filepath.Join(tmp, "nauvis.db"),
		[3]string{"10.1/a", "croidX", "out/0.json"},
	)

	// Make the CROID-named parquet where nauvis writes them.
	if err := os.MkdirAll(filepath.Join(root, "parquet"), 0o755); err != nil {
		t.Fatalf("mkdir parquet: %v", err)
	}
	mk, err := openDuckDB(filepath.Join(tmp, "mk.duckdb"))
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	pqPath := filepath.Join(root, "parquet", "croidX.parquet")
	if _, err := mk.ExecContext(ctx, `
		COPY (SELECT '10.1/a' AS doi, ['F'] AS funder_name, CAST(NULL AS VARCHAR[]) AS author_name)
		TO '`+pqPath+`' (FORMAT PARQUET)`); err != nil {
		t.Fatalf("write parquet: %v", err)
	}
	mk.Close()

	dbPath := filepath.Join(tmp, "v.duckdb")
	n, err := Run(ctx, store, root, dbPath, true, testLogger())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if n != 1 {
		t.Errorf("ingested %d rows, want 1", n)
	}

	db, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	defer db.Close()
	var doi, croid string
	if err := db.QueryRowContext(ctx, `SELECT doi, croid FROM nauvis`).Scan(&doi, &croid); err != nil {
		t.Fatalf("query nauvis: %v", err)
	}
	if doi != "10.1/a" || croid != "croidX" {
		t.Errorf("doi/croid = %q/%q, want 10.1/a/croidX", doi, croid)
	}
}

// TestRunFulgoraRetractionWatchNormalizesDOI checks that the retractionwatch
// NDJSON path stores original_paper_doi lower-cased, so it matches the
// normalized nauvis DOI in the retractions join.
func TestRunFulgoraRetractionWatchNormalizesDOI(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "fulgora")

	writeFile(t, filepath.Join(root, "retractionwatch", "output", "rw.json"),
		`{"OriginalPaperDOI":"10.1/ORIG","RetractionDOI":"10.1/RET"}`+"\n")

	db, err := sql.Open("sqlite", filepath.Join(tmp, "fulgora.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE datasets (
		id INTEGER PRIMARY KEY AUTOINCREMENT, source TEXT NOT NULL, version TEXT NOT NULL,
		collected_at TEXT NOT NULL, initial_input TEXT NOT NULL, output TEXT NOT NULL, croid TEXT)`); err != nil {
		t.Fatalf("create datasets: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE latest (source TEXT PRIMARY KEY, version TEXT NOT NULL, dataset_id INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create latest: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO datasets (source, version, collected_at, initial_input, output)
		VALUES ('retractionwatch', 'v1', '2026-01-01T00:00:00Z', '', 'retractionwatch/output/rw.json')`); err != nil {
		t.Fatalf("insert dataset: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO latest (source, version, dataset_id) VALUES ('retractionwatch', 'v1', 1)`); err != nil {
		t.Fatalf("insert latest: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close sqlite: %v", err)
	}

	fstore, err := fulgora.Open(filepath.Join(tmp, "fulgora.db"), root)
	if err != nil {
		t.Fatalf("open fulgora store: %v", err)
	}
	defer fstore.Close()

	dbPath := filepath.Join(tmp, "v.duckdb")
	if _, err := Run(ctx, fstore, root, dbPath, false, testLogger()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	ddb, err := openDuckDB(dbPath)
	if err != nil {
		t.Fatalf("openDuckDB: %v", err)
	}
	defer ddb.Close()
	var orig, retr string
	if err := ddb.QueryRowContext(ctx, `SELECT original_paper_doi, retraction_doi FROM retractionwatch`).Scan(&orig, &retr); err != nil {
		t.Fatalf("query retractionwatch: %v", err)
	}
	if orig != "10.1/orig" {
		t.Errorf("original_paper_doi = %q, want 10.1/orig", orig)
	}
	if retr != "10.1/RET" {
		t.Errorf("retraction_doi = %q, want 10.1/RET (notice DOI kept as-is)", retr)
	}
}
