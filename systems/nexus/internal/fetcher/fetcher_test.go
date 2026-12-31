package fetcher_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/duckdb/duckdb-go/v2"
	_ "modernc.org/sqlite"

	"github.com/nexus/nexus/internal/db"
	"github.com/nexus/nexus/internal/fetcher"
	"github.com/nexus/nexus/internal/migrate"
	"github.com/nexus/nexus/internal/store"
)

func openDuckDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	conn, err := duckdb.NewConnector(path, nil)
	if err != nil {
		t.Fatalf("connect duckdb: %v", err)
	}
	db := sql.OpenDB(conn)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func openSQLiteDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	conn, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	conn.SetMaxOpenConns(1)
	return conn
}

func openNexusStore(t *testing.T, path string) *store.Store {
	t.Helper()
	conn := openSQLiteDB(t, path)
	if err := migrate.Apply(context.Background(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s, err := store.New(conn, db.New(conn))
	if err != nil {
		t.Fatalf("store new: %v", err)
	}
	return s
}

func setupDuckDB(t *testing.T, db *sql.DB, rorCroid, retrCroid string) {
	t.Helper()
	_, err := db.Exec(`
		CREATE TABLE nauvis (
			record JSON,
			croid TEXT,
			doi TEXT
		);
		CREATE TABLE ror_funder_matches (
			nauvis_item_doi TEXT,
			name TEXT,
			ror_id TEXT,
			ror_name TEXT,
			confidence DOUBLE,
			dataset_version TEXT,
			dataset_croid TEXT
		);
		CREATE TABLE ror_affiliation_matches (
			nauvis_item_doi TEXT,
			name TEXT,
			ror_id TEXT,
			ror_name TEXT,
			confidence DOUBLE,
			dataset_version TEXT,
			dataset_croid TEXT
		);
		CREATE TABLE retractionwatch (
			record JSON,
			original_paper_doi TEXT,
			retraction_doi TEXT,
			dataset_version TEXT,
			dataset_croid TEXT
		);
	`)
	if err != nil {
		t.Fatalf("create duckdb tables: %v", err)
	}

	// Insert nauvis records.
	_, err = db.Exec(`
		INSERT INTO nauvis (croid, doi, record) VALUES
			('nauvis1croidxxxxxxxxxxxxxxxxxxxxxx', '10.1/test', '{"title":"Test 1"}'),
			('nauvis2croidxxxxxxxxxxxxxxxxxxxxxx', '10.2/test', '{"title":"Test 2"}'),
			('nauvis3croidxxxxxxxxxxxxxxxxxxxxxx', '10.3/test', '{"title":"Test 3"}');
	`)
	if err != nil {
		t.Fatalf("insert nauvis: %v", err)
	}

	// Insert ROR funder matches.
	_, err = db.Exec(`
		INSERT INTO ror_funder_matches (nauvis_item_doi, name, ror_id, ror_name, confidence, dataset_version, dataset_croid) VALUES
			('10.1/test', 'NSF', '01234abcd', 'National Science Foundation', 98.5, '1.63', ?);
	`, rorCroid)
	if err != nil {
		t.Fatalf("insert ror_funder: %v", err)
	}

	// Insert ROR affiliation matches.
	_, err = db.Exec(`
		INSERT INTO ror_affiliation_matches (nauvis_item_doi, name, ror_id, ror_name, confidence, dataset_version, dataset_croid) VALUES
			('10.2/test', 'MIT', '05678efgh', 'Massachusetts Institute of Technology', 97.0, '1.63', ?);
	`, rorCroid)
	if err != nil {
		t.Fatalf("insert ror_affil: %v", err)
	}

	// Insert retraction matches.
	_, err = db.Exec(`
		INSERT INTO retractionwatch (original_paper_doi, retraction_doi, record, dataset_version, dataset_croid) VALUES
			('10.3/test', '10.99/retraction', '{"reason":"Error"}', '2026-08-15', ?);
	`, retrCroid)
	if err != nil {
		t.Fatalf("insert retraction: %v", err)
	}
}

// Entity CROIDs seeded by setupFulgoraDB for the identifiers used in
// setupDuckDB: ROR IDs '01234abcd' (NSF) and '05678efgh' (MIT), plus the
// retraction notice DOI '10.99/retraction'.
const (
	orgNSF    = "fulgora_orga_croidxxxxxxxxxxxxxxx"
	orgMIT    = "fulgora_orgb_croidxxxxxxxxxxxxxxx"
	orgC      = "fulgora_orgc_croidxxxxxxxxxxxxxxx"
	noticeRet = "fulgora_notic_croidxxxxxxxxxxxxxxx"
)

// Dataset CROIDs and versions setupDuckDB stamps onto the vulcanus tables,
// matching the fulgora registry setupFulgoraDB seeds.
const (
	rorDatasetCroid    = "fulgora_ror_croidxxxxxxxxxxxxxxxxxxxx"
	rorDatasetVersion  = "1.63"
	retrDatasetCroid   = "fulgora_retr_croidxxxxxxxxxxxxxxxxxxxx"
	retrDatasetVersion = "2026-08-15"
)

// Expected evidence JSON for relationships derived from each dataset.
const (
	rorEvidence  = `{"source":"ror","dataset_version":"1.63","dataset_croid":"` + rorDatasetCroid + `"}`
	retrEvidence = `{"source":"retractionwatch","dataset_version":"2026-08-15","dataset_croid":"` + retrDatasetCroid + `"}`
)

func setupFulgoraDB(t *testing.T, db *sql.DB, rorCroid, retrCroid string) {
	t.Helper()
	_, err := db.Exec(`
		CREATE TABLE datasets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source TEXT NOT NULL,
			version TEXT NOT NULL,
			collected_at TEXT NOT NULL,
			initial_input TEXT NOT NULL,
			output TEXT NOT NULL,
			croid TEXT,
			UNIQUE (source, version)
		);
		CREATE TABLE latest (
			source TEXT PRIMARY KEY,
			version TEXT NOT NULL,
			dataset_id INTEGER NOT NULL REFERENCES datasets (id)
		);
		CREATE TABLE entities (
			source TEXT NOT NULL,
			entity_id TEXT NOT NULL,
			croid TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (source, entity_id)
		);
	`)
	if err != nil {
		t.Fatalf("create fulgora tables: %v", err)
	}

	_, err = db.Exec(`
		INSERT INTO datasets (source, version, collected_at, initial_input, output, croid) VALUES
			('ror', '1.63', '2024-01-01T00:00:00Z', 'input/ror', 'output/ror', ?),
			('retractionwatch', '2026-08-15', '2024-01-01T00:00:00Z', 'input/retr', 'output/retr', ?);
	`, rorCroid, retrCroid)
	if err != nil {
		t.Fatalf("insert fulgora datasets: %v", err)
	}

	_, err = db.Exec(`
		INSERT INTO latest (source, version, dataset_id) VALUES
			('ror', '1.63', 1),
			('retractionwatch', '2026-08-15', 2);
	`)
	if err != nil {
		t.Fatalf("insert fulgora latest: %v", err)
	}

	_, err = db.Exec(`
		INSERT INTO entities (source, entity_id, croid, created_at) VALUES
			('ror', '01234abcd', ?, '2024-01-01T00:00:00Z'),
			('ror', '05678efgh', ?, '2024-01-01T00:00:00Z'),
			('retractionwatch', '10.99/retraction', ?, '2024-01-01T00:00:00Z');
	`, orgNSF, orgMIT, noticeRet)
	if err != nil {
		t.Fatalf("insert fulgora entities: %v", err)
	}
}

func TestRunGeneratesRelationships(t *testing.T) {
	t.Run("all three relationship types", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		setupDuckDB(t, vulcanusDB, rorDatasetCroid, retrDatasetCroid)

		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		setupFulgoraDB(t, fulgoraDB, rorDatasetCroid, retrDatasetCroid)

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("fetcher.Run: %v", err)
		}

		// Should have exactly 5 relationships (2 per bidirectional match, 1 for affiliation).
		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		if len(all) != 5 {
			t.Fatalf("expected 5 relationships, got %d", len(all))
		}

		// Nauvis item 1 → ROR organization entity (is-funded-by / funds),
		// item 2 → ROR organization entity (ror_affiliation),
		// item 3 → retraction notice entity (is-retracted-by / retracts).
		foundRorFunder := false
		foundFunds := false
		foundRorAffil := false
		foundIsRetractedBy := false
		foundRetracts := false
		for _, r := range all {
			if r.Source == "nauvis1croidxxxxxxxxxxxxxxxxxxxxxx" && r.Relationship == "is-funded-by" {
				foundRorFunder = true
				if r.Target != orgNSF {
					t.Fatalf("is-funded-by target = %q, want %q", r.Target, orgNSF)
				}
				if r.Evidence != rorEvidence {
					t.Fatalf("is-funded-by evidence = %q, want %q", r.Evidence, rorEvidence)
				}
			}
			if r.Source == orgNSF && r.Relationship == "funds" {
				foundFunds = true
				if r.Target != "nauvis1croidxxxxxxxxxxxxxxxxxxxxxx" {
					t.Fatalf("funds target = %q, want nauvis1croidxxxxxxxxxxxxxxxxxxxxxx", r.Target)
				}
				if r.Evidence != rorEvidence {
					t.Fatalf("funds evidence = %q, want %q", r.Evidence, rorEvidence)
				}
			}
			if r.Source == "nauvis2croidxxxxxxxxxxxxxxxxxxxxxx" && r.Relationship == "ror_affiliation" {
				foundRorAffil = true
				if r.Target != orgMIT {
					t.Fatalf("ror_affiliation target = %q, want %q", r.Target, orgMIT)
				}
				if r.Evidence != rorEvidence {
					t.Fatalf("ror_affiliation evidence = %q, want %q", r.Evidence, rorEvidence)
				}
			}
			if r.Source == "nauvis3croidxxxxxxxxxxxxxxxxxxxxxx" && r.Relationship == "is-retracted-by" {
				foundIsRetractedBy = true
				if r.Target != noticeRet {
					t.Fatalf("is-retracted-by target = %q, want %q", r.Target, noticeRet)
				}
				if r.Evidence != retrEvidence {
					t.Fatalf("is-retracted-by evidence = %q, want %q", r.Evidence, retrEvidence)
				}
			}
			if r.Source == noticeRet && r.Relationship == "retracts" {
				foundRetracts = true
				if r.Target != "nauvis3croidxxxxxxxxxxxxxxxxxxxxxx" {
					t.Fatalf("retracts target = %q, want nauvis3croidxxxxxxxxxxxxxxxxxxxxxx", r.Target)
				}
				if r.Evidence != retrEvidence {
					t.Fatalf("retracts evidence = %q, want %q", r.Evidence, retrEvidence)
				}
			}
		}
		if !foundRorFunder {
			t.Fatal("missing is-funded-by relationship for nauvis item 1")
		}
		if !foundFunds {
			t.Fatal("missing funds relationship for nauvis item 1")
		}
		if !foundRorAffil {
			t.Fatal("missing ror_affiliation relationship for nauvis item 2")
		}
		if !foundIsRetractedBy {
			t.Fatal("missing is-retracted-by relationship for nauvis item 3")
		}
		if !foundRetracts {
			t.Fatal("missing retracts relationship for nauvis item 3")
		}

		// The fetch recorded every entity CROID it resolved from fulgora.
		ndb := openSQLiteDB(t, nexusPath)
		var n int
		if err := ndb.QueryRow(`SELECT COUNT(*) FROM entity_croids WHERE source = 'ror'`).Scan(&n); err != nil {
			t.Fatalf("count ror entity_croids: %v", err)
		}
		if n != 2 {
			t.Fatalf("ror entity_croids = %d, want 2", n)
		}
	})

	t.Run("idempotent — no duplicates on second run", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		setupDuckDB(t, vulcanusDB, rorDatasetCroid, retrDatasetCroid)

		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		setupFulgoraDB(t, fulgoraDB, rorDatasetCroid, retrDatasetCroid)

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("first Run: %v", err)
		}

		firstCount, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll first: %v", err)
		}

		// Run again — should not create duplicates.
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("second Run: %v", err)
		}

		secondCount, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll second: %v", err)
		}

		if len(secondCount) != len(firstCount) {
			t.Fatalf("expected %d relationships after second run, got %d", len(firstCount), len(secondCount))
		}
		for _, r := range secondCount {
			if r.Evidence == "" {
				t.Fatalf("relationship %s → %s lost its evidence on re-run", r.Source, r.Target)
			}
		}
	})

	t.Run("evidence refreshed when provenance changes", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		setupDuckDB(t, vulcanusDB, rorDatasetCroid, retrDatasetCroid)

		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		setupFulgoraDB(t, fulgoraDB, rorDatasetCroid, retrDatasetCroid)

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("first Run: %v", err)
		}

		vulcanusDB = openDuckDB(t, vulcanusPath)

		// Vulcanus ingests a newer dataset and re-matches: provenance on the
		// source tables changes.
		if _, err := vulcanusDB.Exec(`
			UPDATE ror_funder_matches SET dataset_version = '9.9', dataset_croid = 'new-ror-croid';
			UPDATE ror_affiliation_matches SET dataset_version = '9.9', dataset_croid = 'new-ror-croid';
			UPDATE retractionwatch SET dataset_version = '2027-01-01', dataset_croid = 'new-retr-croid';
		`); err != nil {
			t.Fatalf("update provenance: %v", err)
		}

		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("second Run: %v", err)
		}

		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		if len(all) != 5 {
			t.Fatalf("expected 5 relationships, got %d", len(all))
		}
		wantRor := `{"source":"ror","dataset_version":"9.9","dataset_croid":"new-ror-croid"}`
		wantRetr := `{"source":"retractionwatch","dataset_version":"2027-01-01","dataset_croid":"new-retr-croid"}`
		for _, r := range all {
			switch r.Relationship {
			case "is-funded-by", "funds", "ror_affiliation":
				if r.Evidence != wantRor {
					t.Fatalf("%s evidence = %q, want %q", r.Relationship, r.Evidence, wantRor)
				}
			case "is-retracted-by", "retracts":
				if r.Evidence != wantRetr {
					t.Fatalf("%s evidence = %q, want %q", r.Relationship, r.Evidence, wantRetr)
				}
			}
		}
	})

	t.Run("no nauvis croids — no relationships", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		_, err := vulcanusDB.Exec(`
			CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT);
			CREATE TABLE ror_funder_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE ror_affiliation_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE retractionwatch (record JSON, original_paper_doi TEXT, retraction_doi TEXT);
		`)
		if err != nil {
			t.Fatalf("create tables: %v", err)
		}
		// Tables exist but have no data.

		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		setupFulgoraDB(t, fulgoraDB,
			"fulgora_ror_croidxxxxxxxxxxxxxxxxxxxx",
			"fulgora_retr_croidxxxxxxxxxxxxxxxxxxxx")

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("fetcher.Run: %v", err)
		}

		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		if len(all) != 0 {
			t.Fatalf("expected 0 relationships, got %d", len(all))
		}
	})

	t.Run("only ROR matching produces ror_funder and ror_affiliation", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		_, err := vulcanusDB.Exec(`
			CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT);
			CREATE TABLE ror_funder_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE ror_affiliation_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE retractionwatch (record JSON, original_paper_doi TEXT, retraction_doi TEXT);
		`)
		if err != nil {
			t.Fatalf("create tables: %v", err)
		}
		_, err = vulcanusDB.Exec(`
			INSERT INTO nauvis (croid, doi, record) VALUES ('nauvis1croidxxxxxxxxxxxxxxxxxxxxxx', '10.1/test', '{}');
			INSERT INTO ror_funder_matches (nauvis_item_doi, name, ror_id, ror_name, confidence) VALUES ('10.1/test', 'NSF', '01', 'NSO', 98.0);
		`)
		if err != nil {
			t.Fatalf("insert: %v", err)
		}

		// Fulgora has ROR dataset but no retraction dataset.
		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		_, err = fulgoraDB.Exec(`
			CREATE TABLE datasets (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				source TEXT NOT NULL,
				version TEXT NOT NULL,
				collected_at TEXT NOT NULL,
				initial_input TEXT NOT NULL,
				output TEXT NOT NULL,
				croid TEXT,
				UNIQUE (source, version)
			);
			CREATE TABLE latest (
				source TEXT PRIMARY KEY,
				version TEXT NOT NULL,
				dataset_id INTEGER NOT NULL REFERENCES datasets (id)
			);
			CREATE TABLE entities (
				source TEXT NOT NULL,
				entity_id TEXT NOT NULL,
				croid TEXT NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY (source, entity_id)
			);
		`)
		if err != nil {
			t.Fatalf("create fulgora tables: %v", err)
		}
		_, err = fulgoraDB.Exec(`
			INSERT INTO datasets (source, version, collected_at, initial_input, output, croid) VALUES
				('ror', '1.63', '2024-01-01T00:00:00Z', 'input/ror', 'output/ror', 'fulgora_ror_croidxxxxxxxxxxxxxxxxxxxx');
			INSERT INTO latest (source, version, dataset_id) VALUES ('ror', '1.63', 1);
			INSERT INTO entities (source, entity_id, croid, created_at) VALUES
				('ror', '01', ?, '2024-01-01T00:00:00Z');
		`, orgC)
		if err != nil {
			t.Fatalf("insert fulgora: %v", err)
		}

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("fetcher.Run: %v", err)
		}

		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		if len(all) != 2 {
			t.Fatalf("expected 2 relationships, got %d", len(all))
		}
		relationships := []string{all[0].Relationship, all[1].Relationship}
		if all[0].Relationship != "is-funded-by" && all[1].Relationship != "is-funded-by" {
			t.Fatalf("missing is-funded-by, got %v", relationships)
		}
		if all[0].Relationship != "funds" && all[1].Relationship != "funds" {
			t.Fatalf("missing funds, got %v", relationships)
		}
		for _, r := range all {
			if r.Target != orgC && r.Source != orgC {
				t.Fatalf("relationship endpoints = %q → %q, want the organization CROID %q", r.Source, r.Target, orgC)
			}
		}
	})

	t.Run("ror id without entity croid produces no relationship", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		_, err := vulcanusDB.Exec(`
			CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT);
			CREATE TABLE ror_funder_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE ror_affiliation_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE retractionwatch (record JSON, original_paper_doi TEXT, retraction_doi TEXT);
		`)
		if err != nil {
			t.Fatalf("create tables: %v", err)
		}
		_, err = vulcanusDB.Exec(`
			INSERT INTO nauvis (croid, doi, record) VALUES ('nauvis1croidxxxxxxxxxxxxxxxxxxxxxx', '10.1/test', '{}');
			INSERT INTO ror_funder_matches (nauvis_item_doi, name, ror_id, ror_name, confidence) VALUES ('10.1/test', 'NSF', '01234abcd', 'NSO', 98.0);
		`)
		if err != nil {
			t.Fatalf("insert: %v", err)
		}

		// Fulgora has the ROR dataset but no entity CROID for '01234abcd'.
		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		_, err = fulgoraDB.Exec(`
			CREATE TABLE datasets (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				source TEXT NOT NULL,
				version TEXT NOT NULL,
				collected_at TEXT NOT NULL,
				initial_input TEXT NOT NULL,
				output TEXT NOT NULL,
				croid TEXT,
				UNIQUE (source, version)
			);
			CREATE TABLE latest (
				source TEXT PRIMARY KEY,
				version TEXT NOT NULL,
				dataset_id INTEGER NOT NULL REFERENCES datasets (id)
			);
			CREATE TABLE entities (
				source TEXT NOT NULL,
				entity_id TEXT NOT NULL,
				croid TEXT NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY (source, entity_id)
			);
			INSERT INTO datasets (source, version, collected_at, initial_input, output, croid) VALUES
				('ror', '1.63', '2024-01-01T00:00:00Z', 'input/ror', 'output/ror', 'fulgora_ror_croidxxxxxxxxxxxxxxxxxxxx');
			INSERT INTO latest (source, version, dataset_id) VALUES ('ror', '1.63', 1);
		`)
		if err != nil {
			t.Fatalf("insert fulgora: %v", err)
		}

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("fetcher.Run: %v", err)
		}

		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		if len(all) != 0 {
			t.Fatalf("expected 0 relationships, got %d", len(all))
		}
	})

	t.Run("retraction doi without entity croid produces no relationship", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		_, err := vulcanusDB.Exec(`
			CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT);
			CREATE TABLE ror_funder_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE ror_affiliation_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE retractionwatch (record JSON, original_paper_doi TEXT, retraction_doi TEXT);
		`)
		if err != nil {
			t.Fatalf("create tables: %v", err)
		}
		_, err = vulcanusDB.Exec(`
			INSERT INTO nauvis (croid, doi, record) VALUES ('nauvis3croidxxxxxxxxxxxxxxxxxxxxxx', '10.3/test', '{}');
			INSERT INTO retractionwatch (original_paper_doi, retraction_doi, record) VALUES
				('10.3/test', '10.99/unknown', '{"reason":"Error"}'),
				('10.3/test', '', '{"reason":"Error"}');
		`)
		if err != nil {
			t.Fatalf("insert: %v", err)
		}

		// Fulgora has the retractionwatch dataset but no entity CROIDs for it.
		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		_, err = fulgoraDB.Exec(`
			CREATE TABLE datasets (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				source TEXT NOT NULL,
				version TEXT NOT NULL,
				collected_at TEXT NOT NULL,
				initial_input TEXT NOT NULL,
				output TEXT NOT NULL,
				croid TEXT,
				UNIQUE (source, version)
			);
			CREATE TABLE latest (
				source TEXT PRIMARY KEY,
				version TEXT NOT NULL,
				dataset_id INTEGER NOT NULL REFERENCES datasets (id)
			);
			CREATE TABLE entities (
				source TEXT NOT NULL,
				entity_id TEXT NOT NULL,
				croid TEXT NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY (source, entity_id)
			);
			INSERT INTO datasets (source, version, collected_at, initial_input, output, croid) VALUES
				('retractionwatch', '2026-08-15', '2024-01-01T00:00:00Z', 'input/retr', 'output/retr', 'fulgora_retr_croidxxxxxxxxxxxxxxxxxxxx');
			INSERT INTO latest (source, version, dataset_id) VALUES ('retractionwatch', '2026-08-15', 1);
		`)
		if err != nil {
			t.Fatalf("insert fulgora: %v", err)
		}

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("fetcher.Run: %v", err)
		}

		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		if len(all) != 0 {
			t.Fatalf("expected 0 relationships, got %d", len(all))
		}
	})

	t.Run("one notice retracting two papers links both", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		_, err := vulcanusDB.Exec(`
			CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT);
			CREATE TABLE ror_funder_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE ror_affiliation_matches (nauvis_item_doi TEXT, name TEXT, ror_id TEXT, ror_name TEXT, confidence DOUBLE);
			CREATE TABLE retractionwatch (record JSON, original_paper_doi TEXT, retraction_doi TEXT);
		`)
		if err != nil {
			t.Fatalf("create tables: %v", err)
		}
		_, err = vulcanusDB.Exec(`
			INSERT INTO nauvis (croid, doi, record) VALUES
				('nauvis3croidxxxxxxxxxxxxxxxxxxxxxx', '10.3/test', '{}'),
				('nauvis4croidxxxxxxxxxxxxxxxxxxxxxx', '10.4/test', '{}');
			INSERT INTO retractionwatch (original_paper_doi, retraction_doi, record) VALUES
				('10.3/test', '10.99/retraction', '{"reason":"Error"}'),
				('10.4/test', '10.99/retraction', '{"reason":"Error"}');
		`)
		if err != nil {
			t.Fatalf("insert: %v", err)
		}

		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		setupFulgoraDB(t, fulgoraDB,
			"fulgora_ror_croidxxxxxxxxxxxxxxxxxxxx",
			"fulgora_retr_croidxxxxxxxxxxxxxxxxxxxx")

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("fetcher.Run: %v", err)
		}

		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		// 2 papers × (is-retracted-by + retracts), all against the one notice.
		if len(all) != 4 {
			t.Fatalf("expected 4 relationships, got %d", len(all))
		}
		for _, r := range all {
			if r.Relationship != "is-retracted-by" && r.Relationship != "retracts" {
				t.Fatalf("unexpected relationship %q", r.Relationship)
			}
			if r.Relationship == "is-retracted-by" && r.Target != noticeRet {
				t.Fatalf("is-retracted-by target = %q, want %q", r.Target, noticeRet)
			}
			if r.Relationship == "retracts" && r.Source != noticeRet {
				t.Fatalf("retracts source = %q, want %q", r.Source, noticeRet)
			}
		}
	})
}

