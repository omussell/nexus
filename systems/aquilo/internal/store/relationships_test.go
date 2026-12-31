package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// seedNexusDB creates a minimal nexus database with the article/org funding
// pair (stored as two directed edges), a one-directional affiliation edge,
// and the work/member deposit pair (two directed edges).
func seedNexusDB(t *testing.T, dbPath string) {
	t.Helper()
	conn, err := sql.Open("sqlite", "file:"+dbPath+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open seed db: %v", err)
	}
	defer conn.Close()

	if _, err := conn.Exec(`
		CREATE TABLE cro_ids (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			croid      TEXT NOT NULL UNIQUE,
			system     TEXT,
			created_at TEXT NOT NULL
		);
		CREATE TABLE relationship_types (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			relationship TEXT NOT NULL UNIQUE,
			created_at   TEXT NOT NULL
		);
		CREATE TABLE relationships (
			id                   INTEGER PRIMARY KEY AUTOINCREMENT,
			source_croid_id      INTEGER NOT NULL REFERENCES cro_ids(id),
			target_croid_id      INTEGER NOT NULL REFERENCES cro_ids(id),
			relationship_type_id INTEGER NOT NULL REFERENCES relationship_types(id),
			created_at           TEXT NOT NULL,
			UNIQUE (source_croid_id, target_croid_id, relationship_type_id)
		);
		INSERT INTO cro_ids (croid, created_at) VALUES ('article', '2026-12-31T00:00:00Z'), ('org', '2026-12-31T00:00:00Z'), ('work', '2026-12-31T00:00:00Z'), ('member', '2026-12-31T00:00:00Z');
		INSERT INTO relationship_types (relationship, created_at) VALUES ('is-funded-by', '2026-12-31T00:00:00Z'), ('funds', '2026-12-31T00:00:00Z'), ('ror_affiliation', '2026-12-31T00:00:00Z'), ('is-deposited-by', '2026-12-31T00:00:00Z'), ('deposits', '2026-12-31T00:00:00Z');
		INSERT INTO relationships (source_croid_id, target_croid_id, relationship_type_id, created_at)
		VALUES
			((SELECT id FROM cro_ids WHERE croid = 'article'), (SELECT id FROM cro_ids WHERE croid = 'org'), (SELECT id FROM relationship_types WHERE relationship = 'is-funded-by'), '2026-12-31T00:00:00Z'),
			((SELECT id FROM cro_ids WHERE croid = 'org'), (SELECT id FROM cro_ids WHERE croid = 'article'), (SELECT id FROM relationship_types WHERE relationship = 'funds'), '2026-12-31T00:00:00Z'),
			((SELECT id FROM cro_ids WHERE croid = 'article'), (SELECT id FROM cro_ids WHERE croid = 'org'), (SELECT id FROM relationship_types WHERE relationship = 'ror_affiliation'), '2026-12-31T00:00:00Z'),
			((SELECT id FROM cro_ids WHERE croid = 'work'), (SELECT id FROM cro_ids WHERE croid = 'member'), (SELECT id FROM relationship_types WHERE relationship = 'is-deposited-by'), '2026-12-31T00:00:00Z'),
			((SELECT id FROM cro_ids WHERE croid = 'member'), (SELECT id FROM cro_ids WHERE croid = 'work'), (SELECT id FROM relationship_types WHERE relationship = 'deposits'), '2026-12-31T00:00:00Z');
	`); err != nil {
		t.Fatalf("seed schema: %v", err)
	}
}

func TestRelationshipsByCroidSuppressesReciprocal(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nexus.db")
	seedNexusDB(t, dbPath)

	rq, err := NewRelationshipQuery(dbPath)
	if err != nil {
		t.Fatalf("NewRelationshipQuery: %v", err)
	}
	defer rq.Close()
	ctx := context.Background()

	byRel := func(entries []Relationship) map[string]string {
		m := make(map[string]string, len(entries))
		for _, e := range entries {
			m[e.Relationship] = e.RelatedCroid
		}
		return m
	}

	// The article's view: is-funded-by + the one-directional affiliation,
	// no funds phrasing.
	entries, err := rq.ByCroid(ctx, "article")
	if err != nil {
		t.Fatalf("ByCroid article: %v", err)
	}
	rels := byRel(entries)
	if rels["is-funded-by"] != "org" {
		t.Errorf("article: is-funded-by = %q, want org", rels["is-funded-by"])
	}
	if _, ok := rels["funds"]; ok {
		t.Error("article: the funds phrasing should be suppressed")
	}
	if rels["ror_affiliation"] != "org" {
		t.Errorf("article: ror_affiliation = %q, want org", rels["ror_affiliation"])
	}

	// The org's view: funds + the affiliation as an incoming edge,
	// no is-funded-by phrasing.
	entries, err = rq.ByCroid(ctx, "org")
	if err != nil {
		t.Fatalf("ByCroid org: %v", err)
	}
	rels = byRel(entries)
	if rels["funds"] != "article" {
		t.Errorf("org: funds = %q, want article", rels["funds"])
	}
	if _, ok := rels["is-funded-by"]; ok {
		t.Error("org: the is-funded-by phrasing should be suppressed")
	}
	if rels["ror_affiliation"] != "article" {
		t.Errorf("org: ror_affiliation = %q, want article (one-directional, kept)", rels["ror_affiliation"])
	}

	// The work's view: is-deposited-by, no deposits phrasing.
	entries, err = rq.ByCroid(ctx, "work")
	if err != nil {
		t.Fatalf("ByCroid work: %v", err)
	}
	rels = byRel(entries)
	if rels["is-deposited-by"] != "member" {
		t.Errorf("work: is-deposited-by = %q, want member", rels["is-deposited-by"])
	}
	if _, ok := rels["deposits"]; ok {
		t.Error("work: the deposits phrasing should be suppressed")
	}

	// The member's view: deposits, no is-deposited-by phrasing.
	entries, err = rq.ByCroid(ctx, "member")
	if err != nil {
		t.Fatalf("ByCroid member: %v", err)
	}
	rels = byRel(entries)
	if rels["deposits"] != "work" {
		t.Errorf("member: deposits = %q, want work", rels["deposits"])
	}
	if _, ok := rels["is-deposited-by"]; ok {
		t.Error("member: the is-deposited-by phrasing should be suppressed")
	}
}
