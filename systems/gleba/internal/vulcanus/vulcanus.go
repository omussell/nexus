// Package vulcanus reads the DuckDB database the vulcanus system writes,
// exposing the record counts and derived tables gleba turns into statistics.
// The database is opened read-only: gleba never writes to it.
package vulcanus

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/duckdb/duckdb-go/v2"
)

// Store reads the vulcanus DuckDB database.
type Store struct {
	db *sql.DB
}

// Open opens the vulcanus DuckDB database at path read-only and returns a Store.
func Open(path string) (*Store, error) {
	conn, err := duckdb.NewConnector(path+"?access_mode=read_only", nil)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", path, err)
	}
	return &Store{db: sql.OpenDB(conn)}, nil
}

// Close releases the underlying database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// Citation is one nauvis record's citation count, as reported by Crossref's
// is-referenced-by-count field, with the CROID identifying the record.
type Citation struct {
	Doi     string
	Croid   string
	CitedBy int64
}

// Citations returns the citation count of every nauvis record: how many
// citation edges vulcanus's citation matching recorded against it. The
// second result is false when the citation_matches table has not been built,
// in which case the statistics are empty.
func (s *Store) Citations(ctx context.Context) ([]Citation, bool, error) {
	var tables int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM duckdb_tables() WHERE schema_name = 'main' AND table_name = 'citation_matches'`,
	).Scan(&tables); err != nil {
		return nil, false, fmt.Errorf("check citation_matches: %w", err)
	}
	if tables == 0 {
		return nil, false, nil
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT n.doi, COALESCE(n.croid, ''), COALESCE(m.cited_by, 0)
		FROM nauvis n
		LEFT JOIN (
			SELECT cited_doi, COUNT(*) AS cited_by
			FROM citation_matches
			GROUP BY cited_doi
		) m ON n.doi = m.cited_doi
		WHERE n.doi IS NOT NULL AND n.doi != ''
		ORDER BY n.doi
	`)
	if err != nil {
		return nil, false, fmt.Errorf("query citations: %w", err)
	}
	defer rows.Close()

	var out []Citation
	for rows.Next() {
		var c Citation
		if err := rows.Scan(&c.Doi, &c.Croid, &c.CitedBy); err != nil {
			return nil, false, err
		}
		out = append(out, c)
	}
	return out, true, rows.Err()
}

// SourceVolume is one vulcanus source table's record count.
type SourceVolume struct {
	Source  string
	Records int64
}

// Volume returns the record count of every table in the main schema that
// holds source records (a `record` column), sorted by table name.
func (s *Store) Volume(ctx context.Context) ([]SourceVolume, error) {
	counts, err := s.sourceCounts(ctx)
	if err != nil {
		return nil, err
	}
	return counts, nil
}

// Fingerprint describes the current row counts of the source tables as a
// deterministic string, so a later run can tell whether the database changed.
func (s *Store) Fingerprint(ctx context.Context) (string, error) {
	counts, err := s.sourceCounts(ctx)
	if err != nil {
		return "", err
	}
	parts := make([]string, 0, len(counts))
	for _, c := range counts {
		parts = append(parts, fmt.Sprintf("%s=%d", c.Source, c.Records))
	}
	return strings.Join(parts, ";"), nil
}

// sourceCounts returns the record count of every main-schema table with a
// `record` column, sorted by table name.
func (s *Store) sourceCounts(ctx context.Context) ([]SourceVolume, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.table_name
		FROM duckdb_tables() t
		JOIN duckdb_columns() c USING (table_name)
		WHERE t.schema_name = 'main' AND c.column_name = 'record'
		ORDER BY t.table_name
	`)
	if err != nil {
		return nil, fmt.Errorf("list source tables: %w", err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]SourceVolume, 0, len(names))
	for _, name := range names {
		var n int64
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM `+quoted(name)).Scan(&n); err != nil {
			return nil, fmt.Errorf("count %s: %w", name, err)
		}
		out = append(out, SourceVolume{Source: name, Records: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Source < out[j].Source })
	return out, nil
}

// RetractionStats counts retraction notices and the distinct papers they
// retract, from the retractions view vulcanus builds with -match-retractions.
type RetractionStats struct {
	Papers  int64
	Notices int64
}

// RetractionStats returns the retraction statistics. The second result is
// false when the retractions view has not been built, in which case the
// statistics are zero.
func (s *Store) RetractionStats(ctx context.Context) (RetractionStats, bool, error) {
	var views int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM duckdb_views() WHERE schema_name = 'main' AND view_name = 'retractions'`,
	).Scan(&views); err != nil {
		return RetractionStats{}, false, fmt.Errorf("check retractions view: %w", err)
	}
	if views == 0 {
		return RetractionStats{}, false, nil
	}

	var stats RetractionStats
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*), COUNT(DISTINCT retraction_notice_doi) FROM retractions`,
	).Scan(&stats.Notices, &stats.Papers)
	if err != nil {
		return RetractionStats{}, false, fmt.Errorf("query retractions: %w", err)
	}
	return stats, true, nil
}

// RORMatchStats summarises one of vulcanus's ROR match tables: how many
// matches it holds, over how many distinct nauvis items, at what average
// confidence.
type RORMatchStats struct {
	Kind          string
	Matches       int64
	Items         int64
	AvgConfidence float64
}

// RORMatchStats returns a summary for each ROR match table that exists,
// kinds "funder" and "affiliation".
func (s *Store) RORMatchStats(ctx context.Context) ([]RORMatchStats, error) {
	type target struct {
		kind  string
		table string
	}
	targets := []target{
		{"funder", "ror_funder_matches"},
		{"affiliation", "ror_affiliation_matches"},
	}

	var out []RORMatchStats
	for _, t := range targets {
		var tables int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM duckdb_tables() WHERE schema_name = 'main' AND table_name = ?`,
			t.table,
		).Scan(&tables); err != nil {
			return nil, fmt.Errorf("check table %s: %w", t.table, err)
		}
		if tables == 0 {
			continue
		}

		var ms RORMatchStats
		err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*), COUNT(DISTINCT nauvis_item_doi), COALESCE(AVG(confidence), 0) FROM `+quoted(t.table),
		).Scan(&ms.Matches, &ms.Items, &ms.AvgConfidence)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", t.table, err)
		}
		ms.Kind = t.kind
		out = append(out, ms)
	}
	return out, nil
}

// quoted wraps name in double quotes, escaping any embedded double quotes, so
// the result is safe to use as a DuckDB table identifier.
func quoted(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
