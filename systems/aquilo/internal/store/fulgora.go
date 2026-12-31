package store

import (
	"context"
	"database/sql"
	"fmt"
)

// Dataset is one fulgora dataset version from the registry.
type Dataset struct {
	Croid        string `json:"croid"`
	Source       string `json:"source"`
	Version      string `json:"version"`
	CollectedAt  string `json:"collected_at"`
	InitialInput string `json:"initial_input"`
	Output       string `json:"output"`
}

// FulgoraQuery provides read access to the fulgora dataset registry from a
// fulgora SQLite database.
type FulgoraQuery struct {
	conn *sql.DB
}

// NewFulgoraQuery opens the fulgora SQLite database read-only.
func NewFulgoraQuery(dbPath string) (*FulgoraQuery, error) {
	dsn := "file:" + dbPath + "?mode=ro&_busy_timeout=5000"
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	conn.SetMaxOpenConns(1)
	if err := conn.PingContext(context.Background()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ping fulgora sqlite: %w", err)
	}
	return &FulgoraQuery{conn: conn}, nil
}

// Close releases the SQLite connection.
func (f *FulgoraQuery) Close() error {
	return f.conn.Close()
}

// ByCroid returns the dataset whose registry row carries the given CROID, or
// sql.ErrNoRows.
func (f *FulgoraQuery) ByCroid(ctx context.Context, croid string) (*Dataset, error) {
	var d Dataset
	d.Croid = croid
	err := f.conn.QueryRowContext(ctx,
		`SELECT source, version, collected_at, initial_input, output
		   FROM datasets WHERE croid = ?`, croid).
		Scan(&d.Source, &d.Version, &d.CollectedAt, &d.InitialInput, &d.Output)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// Entity is one dataset record identifier registered by fulgora with its
// minted CROID (e.g. one ROR organization per ROR ID, one roster member per
// member id). Name, Country and Status are enriched from the vulcanus ror
// table for ROR entities and from the vulcanus member_info table for
// member_info entities.
type Entity struct {
	Croid    string `json:"croid"`
	Source   string `json:"source"`
	EntityID string `json:"entity_id"`
	Name     string `json:"name"`
	Country  string `json:"country"`
	Status   string `json:"status"`
}

// EntityByCroid returns the entity whose registry row carries the given
// CROID, or sql.ErrNoRows.
func (f *FulgoraQuery) EntityByCroid(ctx context.Context, croid string) (*Entity, error) {
	var e Entity
	e.Croid = croid
	err := f.conn.QueryRowContext(ctx,
		`SELECT source, entity_id FROM entities WHERE croid = ?`, croid).
		Scan(&e.Source, &e.EntityID)
	if err != nil {
		return nil, err
	}
	return &e, nil
}
