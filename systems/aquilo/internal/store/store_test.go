package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/duckdb/duckdb-go/v2"
	_ "modernc.org/sqlite"
)

// setupStore builds a Store over a vulcanus DuckDB holding one ror and one
// member_info row, a fulgora registry holding the matching entity rows, and
// an empty nexus database.
func setupStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()

	// Open is read-only, so seed the DuckDB through a read-write connection.
	duckdbPath := filepath.Join(dir, "vulcanus.duckdb")
	conn, err := duckdb.NewConnector(duckdbPath, nil)
	if err != nil {
		t.Fatalf("create vulcanus db: %v", err)
	}
	wdb := sql.OpenDB(conn)
	if _, err := wdb.Exec(`
		CREATE TABLE ror (record JSON, ror_id TEXT, country TEXT, status TEXT, names JSON);
		CREATE TABLE member_info (record JSON, member_id TEXT, primary_name TEXT, names JSON);
		INSERT INTO ror VALUES ('{"id":"01abc","name":"NSF"}', '01abc', 'US', 'active', '["NSF"]');
		INSERT INTO member_info VALUES ('{"id":140,"primary-name":"Emerald"}', '140', 'Emerald', '["Emerald"]');
	`); err != nil {
		t.Fatalf("seed vulcanus: %v", err)
	}
	wdb.Close()

	fulgoraPath := filepath.Join(dir, "fulgora.db")
	fconn, err := sql.Open("sqlite", fulgoraPath)
	if err != nil {
		t.Fatalf("open fulgora: %v", err)
	}
	defer fconn.Close()
	if _, err := fconn.Exec(`
		CREATE TABLE entities (
			source     TEXT NOT NULL,
			entity_id  TEXT NOT NULL,
			croid      TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (source, entity_id)
		);
		INSERT INTO entities VALUES ('ror', '01abc', 'rorcroid', '2026-12-31T00:00:00Z'), ('member_info', '140', 'membercroid', '2026-12-31T00:00:00Z');
	`); err != nil {
		t.Fatalf("seed fulgora: %v", err)
	}

	st, err := NewStore(duckdbPath, filepath.Join(dir, "nexus.db"), fulgoraPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestEntityByCroidEnrichesNames(t *testing.T) {
	st := setupStore(t)
	ctx := context.Background()

	e, err := st.EntityByCroid(ctx, "rorcroid")
	if err != nil {
		t.Fatalf("EntityByCroid ror: %v", err)
	}
	if e.Name != "NSF" || e.Country != "US" || e.Status != "active" {
		t.Errorf("ror entity = %+v, want name NSF, country US, status active", e)
	}

	e, err = st.EntityByCroid(ctx, "membercroid")
	if err != nil {
		t.Fatalf("EntityByCroid member: %v", err)
	}
	if e.Name != "Emerald" {
		t.Errorf("member entity name = %q, want Emerald", e.Name)
	}
	if e.EntityID != "140" {
		t.Errorf("member entity id = %q, want 140", e.EntityID)
	}
}