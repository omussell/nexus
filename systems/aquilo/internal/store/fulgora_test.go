package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestFulgoraByCroid(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "fulgora.db")

	conn, err := sql.Open("sqlite", "file:"+dbPath+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open seed db: %v", err)
	}
	if _, err := conn.Exec(`CREATE TABLE datasets (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		source       TEXT    NOT NULL,
		version      TEXT    NOT NULL,
		collected_at TEXT    NOT NULL,
		initial_input TEXT   NOT NULL,
		output       TEXT    NOT NULL,
		croid        TEXT,
		UNIQUE (source, version)
	)`); err != nil {
		t.Fatalf("create datasets: %v", err)
	}
	if _, err := conn.Exec(`INSERT INTO datasets
		(source, version, collected_at, initial_input, output, croid)
		VALUES ('ror', '2.17', '2026-12-29T16:00:49Z',
		        'ror/initial_input/in.zip', 'ror/output/ror-2.17.json', 'abc123')`); err != nil {
		t.Fatalf("insert dataset: %v", err)
	}
	conn.Close()

	fq, err := NewFulgoraQuery(dbPath)
	if err != nil {
		t.Fatalf("NewFulgoraQuery: %v", err)
	}
	defer fq.Close()

	d, err := fq.ByCroid(context.Background(), "abc123")
	if err != nil {
		t.Fatalf("ByCroid: %v", err)
	}
	if d.Source != "ror" || d.Version != "2.17" ||
		d.CollectedAt != "2026-12-29T16:00:49Z" ||
		d.InitialInput != "ror/initial_input/in.zip" ||
		d.Output != "ror/output/ror-2.17.json" {
		t.Errorf("dataset = %+v", d)
	}

	if _, err := fq.ByCroid(context.Background(), "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("missing croid: err = %v, want sql.ErrNoRows", err)
	}
}

func TestFulgoraMissingFile(t *testing.T) {
	if _, err := NewFulgoraQuery(filepath.Join(t.TempDir(), "nope.db")); err == nil {
		t.Error("expected error for missing database file")
	}
}

func TestFulgoraEntityByCroid(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "fulgora.db")

	conn, err := sql.Open("sqlite", "file:"+dbPath+"?_busy_timeout=5000")
	if err != nil {
		t.Fatalf("open seed db: %v", err)
	}
	if _, err := conn.Exec(`CREATE TABLE entities (
		source     TEXT NOT NULL,
		entity_id  TEXT NOT NULL,
		croid      TEXT NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY (source, entity_id)
	)`); err != nil {
		t.Fatalf("create entities: %v", err)
	}
	if _, err := conn.Exec(`INSERT INTO entities (source, entity_id, croid, created_at)
		VALUES ('ror', 'https://ror.org/01gb56c55', 'entcroid123', '2026-12-31T00:00:00Z')`); err != nil {
		t.Fatalf("insert entity: %v", err)
	}
	conn.Close()

	fq, err := NewFulgoraQuery(dbPath)
	if err != nil {
		t.Fatalf("NewFulgoraQuery: %v", err)
	}
	defer fq.Close()

	e, err := fq.EntityByCroid(context.Background(), "entcroid123")
	if err != nil {
		t.Fatalf("EntityByCroid: %v", err)
	}
	if e.Source != "ror" || e.EntityID != "https://ror.org/01gb56c55" {
		t.Errorf("entity = %+v", e)
	}

	if _, err := fq.EntityByCroid(context.Background(), "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("missing croid: err = %v, want sql.ErrNoRows", err)
	}
}
