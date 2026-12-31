// Package store maintains gleba's SQLite registry: one row per statistic
// run, with the fingerprint of the vulcanus database it was computed from,
// and the latest computed value of every statistic.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver (pure Go).

	"github.com/nexus/gleba/internal/vulcanus"
)

// Store is gleba's SQLite registry.
type Store struct {
	db *sql.DB
}

// Run is one computation of one statistic.
type Run struct {
	ID          int64
	Stat        string
	Fingerprint string
	StartedAt   string
	FinishedAt  sql.NullString
	Rows        int64
}

// Open opens the gleba SQLite registry at path, creating it if needed.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		db.Close()
		return nil, fmt.Errorf("set journal mode: %w", err)
	}
	return &Store{db: db}, nil
}

// Close releases the underlying database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// Ping verifies the registry connection is alive.
func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Migrate creates the registry tables if they do not exist.
func (s *Store) Migrate(ctx context.Context) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS metric_runs (
			id INTEGER PRIMARY KEY,
			stat TEXT NOT NULL,
			fingerprint TEXT NOT NULL,
			started_at TEXT NOT NULL,
			finished_at TEXT,
			rows INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS citations (
			doi TEXT PRIMARY KEY,
			croid TEXT NOT NULL DEFAULT '',
			cited_by INTEGER NOT NULL,
			run INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS source_volume (
			source TEXT PRIMARY KEY,
			records INTEGER NOT NULL,
			run INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS retractions (
			papers INTEGER NOT NULL,
			notices INTEGER NOT NULL,
			run INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ror_matches (
			kind TEXT PRIMARY KEY,
			matches INTEGER NOT NULL,
			items INTEGER NOT NULL,
			avg_confidence REAL NOT NULL,
			run INTEGER NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if err := s.migrateCitations(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS citations_croid ON citations(croid)`)
	return err
}

// migrateCitations adds the croid column to a citations table created before
// CROID-keyed lookups existed.
func (s *Store) migrateCitations(ctx context.Context) error {
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('citations') WHERE name = 'croid'`,
	).Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `ALTER TABLE citations ADD COLUMN croid TEXT NOT NULL DEFAULT ''`)
	return err
}

// BeginRun records the start of a statistic computation and returns its run
// id. The fingerprint is the description of the vulcanus database the run
// will be computed from.
func (s *Store) BeginRun(ctx context.Context, stat, fingerprint string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO metric_runs (stat, fingerprint, started_at) VALUES (?, ?, ?)`,
		stat, fingerprint, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishRun marks a run complete with the number of statistic rows it wrote.
func (s *Store) FinishRun(ctx context.Context, runID, rows int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE metric_runs SET finished_at = ?, rows = ? WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339), rows, runID,
	)
	return err
}

// LatestRun returns the most recent run of a statistic, or sql.ErrNoRows if
// the statistic has never been computed.
func (s *Store) LatestRun(ctx context.Context, stat string) (Run, error) {
	var r Run
	err := s.db.QueryRowContext(ctx,
		`SELECT id, stat, fingerprint, started_at, finished_at, rows
		 FROM metric_runs WHERE stat = ?
		 ORDER BY id DESC LIMIT 1`,
		stat,
	).Scan(&r.ID, &r.Stat, &r.Fingerprint, &r.StartedAt, &r.FinishedAt, &r.Rows)
	return r, err
}

// Stale reports whether a statistic is stale: never computed, or last
// computed from a different fingerprint than the one given.
func (s *Store) Stale(ctx context.Context, stat, fingerprint string) (bool, error) {
	r, err := s.LatestRun(ctx, stat)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return r.Fingerprint != fingerprint, nil
}

// ReplaceCitations replaces the citations table with the given values, in one
// transaction, so re-running a statistic never accumulates stale rows.
func (s *Store) ReplaceCitations(ctx context.Context, runID int64, cs []vulcanus.Citation) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM citations`); err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO citations (doi, croid, cited_by, run) VALUES (?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, c := range cs {
			if _, err := stmt.Exec(c.Doi, c.Croid, c.CitedBy, runID); err != nil {
				return err
			}
		}
		return nil
	})
}

// CitationInfo is the stored citation statistic for one item.
type CitationInfo struct {
	Doi     string
	CitedBy int64
}

// CitationsByCroid returns the citation statistic recorded for the item with
// the given CROID, or sql.ErrNoRows if unknown.
func (s *Store) CitationsByCroid(ctx context.Context, croid string) (CitationInfo, error) {
	var info CitationInfo
	err := s.db.QueryRowContext(ctx,
		`SELECT doi, cited_by FROM citations WHERE croid = ?`, croid,
	).Scan(&info.Doi, &info.CitedBy)
	return info, err
}

// ReplaceSourceVolume replaces the source_volume table with the given values.
func (s *Store) ReplaceSourceVolume(ctx context.Context, runID int64, vs []vulcanus.SourceVolume) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM source_volume`); err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO source_volume (source, records, run) VALUES (?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, v := range vs {
			if _, err := stmt.Exec(v.Source, v.Records, runID); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReplaceRetractions replaces the retractions table with the given values.
func (s *Store) ReplaceRetractions(ctx context.Context, runID int64, rs vulcanus.RetractionStats) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM retractions`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO retractions (papers, notices, run) VALUES (?, ?, ?)`,
			rs.Papers, rs.Notices, runID)
		return err
	})
}

// ReplaceRORMatches replaces the ror_matches table with the given values.
func (s *Store) ReplaceRORMatches(ctx context.Context, runID int64, ms []vulcanus.RORMatchStats) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM ror_matches`); err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO ror_matches (kind, matches, items, avg_confidence, run) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, m := range ms {
			if _, err := stmt.Exec(m.Kind, m.Matches, m.Items, m.AvgConfidence, runID); err != nil {
				return err
			}
		}
		return nil
	})
}

// inTx runs fn in a single transaction, committing when it returns nil.
func (s *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
