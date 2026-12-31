// Package fetcher reads matched data from Vulcanus's DuckDB and entity CROIDs
// from Fulgora's SQLite registry, then generates relationship records for
// Nexus: nauvis items linked to the entity CROIDs (ROR organizations for
// funding and affiliations, retraction notices for retractions, roster
// members for deposits) they relate to. Each relationship records as evidence
// which fulgora dataset the match was derived from, when Vulcanus stamped
// that provenance onto its tables.
package fetcher

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/nexus/nexus/internal/store"
	"github.com/nexus/pid/pid"
	_ "modernc.org/sqlite"
)

// provenance identifies the fulgora dataset a match was derived from: the
// source name, the dataset's version label, and the CROID fulgora minted for
// that version. Version and CROID are empty when Vulcanus's tables predate
// provenance stamping.
type provenance struct {
	source  string
	version string
	croid   string
}

// evidence renders p as the JSON stored in relationship_evidence, or "" when
// no provenance is known.
func (p provenance) evidence() string {
	if p.version == "" && p.croid == "" {
		return ""
	}
	b, err := json.Marshal(struct {
		Source         string `json:"source"`
		DatasetVersion string `json:"dataset_version,omitempty"`
		DatasetCroid   string `json:"dataset_croid,omitempty"`
	}{Source: p.source, DatasetVersion: p.version, DatasetCroid: p.croid})
	if err != nil {
		return ""
	}
	return string(b)
}

