// Package store provides the persistence layer for the Fulgora dataset
// registry on top of the sqlc-generated DB queries.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nexus/fulgora/internal/db"
)

// Dataset is a single version of a source's data, with its file locations.
type Dataset struct {
	ID           int64
	Source       string
	Version      string
	CollectedAt  time.Time // actual collection time (UTC)
	InitialInput string
	Output       string
	Croid        string
}

// LatestInfo mirrors the joined latest+datasets row returned by the sqlc query.
type LatestInfo struct {
	Source       string
	Version      string
	CollectedAt  string
	InitialInput string
	Output       string
}

// Store is the persistence backend for dataset metadata. Safe for concurrent
// use: the underlying *sql.DB is serialized by SQLite (WAL + single-writer).
type Store struct {
	db *sql.DB
	q  *db.Queries
}

// New builds a Store over the given sqlc Queries handle and the underlying DB.
func New(d *sql.DB, q *db.Queries) *Store {
	return &Store{db: d, q: q}
}

// Record inserts a new dataset row and upserts the latest pointer for its
// source, returning the full record.
//
// If the (source, version) pair already exists in datasets, this returns an
// error so callers can detect a duplicate.
func (s *Store) Record(ctx context.Context, d Dataset) (Dataset, error) {
	if strings.TrimSpace(d.Source) == "" {
		return Dataset{}, errors.New("store: source is required")
	}
	if strings.TrimSpace(d.Version) == "" {
		return Dataset{}, errors.New("store: version is required")
	}

	// Guard against duplicate (source, version).
	_, err := s.q.GetDataset(ctx, db.GetDatasetParams{
		Source:  d.Source,
		Version: d.Version,
	})
	if err == nil {
		return Dataset{}, fmt.Errorf("store: (%s, %s) already recorded", d.Source, d.Version)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return Dataset{}, err
	}

	collectedAt := d.CollectedAt.UTC().Format(time.RFC3339)

	res, err := s.q.InsertDataset(ctx, db.InsertDatasetParams{
		Source:       d.Source,
		Version:      d.Version,
		CollectedAt:  collectedAt,
		InitialInput: d.InitialInput,
		Output:       d.Output,
	})
	if err != nil {
		return Dataset{}, err
	}

	datasetID, err := res.LastInsertId()
	if err != nil {
		return Dataset{}, err
	}

	if err := s.q.UpsertLatest(ctx, db.UpsertLatestParams{
		Source:    d.Source,
		Version:   d.Version,
		DatasetID: datasetID,
	}); err != nil {
		return Dataset{}, fmt.Errorf("store: upsert latest: %w", err)
	}

	return Dataset{
		ID:         datasetID,
		Source:     d.Source,
		Version:    d.Version,
		CollectedAt: d.CollectedAt,
		InitialInput: d.InitialInput,
		Output:     d.Output,
	}, nil
}

// Get returns the dataset for (source, version), or sql.ErrNoRows if not found.
func (s *Store) Get(ctx context.Context, source, version string) (Dataset, error) {
	row, err := s.q.GetDataset(ctx, db.GetDatasetParams{Source: source, Version: version})
	if err != nil {
		return Dataset{}, err
	}
	return rowToDataset(row), nil
}

// Latest returns the latest-info row for source, or sql.ErrNoRows if the
// source has never been recorded.
func (s *Store) Latest(ctx context.Context, source string) (LatestInfo, error) {
	row, err := s.q.GetLatest(ctx, source)
	if err != nil {
		return LatestInfo{}, err
	}
	return rowToLatestInfo(row), nil
}

// ListLatest returns all current latest pointers, ordered by source name.
func (s *Store) ListLatest(ctx context.Context) ([]LatestInfo, error) {
	rows, err := s.q.ListLatest(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]LatestInfo, len(rows))
	for i, r := range rows {
		out[i] = latestInfoFrom(r.Source, r.Version, r.CollectedAt, r.InitialInput, r.Output)
	}
	return out, nil
}

// ListBySource returns all dataset versions for source, newest first.
func (s *Store) ListBySource(ctx context.Context, source string) ([]Dataset, error) {
	rows, err := s.q.ListDatasetsBySource(ctx, source)
	if err != nil {
		return nil, err
	}
	out := make([]Dataset, len(rows))
	for i, r := range rows {
		out[i] = rowToDataset(r)
	}
	return out, nil
}

// UpdateCroid stores the CROID for a dataset by its ID.
func (s *Store) UpdateCroid(ctx context.Context, datasetID int64, croid string) error {
	return s.q.UpdateCroid(ctx, db.UpdateCroidParams{
		Croid: sql.NullString{String: croid, Valid: true},
		ID:    datasetID,
	})
}

// EntityCroids returns the entity identifier → CROID mapping recorded for a
// source.
func (s *Store) EntityCroids(ctx context.Context, source string) (map[string]string, error) {
	rows, err := s.q.ListEntities(ctx, source)
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(rows))
	for _, r := range rows {
		m[r.EntityID] = r.Croid
	}
	return m, nil
}

// UpsertEntities inserts or updates the entity identifier → CROID rows for a
// source in a single transaction.
func (s *Store) UpsertEntities(ctx context.Context, source string, entities map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	q := s.q.WithTx(tx)
	now := time.Now().UTC().Format(time.RFC3339)
	for id, croid := range entities {
		if err := q.UpsertEntity(ctx, db.UpsertEntityParams{
			Source:    source,
			EntityID:  id,
			Croid:     croid,
			CreatedAt: now,
		}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func rowToDataset(row db.Dataset) Dataset {
	t, _ := time.Parse(time.RFC3339, row.CollectedAt)
	d := Dataset{
		Source:       row.Source,
		Version:      row.Version,
		CollectedAt:  t,
		InitialInput: row.InitialInput,
		Output:       row.Output,
	}
	if row.Croid.Valid {
		d.Croid = row.Croid.String
	}
	return d
}

func rowToLatestInfo(row db.GetLatestRow) LatestInfo {
	return latestInfoFrom(row.Source, row.Version, row.CollectedAt, row.InitialInput, row.Output)
}

func latestInfoFrom(source, version, collectedAt, initialInput, output string) LatestInfo {
	return LatestInfo{
		Source:       source,
		Version:      version,
		CollectedAt:  collectedAt,
		InitialInput: initialInput,
		Output:       output,
	}
}

// OutputPath returns the recorded output path for the given source and version,
// or sql.ErrNoRows if not found.
func (s *Store) OutputPath(ctx context.Context, source, version string) (string, error) {
	var output string
	err := s.db.QueryRowContext(ctx,
		"SELECT output FROM datasets WHERE source = ? AND version = ?", source, version,
	).Scan(&output)
	if err != nil {
		return "", err
	}
	return output, nil
}
