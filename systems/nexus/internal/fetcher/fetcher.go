// Package fetcher reads matched data from Vulcanus's DuckDB and entity CROIDs
// from Fulgora's SQLite registry, then generates relationship records for
// Nexus: nauvis items linked to the entity CROIDs (ROR organizations for
// funding and affiliations, retraction notices for retractions) they relate
// to.
package fetcher

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/nexus/nexus/internal/store"
	"github.com/nexus/pid/pid"
	_ "modernc.org/sqlite"
)

// NauvisItemMatches tracks which relationship kinds apply to a single nauvis item.
type NauvisItemMatches struct {
	funderCroids     map[string]bool // CROIDs of the ROR organizations funding the item
	affilCroids      map[string]bool // CROIDs of the ROR organizations the item is affiliated with
	retractionCroids map[string]bool // CROIDs of the retraction notices retracting the item
}

// Run reads matching data from the DuckDB at vulcanusDBPath and the Fulgora
// SQLite database at fulgoraDBPath, then stores relationship records in
// nexusStore. Every relationship targets an entity CROID minted by Fulgora —
// one per ROR ID for funding and affiliation, one per retraction notice DOI
// for retractions. Matches whose entity ID has no entity CROID (e.g. a
// retraction record without a RetractionDOI) are skipped and counted.
//
// The relationship kinds are:
//   - "is-funded-by"    — nauvis item → ROR organization entity (funder matching)
//   - "funds"           — ROR organization entity → nauvis item
//   - "ror_affiliation" — nauvis item → ROR organization entity (affiliation matching)
//   - "is-retracted-by" — nauvis item → retraction notice entity
//   - "retracts"        — retraction notice entity → nauvis item
//
// lg may be nil to use the default logger.
func Run(ctx context.Context, vulcanusDBPath, fulgoraDBPath string, nexusStore *store.Store, lg *slog.Logger) error {
	if lg == nil {
		lg = slog.Default()
	}

	// Open DuckDB for Vulcanus data.
	vulcanusDB, err := openDuckDB(vulcanusDBPath)
	if err != nil {
		return fmt.Errorf("open vulcanus duckdb: %w", err)
	}
	defer vulcanusDB.Close()

	// Open Fulgora SQLite for dataset and entity croids.
	fulgoraDB, err := openSQLite(fulgoraDBPath)
	if err != nil {
		return fmt.Errorf("open fulgora sqlite: %w", err)
	}
	defer fulgoraDB.Close()

	// Collect nauvis croids keyed by DOI.
	nauvisCroids, err := queryNauvisCroids(ctx, vulcanusDB)
	if err != nil {
		return fmt.Errorf("query nauvis croids: %w", err)
	}

	// Collect ROR organization entity croids keyed by ROR ID.
	rorEntityCroids, err := queryEntityCroids(ctx, fulgoraDB, "ror")
	if err != nil {
		return fmt.Errorf("query ror entity croids: %w", err)
	}

	// Collect retraction notice entity croids keyed by retraction DOI.
	retrEntityCroids, err := queryEntityCroids(ctx, fulgoraDB, "retractionwatch")
	if err != nil {
		return fmt.Errorf("query retraction entity croids: %w", err)
	}

	// Collect matching triplets: nauvis DOI → relationship kinds.
	nauvisItemMatchesMap := make(map[string]*NauvisItemMatches)
	unresolvedRorIDs := 0
	unresolvedRetrDois := 0

	// ROR funder matches.
	if len(rorEntityCroids) > 0 {
		n, err := collectRorFunderMatches(ctx, vulcanusDB, nauvisCroids, rorEntityCroids, nauvisItemMatchesMap)
		if err != nil {
			return fmt.Errorf("collect ror funder matches: %w", err)
		}
		unresolvedRorIDs += n
	}

	// ROR affiliation matches.
	if len(rorEntityCroids) > 0 {
		n, err := collectRorAffilMatches(ctx, vulcanusDB, nauvisCroids, rorEntityCroids, nauvisItemMatchesMap)
		if err != nil {
			return fmt.Errorf("collect ror affiliation matches: %w", err)
		}
		unresolvedRorIDs += n
	}

	// Retraction matches.
	if len(retrEntityCroids) > 0 {
		n, err := collectRetractionMatches(ctx, vulcanusDB, nauvisCroids, retrEntityCroids, nauvisItemMatchesMap)
		if err != nil {
			return fmt.Errorf("collect retraction matches: %w", err)
		}
		unresolvedRetrDois += n
	}

	// Insert relationships.
	totalInserted := 0
	totalSkipped := 0

	for doi, m := range nauvisItemMatchesMap {
		croid, ok := nauvisCroids[doi]
		if !ok {
			continue
		}

		for orgCroid := range m.funderCroids {
			ins, skip, err := insertIfNew(ctx, nexusStore, croid, orgCroid, "is-funded-by")
			if err != nil {
				return fmt.Errorf("insert is-funded-by %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip

			ins, skip, err = insertIfNew(ctx, nexusStore, orgCroid, croid, "funds")
			if err != nil {
				return fmt.Errorf("insert funds %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip
		}

		for orgCroid := range m.affilCroids {
			ins, skip, err := insertIfNew(ctx, nexusStore, croid, orgCroid, "ror_affiliation")
			if err != nil {
				return fmt.Errorf("insert ror_affiliation %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip
		}

		for noticeCroid := range m.retractionCroids {
			ins, skip, err := insertIfNew(ctx, nexusStore, croid, noticeCroid, "is-retracted-by")
			if err != nil {
				return fmt.Errorf("insert is-retracted-by %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip

			ins, skip, err = insertIfNew(ctx, nexusStore, noticeCroid, croid, "retracts")
			if err != nil {
				return fmt.Errorf("insert retracts %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip
		}
	}

	lg.Info("producer: done",
		"inserted", totalInserted,
		"skipped", totalSkipped,
		"nauvis_items", len(nauvisItemMatchesMap),
		"unresolved_ror_ids", unresolvedRorIDs,
		"unresolved_retraction_dois", unresolvedRetrDois)

	return nil
}

// queryNauvisCroids returns a map from DOI to croid for all nauvis records
// that have a non-empty croid.
func queryNauvisCroids(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT doi, croid FROM nauvis WHERE croid IS NOT NULL AND croid != ''`)
	if err != nil {
		return nil, fmt.Errorf("query nauvis: %w", err)
	}
	defer rows.Close()

	m := make(map[string]string)
	for rows.Next() {
		var doi, croid string
		if err := rows.Scan(&doi, &croid); err != nil {
			return nil, fmt.Errorf("scan nauvis row: %w", err)
		}
		m[pid.Normalize(doi)] = croid
	}
	return m, rows.Err()
}

// queryEntityCroids returns the entity ID → CROID mapping recorded by
// Fulgora for a source (e.g. "ror" keyed by ROR ID, "retractionwatch" keyed
// by retraction notice DOI).
func queryEntityCroids(ctx context.Context, db *sql.DB, source string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT entity_id, croid FROM entities WHERE source = ?`, source)
	if err != nil {
		return nil, fmt.Errorf("query entities: %w", err)
	}
	defer rows.Close()

	m := make(map[string]string)
	for rows.Next() {
		var id, croid string
		if err := rows.Scan(&id, &croid); err != nil {
			return nil, fmt.Errorf("scan entity row: %w", err)
		}
		m[id] = croid
	}
	return m, rows.Err()
}

// collectRorFunderMatches finds all (nauvis item DOI, ROR organization CROID)
// pairs that have a funder match and records them in out. It returns the
// number of matches whose ROR ID has no entity CROID; those are skipped.
func collectRorFunderMatches(ctx context.Context, db *sql.DB, nauvisCroids map[string]string, rorEntityCroids map[string]string, out map[string]*NauvisItemMatches) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT nauvis_item_doi, ror_id FROM ror_funder_matches`)
	if err != nil {
		return 0, fmt.Errorf("query ror_funder_matches: %w", err)
	}
	defer rows.Close()

	unresolved := 0
	for rows.Next() {
		var doi, rorID string
		if err := rows.Scan(&doi, &rorID); err != nil {
			return 0, fmt.Errorf("scan ror funder row: %w", err)
		}
		normalizedDoi := pid.Normalize(doi)
		if _, ok := nauvisCroids[normalizedDoi]; !ok {
			continue
		}
		orgCroid, ok := rorEntityCroids[rorID]
		if !ok {
			unresolved++
			continue
		}
		m := out[normalizedDoi]
		if m == nil {
			m = &NauvisItemMatches{}
			out[normalizedDoi] = m
		}
		if m.funderCroids == nil {
			m.funderCroids = make(map[string]bool)
		}
		m.funderCroids[orgCroid] = true
	}
	return unresolved, rows.Err()
}

// collectRorAffilMatches finds all (nauvis item DOI, ROR organization CROID)
// pairs that have an affiliation match and records them in out. It returns
// the number of matches whose ROR ID has no entity CROID; those are skipped.
func collectRorAffilMatches(ctx context.Context, db *sql.DB, nauvisCroids map[string]string, rorEntityCroids map[string]string, out map[string]*NauvisItemMatches) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT nauvis_item_doi, ror_id FROM ror_affiliation_matches`)
	if err != nil {
		return 0, fmt.Errorf("query ror_affiliation_matches: %w", err)
	}
	defer rows.Close()

	unresolved := 0
	for rows.Next() {
		var doi, rorID string
		if err := rows.Scan(&doi, &rorID); err != nil {
			return 0, fmt.Errorf("scan ror affil row: %w", err)
		}
		normalizedDoi := pid.Normalize(doi)
		if _, ok := nauvisCroids[normalizedDoi]; !ok {
			continue
		}
		orgCroid, ok := rorEntityCroids[rorID]
		if !ok {
			unresolved++
			continue
		}
		m := out[normalizedDoi]
		if m == nil {
			m = &NauvisItemMatches{}
			out[normalizedDoi] = m
		}
		if m.affilCroids == nil {
			m.affilCroids = make(map[string]bool)
		}
		m.affilCroids[orgCroid] = true
	}
	return unresolved, rows.Err()
}

// collectRetractionMatches finds all (nauvis item DOI, retraction notice
// CROID) pairs and records them in out. It returns the number of matches
// whose retraction DOI has no entity CROID (including records without one);
// those are skipped.
func collectRetractionMatches(ctx context.Context, db *sql.DB, nauvisCroids map[string]string, retrEntityCroids map[string]string, out map[string]*NauvisItemMatches) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT original_paper_doi, COALESCE(retraction_doi, '') FROM retractionwatch`)
	if err != nil {
		return 0, fmt.Errorf("query retractionwatch: %w", err)
	}
	defer rows.Close()

	unresolved := 0
	for rows.Next() {
		var doi, noticeDoi string
		if err := rows.Scan(&doi, &noticeDoi); err != nil {
			return 0, fmt.Errorf("scan retraction row: %w", err)
		}
		normalizedDoi := pid.Normalize(doi)
		if _, ok := nauvisCroids[normalizedDoi]; !ok {
			continue
		}
		noticeCroid, ok := retrEntityCroids[noticeDoi]
		if !ok {
			unresolved++
			continue
		}
		m := out[normalizedDoi]
		if m == nil {
			m = &NauvisItemMatches{}
			out[normalizedDoi] = m
		}
		if m.retractionCroids == nil {
			m.retractionCroids = make(map[string]bool)
		}
		m.retractionCroids[noticeCroid] = true
	}
	return unresolved, rows.Err()
}

// insertIfNew delegates to store.Insert which handles dedup internally
// using the composite unique constraint. Returns (inserted, skipped, error).
func insertIfNew(ctx context.Context, s *store.Store, source, target, rel string) (int, int, error) {
	_, inserted, err := s.Insert(ctx, store.Relationship{
		Source:       source,
		Target:       target,
		Relationship: rel,
	})
	if err != nil {
		return 0, 0, err
	}
	if inserted {
		return 1, 0, nil
	}
	return 0, 1, nil
}

func openDuckDB(path string) (*sql.DB, error) {
	conn, err := duckdb.NewConnector(path, nil)
	if err != nil {
		return nil, fmt.Errorf("duckdb connect: %w", err)
	}
	return sql.OpenDB(conn), nil
}

func openSQLite(path string) (*sql.DB, error) {
	return sql.Open("sqlite", path)
}