// Member identifiers for TestRunGeneratesMemberRelationships: the fulgora
// entity CROID of roster member '140' and the evidence JSON the member_info
// dataset provenance produces.
const (
	memberCroid    = "fulgora_membe_croidxxxxxxxxxxxxxxx"
	memberEvidence = `{"source":"member_info","dataset_version":"2026-12-31","dataset_croid":"fulgora_member_croidxxxxxxxxxxxxxx"}`
)

func TestRunGeneratesMemberRelationships(t *testing.T) {
	t.Run("member deposits a work", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		_, err := vulcanusDB.Exec(`
			CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT);
			CREATE TABLE member_work_matches (
				nauvis_item_doi TEXT,
				member_id TEXT,
				member_name TEXT,
				dataset_version TEXT,
				dataset_croid TEXT
			);
			INSERT INTO nauvis (croid, doi, record) VALUES ('nauvis1croidxxxxxxxxxxxxxxxxxxxxxx', '10.1/test', '{}');
			INSERT INTO member_work_matches (nauvis_item_doi, member_id, member_name, dataset_version, dataset_croid) VALUES
				('10.1/test', '140', 'Emerald', '2026-12-31', 'fulgora_member_croidxxxxxxxxxxxxxx');
		`)
		if err != nil {
			t.Fatalf("create tables: %v", err)
		}

		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		_, err = fulgoraDB.Exec(`
			CREATE TABLE entities (
				source TEXT NOT NULL,
				entity_id TEXT NOT NULL,
				croid TEXT NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY (source, entity_id)
			);
			INSERT INTO entities (source, entity_id, croid, created_at) VALUES ('member_info', '140', 'fulgora_membe_croidxxxxxxxxxxxxxxx', '2024-01-01T00:00:00Z');
		`)
		if err != nil {
			t.Fatalf("insert fulgora: %v", err)
		}

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("fetcher.Run: %v", err)
		}

		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		if len(all) != 2 {
			t.Fatalf("expected 2 relationships, got %d", len(all))
		}
		for _, r := range all {
			switch r.Relationship {
			case "is-deposited-by":
				if r.Source != "nauvis1croidxxxxxxxxxxxxxxxxxxxxxx" || r.Target != memberCroid {
					t.Fatalf("is-deposited-by = %q → %q, want work → member", r.Source, r.Target)
				}
			case "deposits":
				if r.Source != memberCroid || r.Target != "nauvis1croidxxxxxxxxxxxxxxxxxxxxxx" {
					t.Fatalf("deposits = %q → %q, want member → work", r.Source, r.Target)
				}
			default:
				t.Fatalf("unexpected relationship %q", r.Relationship)
			}
			if r.Evidence != memberEvidence {
				t.Fatalf("%s evidence = %q, want %q", r.Relationship, r.Evidence, memberEvidence)
			}
		}

		// The fetch recorded the entity CROIDs it resolved, so nexus can
		// look a member's CROID up by id.
		ndb := openSQLiteDB(t, nexusPath)
		var gotCroid string
		if err := ndb.QueryRow(`SELECT croid FROM entity_croids WHERE source = 'member_info' AND entity_id = '140'`).Scan(&gotCroid); err != nil {
			t.Fatalf("query entity_croids: %v", err)
		}
		if gotCroid != memberCroid {
			t.Fatalf("entity_croids member 140 = %q, want %q", gotCroid, memberCroid)
		}
	})

	t.Run("member id without an entity croid is skipped", func(t *testing.T) {
		tmpDir := t.TempDir()

		vulcanusPath := filepath.Join(tmpDir, "vulcanus.duckdb")
		fulgoraPath := filepath.Join(tmpDir, "fulgora.db")
		nexusPath := filepath.Join(tmpDir, "nexus.db")

		vulcanusDB := openDuckDB(t, vulcanusPath)
		_, err := vulcanusDB.Exec(`
			CREATE TABLE nauvis (record JSON, croid TEXT, doi TEXT);
			CREATE TABLE member_work_matches (nauvis_item_doi TEXT, member_id TEXT, member_name TEXT);
			INSERT INTO nauvis (croid, doi, record) VALUES ('nauvis1croidxxxxxxxxxxxxxxxxxxxxxx', '10.1/test', '{}');
			INSERT INTO member_work_matches (nauvis_item_doi, member_id, member_name) VALUES ('10.1/test', '999999', 'Unknown');
		`)
		if err != nil {
			t.Fatalf("create tables: %v", err)
		}

		// Fulgora has the member_info dataset but no entity for member 999999.
		fulgoraDB := openSQLiteDB(t, fulgoraPath)
		_, err = fulgoraDB.Exec(`
			CREATE TABLE entities (
				source TEXT NOT NULL,
				entity_id TEXT NOT NULL,
				croid TEXT NOT NULL,
				created_at TEXT NOT NULL,
				PRIMARY KEY (source, entity_id)
			);
			INSERT INTO entities (source, entity_id, croid, created_at) VALUES ('member_info', '140', 'fulgora_membe_croidxxxxxxxxxxxxxxx', '2024-01-01T00:00:00Z');
		`)
		if err != nil {
			t.Fatalf("insert fulgora: %v", err)
		}

		nexusStore := openNexusStore(t, nexusPath)

		ctx := context.Background()
		_ = vulcanusDB.Close()
		if err := fetcher.Run(ctx, vulcanusPath, fulgoraPath, nexusStore, nil); err != nil {
			t.Fatalf("fetcher.Run: %v", err)
		}

		all, err := nexusStore.ListAll(ctx)
		if err != nil {
			t.Fatalf("ListAll: %v", err)
		}
		if len(all) != 0 {
			t.Fatalf("expected 0 relationships, got %d", len(all))
		}
	})
}
