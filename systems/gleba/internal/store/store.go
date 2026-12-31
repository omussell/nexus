// Package store maintains gleba's SQLite registry: one row per statistic
// run, with the fingerprint of the vulcanus database it was computed from,
// and the latest computed value of every statistic.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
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
		`CREATE TABLE IF NOT EXISTS members (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			location TEXT NOT NULL DEFAULT '',
			prefixes TEXT NOT NULL DEFAULT '',
			fetched_at TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS participation_types (
			member_id INTEGER NOT NULL,
			period TEXT NOT NULL,
			type TEXT NOT NULL,
			records INTEGER NOT NULL,
			run INTEGER NOT NULL,
			PRIMARY KEY (member_id, period, type)
		)`,
		`CREATE TABLE IF NOT EXISTS participation_years (
			member_id INTEGER NOT NULL,
			year INTEGER NOT NULL,
			records INTEGER NOT NULL,
			run INTEGER NOT NULL,
			PRIMARY KEY (member_id, year)
		)`,
		`CREATE TABLE IF NOT EXISTS participation_coverage (
			member_id INTEGER NOT NULL,
			period TEXT NOT NULL,
			type TEXT NOT NULL,
			element TEXT NOT NULL,
			present INTEGER NOT NULL,
			total INTEGER NOT NULL,
			run INTEGER NOT NULL,
			PRIMARY KEY (member_id, period, type, element)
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

// The participation periods a report scores: every record, records issued in
// the current year or up to two years previously, and everything older.
const (
	PeriodAll      = "all"
	PeriodCurrent  = "current"
	PeriodBackfile = "backfile"
)

// PeriodOf returns the participation period a record issued in year falls
// in: current when the year is the current year or up to two years
// previously, backfile otherwise. A record with no issued year (year 0)
// counts as backfile.
func PeriodOf(year, currentYear int) string {
	if year >= currentYear-2 {
		return PeriodCurrent
	}
	return PeriodBackfile
}

// ReplaceMembers replaces the members roster with the given members, in one
// transaction: the roster is a full snapshot of the vulcanus member_info
// source, so re-running replaces it instead of accumulating. Members carry
// their id, primary name, location, and comma-separated DOI prefixes.
func (s *Store) ReplaceMembers(ctx context.Context, members []vulcanus.Member) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM members`); err != nil {
			return err
		}
		stmt, err := tx.Prepare(`INSERT INTO members (id, name, location, prefixes, fetched_at) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		fetchedAt := time.Now().UTC().Format(time.RFC3339)
		for _, m := range members {
			if _, err := stmt.Exec(m.ID, m.Name, m.Location, m.Prefixes, fetchedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReplaceParticipation aggregates the participation records per member —
// record counts per period and work type, issued years, and the presence of
// each of the 11 key metadata elements per period and work type — and
// replaces the participation tables with the result, in one transaction.
// currentYear decides which issued years count as current.
func (s *Store) ReplaceParticipation(ctx context.Context, runID int64, recs []vulcanus.ParticipationRecord, currentYear int) error {
	type covCell struct {
		present [vulcanus.NumCoverageElements]int64
		total   int64
	}
	types := map[int64]map[string]map[string]int64{} // member → period → type → records
	years := map[int64]map[int]int64{}               // member → year → records
	cov := map[int64]map[string]map[string]covCell{} // member → period → type → element scores

	for _, r := range recs {
		periods := []string{PeriodAll, PeriodOf(r.Year, currentYear)}
		for _, period := range periods {
			tm, ok := types[r.Member]
			if !ok {
				tm = map[string]map[string]int64{}
				types[r.Member] = tm
			}
			tp, ok := tm[period]
			if !ok {
				tp = map[string]int64{}
				tm[period] = tp
			}
			tp[r.Type]++

			cm, ok := cov[r.Member]
			if !ok {
				cm = map[string]map[string]covCell{}
				cov[r.Member] = cm
			}
			ct, ok := cm[period]
			if !ok {
				ct = map[string]covCell{}
				cm[period] = ct
			}
			cell := ct[r.Type]
			cell.total++
			for i, present := range r.Coverage {
				if present {
					cell.present[i]++
				}
			}
			ct[r.Type] = cell
		}
		if r.Year > 0 {
			ym, ok := years[r.Member]
			if !ok {
				ym = map[int]int64{}
				years[r.Member] = ym
			}
			ym[r.Year]++
		}
	}

	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{"participation_types", "participation_years", "participation_coverage"} {
			if _, err := tx.Exec(`DELETE FROM ` + table); err != nil {
				return err
			}
		}

		typeStmt, err := tx.Prepare(`INSERT INTO participation_types (member_id, period, type, records, run) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer typeStmt.Close()
		yearStmt, err := tx.Prepare(`INSERT INTO participation_years (member_id, year, records, run) VALUES (?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer yearStmt.Close()
		covStmt, err := tx.Prepare(`INSERT INTO participation_coverage (member_id, period, type, element, present, total, run) VALUES (?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer covStmt.Close()

		var members []int64
		for m := range types {
			members = append(members, m)
		}
		sort.Slice(members, func(i, j int) bool { return members[i] < members[j] })
		for _, m := range members {
			var periods []string
			for p := range types[m] {
				periods = append(periods, p)
			}
			sort.Strings(periods)
			for _, period := range periods {
				var ts []string
				for t := range types[m][period] {
					ts = append(ts, t)
				}
				sort.Strings(ts)
				for _, t := range ts {
					if _, err := typeStmt.Exec(m, period, t, types[m][period][t], runID); err != nil {
						return err
					}
				}
			}
			if cm, ok := cov[m]; ok {
				for _, period := range periods {
					ct, ok := cm[period]
					if !ok {
						continue
					}
					var ts []string
					for t := range ct {
						ts = append(ts, t)
					}
					sort.Strings(ts)
					for _, t := range ts {
						cell := ct[t]
						for i, element := range vulcanus.CoverageElements {
							if _, err := covStmt.Exec(m, period, t, element, cell.present[i], cell.total, runID); err != nil {
								return err
							}
						}
					}
				}
			}
			if ym, ok := years[m]; ok {
				var ys []int
				for y := range ym {
					ys = append(ys, y)
				}
				sort.Ints(ys)
				for _, y := range ys {
					if _, err := yearStmt.Exec(m, y, ym[y], runID); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

// MemberHit is one member matching a participation search.
type MemberHit struct {
	ID      int64
	Name    string
	Records int64
}

// SearchMembers returns the members matching q, most records first: q
// matches a member id exactly, or a member name or DOI prefix
// case-insensitively. LIKE wildcards in q match literally. An empty q
// returns the members with the most records. limit caps the number of hits.
func (s *Store) SearchMembers(ctx context.Context, q string, limit int) ([]MemberHit, error) {
	query := `
		SELECT pt.member_id, COALESCE(m.name, ''), SUM(pt.records)
		FROM participation_types pt
		LEFT JOIN members m ON m.id = pt.member_id
		WHERE pt.period = 'all'`
	var args []any
	if q != "" {
		query += ` AND (CAST(pt.member_id AS TEXT) = ? OR m.name LIKE ? ESCAPE '\' OR m.prefixes LIKE ? ESCAPE '\')`
		like := "%" + escapeLike(q) + "%"
		args = append(args, q, like, like)
	}
	query += ` GROUP BY pt.member_id, m.name ORDER BY SUM(pt.records) DESC, pt.member_id LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MemberHit
	for rows.Next() {
		var h MemberHit
		if err := rows.Scan(&h.ID, &h.Name, &h.Records); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// escapeLike escapes the characters that are special to a SQL LIKE pattern
// so that a search term matches literally. The backslash is escaped first
// because it is the escape character itself.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// TypeCount is the record count of one work type in one period.
type TypeCount struct {
	Type    string
	Records int64
}

// YearCount is the record count of one issued year.
type YearCount struct {
	Year    int
	Records int64
}

// CoverageScore is the score of one key metadata element: how many records
// of the selection carry it, over how many in total.
type CoverageScore struct {
	Element string
	Present int64
	Total   int64
}

// MemberReport is the participation report of one member: identity, record
// counts per period, work types per period, issued years, and coverage per
// period and work type.
type MemberReport struct {
	ID       int64
	Name     string
	Location string
	Prefixes []string
	Counts   map[string]int64       // period → records
	Types    map[string][]TypeCount // period → types
	Years    []YearCount
	Coverage map[string]map[string][]CoverageScore // period → type → elements
}

// MemberReport returns the participation report stored for member id, or
// sql.ErrNoRows when the member has no participation data.
func (s *Store) MemberReport(ctx context.Context, id int64) (MemberReport, error) {
	rep := MemberReport{
		ID:       id,
		Counts:   map[string]int64{},
		Types:    map[string][]TypeCount{},
		Coverage: map[string]map[string][]CoverageScore{},
	}

	var name, location, prefixes string
	err := s.db.QueryRowContext(ctx,
		`SELECT name, location, prefixes FROM members WHERE id = ?`, id,
	).Scan(&name, &location, &prefixes)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return rep, err
	}
	rep.Name = name
	rep.Location = location
	if prefixes != "" {
		rep.Prefixes = strings.Split(prefixes, ",")
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT period, type, records FROM participation_types WHERE member_id = ? ORDER BY period, type`, id,
	)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var period, typ string
		var records int64
		if err := rows.Scan(&period, &typ, &records); err != nil {
			rows.Close()
			return rep, err
		}
		rep.Types[period] = append(rep.Types[period], TypeCount{Type: typ, Records: records})
		rep.Counts[period] += records
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}
	if len(rep.Types) == 0 {
		return rep, sql.ErrNoRows
	}

	yearRows, err := s.db.QueryContext(ctx,
		`SELECT year, records FROM participation_years WHERE member_id = ? ORDER BY year`, id,
	)
	if err != nil {
		return rep, err
	}
	for yearRows.Next() {
		var yc YearCount
		if err := yearRows.Scan(&yc.Year, &yc.Records); err != nil {
			yearRows.Close()
			return rep, err
		}
		rep.Years = append(rep.Years, yc)
	}
	yearRows.Close()
	if err := yearRows.Err(); err != nil {
		return rep, err
	}

	covRows, err := s.db.QueryContext(ctx,
		`SELECT period, type, element, present, total FROM participation_coverage
		 WHERE member_id = ? ORDER BY period, type, element`, id,
	)
	if err != nil {
		return rep, err
	}
	for covRows.Next() {
		var period, typ, element string
		var present, total int64
		if err := covRows.Scan(&period, &typ, &element, &present, &total); err != nil {
			covRows.Close()
			return rep, err
		}
		byType, ok := rep.Coverage[period]
		if !ok {
			byType = map[string][]CoverageScore{}
			rep.Coverage[period] = byType
		}
		byType[typ] = append(byType[typ], CoverageScore{Element: element, Present: present, Total: total})
	}
	covRows.Close()
	if err := covRows.Err(); err != nil {
		return rep, err
	}
	return rep, nil
}
