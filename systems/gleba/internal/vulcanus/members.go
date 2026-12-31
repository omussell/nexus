package vulcanus

import (
	"context"
	"database/sql"
	"fmt"
)

// Member is one Crossref member of the roster vulcanus ingested from the
// member_info source: the member's identity, no statistics. Prefixes are
// comma-separated DOI prefixes, the form the gleba registry stores them in.
type Member struct {
	ID       int64
	Name     string
	Location string
	Prefixes string
}

// Members returns the member roster vulcanus ingested from the member_info
// source, ordered by member id. The second result is false when the
// member_info table does not exist, in which case the roster is empty:
// participation reports keep whatever names the gleba registry cached from
// an earlier run.
func (s *Store) Members(ctx context.Context) ([]Member, bool, error) {
	var tables int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM duckdb_tables() WHERE schema_name = 'main' AND table_name = 'member_info'`,
	).Scan(&tables); err != nil {
		return nil, false, fmt.Errorf("check member_info: %w", err)
	}
	if tables == 0 {
		return nil, false, nil
	}

	// The roster's denormalized columns carry the member id and primary name;
	// location and prefixes live in the record JSON. The id is stored as text
	// (nauvis records carry their member as a string); TRY_CAST keeps a
	// malformed id from failing the whole roster. Prefixes are joined into a
	// comma-separated string so they scan as a plain string.
	rows, err := s.db.QueryContext(ctx, `
		SELECT TRY_CAST(member_id AS BIGINT),
		       COALESCE(primary_name, ''),
		       COALESCE(json_extract_string(record, '$.location'), ''),
		       COALESCE(array_to_string(CAST(json_extract(record, '$.prefixes') AS VARCHAR[]), ','), '')
		FROM member_info
		ORDER BY 1
	`)
	if err != nil {
		return nil, false, fmt.Errorf("query member_info: %w", err)
	}
	defer rows.Close()

	var out []Member
	for rows.Next() {
		var id sql.NullInt64
		var m Member
		if err := rows.Scan(&id, &m.Name, &m.Location, &m.Prefixes); err != nil {
			return nil, false, err
		}
		if !id.Valid {
			continue
		}
		m.ID = id.Int64
		out = append(out, m)
	}
	return out, true, rows.Err()
}