// NauvisItemMatches tracks which relationship kinds apply to a single nauvis
// item, each keyed by the target entity CROID together with the provenance of
// the match that produced it.
type NauvisItemMatches struct {
	funderCroids     map[string]provenance // ROR organizations funding the item
	affilCroids      map[string]provenance // ROR organizations the item is affiliated with
	retractionCroids map[string]provenance // retraction notices retracting the item
	memberCroids     map[string]provenance // roster members depositing the item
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
//   - "is-deposited-by" — nauvis item → roster member entity (member matching)
//   - "deposits"        — roster member entity → nauvis item
//
// Each relationship records, as evidence, which fulgora dataset the match was
// derived from (source, version, and the dataset CROID), when Vulcanus stamped
// that provenance onto its tables. Relationships whose source table predates
// provenance stamping get no evidence.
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

	// Collect roster member entity croids keyed by member id.
	memberEntityCroids, err := queryEntityCroids(ctx, fulgoraDB, "member_info")
	if err != nil {
		return fmt.Errorf("query member entity croids: %w", err)
	}

	// Record the entity CROIDs the fetch resolved, one snapshot per fulgora
	// source, so the nexus service can look an entity's CROID up by id.
	for source, croids := range map[string]map[string]string{
		"ror":             rorEntityCroids,
		"retractionwatch": retrEntityCroids,
		"member_info":     memberEntityCroids,
	} {
		if err := nexusStore.ReplaceEntityCroids(ctx, source, croids); err != nil {
			return fmt.Errorf("record %s entity croids: %w", source, err)
		}
	}

	// Collect matching triplets: nauvis DOI → relationship kinds.
	nauvisItemMatchesMap := make(map[string]*NauvisItemMatches)
	unresolvedRorIDs := 0
	unresolvedRetrDois := 0
	unresolvedMemberIDs := 0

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

	// Member matches. Skipped when vulcanus has not run member matching yet:
	// the match table simply does not exist.
	if len(memberEntityCroids) > 0 && hasTable(ctx, vulcanusDB, "member_work_matches") {
		n, err := collectMemberMatches(ctx, vulcanusDB, nauvisCroids, memberEntityCroids, nauvisItemMatchesMap)
		if err != nil {
			return fmt.Errorf("collect member matches: %w", err)
		}
		unresolvedMemberIDs += n
	}

	// Insert relationships.
	totalInserted := 0
	totalSkipped := 0

	for doi, m := range nauvisItemMatchesMap {
		croid, ok := nauvisCroids[doi]
		if !ok {
			continue
		}

		for orgCroid, prov := range m.funderCroids {
			ins, skip, err := insertIfNew(ctx, nexusStore, croid, orgCroid, "is-funded-by", prov.evidence())
			if err != nil {
				return fmt.Errorf("insert is-funded-by %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip

			ins, skip, err = insertIfNew(ctx, nexusStore, orgCroid, croid, "funds", prov.evidence())
			if err != nil {
				return fmt.Errorf("insert funds %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip
		}

		for orgCroid, prov := range m.affilCroids {
			ins, skip, err := insertIfNew(ctx, nexusStore, croid, orgCroid, "ror_affiliation", prov.evidence())
			if err != nil {
				return fmt.Errorf("insert ror_affiliation %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip
		}

		for noticeCroid, prov := range m.retractionCroids {
			ins, skip, err := insertIfNew(ctx, nexusStore, croid, noticeCroid, "is-retracted-by", prov.evidence())
			if err != nil {
				return fmt.Errorf("insert is-retracted-by %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip

			ins, skip, err = insertIfNew(ctx, nexusStore, noticeCroid, croid, "retracts", prov.evidence())
			if err != nil {
				return fmt.Errorf("insert retracts %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip
		}

		for memberCroid, prov := range m.memberCroids {
			ins, skip, err := insertIfNew(ctx, nexusStore, croid, memberCroid, "is-deposited-by", prov.evidence())
			if err != nil {
				return fmt.Errorf("insert is-deposited-by %s: %w", croid, err)
			}
			totalInserted += ins
			totalSkipped += skip

			ins, skip, err = insertIfNew(ctx, nexusStore, memberCroid, croid, "deposits", prov.evidence())
			if err != nil {
				return fmt.Errorf("insert deposits %s: %w", croid, err)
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
		"unresolved_retraction_dois", unresolvedRetrDois,
		"unresolved_member_ids", unresolvedMemberIDs)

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
// pairs that have a funder match and records them in out, together with the
// ROR dataset provenance vulcanus stamped on the match. It returns the number
// of matches whose ROR ID has no entity CROID; those are skipped.
func collectRorFunderMatches(ctx context.Context, db *sql.DB, nauvisCroids map[string]string, rorEntityCroids map[string]string, out map[string]*NauvisItemMatches) (int, error) {
	prov := hasProvenanceColumns(ctx, db, "ror_funder_matches")
	q := `SELECT DISTINCT nauvis_item_doi, ror_id FROM ror_funder_matches`
	if prov {
		q = `SELECT DISTINCT nauvis_item_doi, ror_id, COALESCE(dataset_version, ''), COALESCE(dataset_croid, '') FROM ror_funder_matches`
	}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return 0, fmt.Errorf("query ror_funder_matches: %w", err)
	}
	defer rows.Close()

	unresolved := 0
	for rows.Next() {
		var doi, rorID, version, croid string
		scan := []any{&doi, &rorID}
		if prov {
			scan = append(scan, &version, &croid)
		}
		if err := rows.Scan(scan...); err != nil {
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
			m.funderCroids = make(map[string]provenance)
		}
		m.funderCroids[orgCroid] = provenance{source: "ror", version: version, croid: croid}
	}
	return unresolved, rows.Err()
}

// collectRorAffilMatches finds all (nauvis item DOI, ROR organization CROID)
// pairs that have an affiliation match and records them in out, together with
// the ROR dataset provenance vulcanus stamped on the match. It returns the
// number of matches whose ROR ID has no entity CROID; those are skipped.
func collectRorAffilMatches(ctx context.Context, db *sql.DB, nauvisCroids map[string]string, rorEntityCroids map[string]string, out map[string]*NauvisItemMatches) (int, error) {
	prov := hasProvenanceColumns(ctx, db, "ror_affiliation_matches")
	q := `SELECT DISTINCT nauvis_item_doi, ror_id FROM ror_affiliation_matches`
	if prov {
		q = `SELECT DISTINCT nauvis_item_doi, ror_id, COALESCE(dataset_version, ''), COALESCE(dataset_croid, '') FROM ror_affiliation_matches`
	}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return 0, fmt.Errorf("query ror_affiliation_matches: %w", err)
	}
	defer rows.Close()

	unresolved := 0
	for rows.Next() {
		var doi, rorID, version, croid string
		scan := []any{&doi, &rorID}
		if prov {
			scan = append(scan, &version, &croid)
		}
		if err := rows.Scan(scan...); err != nil {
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
			m.affilCroids = make(map[string]provenance)
		}
		m.affilCroids[orgCroid] = provenance{source: "ror", version: version, croid: croid}
	}
	return unresolved, rows.Err()
}

// collectRetractionMatches finds all (nauvis item DOI, retraction notice
// CROID) pairs and records them in out, together with the retractionwatch
// dataset provenance vulcanus stamped on the table. It returns the number of
// matches whose retraction DOI has no entity CROID (including records without
// one); those are skipped.
func collectRetractionMatches(ctx context.Context, db *sql.DB, nauvisCroids map[string]string, retrEntityCroids map[string]string, out map[string]*NauvisItemMatches) (int, error) {
	prov := hasProvenanceColumns(ctx, db, "retractionwatch")
	q := `SELECT DISTINCT original_paper_doi, COALESCE(retraction_doi, '') FROM retractionwatch`
	if prov {
		q = `SELECT DISTINCT original_paper_doi, COALESCE(retraction_doi, ''), COALESCE(dataset_version, ''), COALESCE(dataset_croid, '') FROM retractionwatch`
	}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return 0, fmt.Errorf("query retractionwatch: %w", err)
	}
	defer rows.Close()

	unresolved := 0
	for rows.Next() {
		var doi, noticeDoi, version, croid string
		scan := []any{&doi, &noticeDoi}
		if prov {
			scan = append(scan, &version, &croid)
		}
		if err := rows.Scan(scan...); err != nil {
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
			m.retractionCroids = make(map[string]provenance)
		}
		m.retractionCroids[noticeCroid] = provenance{source: "retractionwatch", version: version, croid: croid}
	}
	return unresolved, rows.Err()
}

// collectMemberMatches finds all (nauvis item DOI, roster member CROID) pairs
// and records them in out, together with the member_info dataset provenance
// vulcanus stamped on the match. It returns the number of matches whose member
// id has no entity CROID; those are skipped.
func collectMemberMatches(ctx context.Context, db *sql.DB, nauvisCroids map[string]string, memberEntityCroids map[string]string, out map[string]*NauvisItemMatches) (int, error) {
	prov := hasProvenanceColumns(ctx, db, "member_work_matches")
	q := `SELECT DISTINCT nauvis_item_doi, member_id FROM member_work_matches`
	if prov {
		q = `SELECT DISTINCT nauvis_item_doi, member_id, COALESCE(dataset_version, ''), COALESCE(dataset_croid, '') FROM member_work_matches`
	}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return 0, fmt.Errorf("query member_work_matches: %w", err)
	}
	defer rows.Close()

	unresolved := 0
	for rows.Next() {
		var doi, memberID, version, croid string
		scan := []any{&doi, &memberID}
		if prov {
			scan = append(scan, &version, &croid)
		}
		if err := rows.Scan(scan...); err != nil {
			return 0, fmt.Errorf("scan member row: %w", err)
		}
		normalizedDoi := pid.Normalize(doi)
		if _, ok := nauvisCroids[normalizedDoi]; !ok {
			continue
		}
		memberCroid, ok := memberEntityCroids[memberID]
		if !ok {
			unresolved++
			continue
		}
		m := out[normalizedDoi]
		if m == nil {
			m = &NauvisItemMatches{}
			out[normalizedDoi] = m
		}
		if m.memberCroids == nil {
			m.memberCroids = make(map[string]provenance)
		}
		m.memberCroids[memberCroid] = provenance{source: "member_info", version: version, croid: croid}
	}
	return unresolved, rows.Err()
}

// hasTable reports whether table exists in the main schema of the main
// (non-temporary) DuckDB database.
func hasTable(ctx context.Context, db *sql.DB, table string) bool {
	var count int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM duckdb_tables()
		 WHERE table_name = ? AND temporary = false AND schema_name = 'main'`, table).Scan(&count)
	return err == nil && count > 0
}

// hasProvenanceColumns reports whether table carries the dataset_version and
// dataset_croid columns vulcanus stamps during ingest. Tables from before
// provenance stamping lack them; relationships built from those simply get no
// evidence.
func hasProvenanceColumns(ctx context.Context, db *sql.DB, table string) bool {
	var cols int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM duckdb_columns()
		 WHERE table_name = ? AND column_name IN ('dataset_version', 'dataset_croid') AND schema_name = 'main'`,
		table).Scan(&cols)
	return err == nil && cols == 2
}

// insertIfNew delegates to store.Insert which handles dedup internally
// using the composite unique constraint, refreshing evidence when the
// relationship already exists. Returns (inserted, skipped, error).
func insertIfNew(ctx context.Context, s *store.Store, source, target, rel, evidence string) (int, int, error) {
	_, inserted, err := s.Insert(ctx, store.Relationship{
		Source:       source,
		Target:       target,
		Relationship: rel,
		Evidence:     evidence,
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
	conn, err := duckdb.NewConnector(path+"?access_mode=read_only", nil)
	if err != nil {
		return nil, fmt.Errorf("duckdb connect: %w", err)
	}
	return sql.OpenDB(conn), nil
}

func openSQLite(path string) (*sql.DB, error) {
	return sql.Open("sqlite", path)
}
