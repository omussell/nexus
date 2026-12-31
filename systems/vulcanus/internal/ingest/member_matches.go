package ingest

import (
	"context"
	"database/sql"
	"fmt"
)

// memberRecordsViewName is the DuckDB view that joins each `nauvis` record's
// member id (the record's `member` field) against the `member_info` table's
// member_id, exposing the record next to its member's identity.
const memberRecordsViewName = "member_records"

// memberWorkMatchesTable is the table materialising the same join as the
// member_records view, with the member_info dataset provenance stamped on
// every row, so downstream systems can build member↔work relationships with
// evidence.
const memberWorkMatchesTable = "member_work_matches"

// RunMemberMatches matches the member ids carried in the nauvis records to
// their members in the member_info table, rebuilding the `member_records`
// view and the `member_work_matches` table over the DuckDB at dbPath. It is
// a no-op if either the `nauvis` or `member_info` table does not yet exist —
// providers can be ingested at different times, and both simply become
// available the moment both tables are present.
func RunMemberMatches(ctx context.Context, dbPath string) error {
	db, err := openDuckDB(dbPath)
	if err != nil {
		return fmt.Errorf("open DuckDB: %w", err)
	}
	defer db.Close()

	if !hasTable(ctx, db, "nauvis") || !hasTable(ctx, db, "member_info") {
		return nil
	}

	// Ensure the index on member_id exists for the join query.
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_member_info_id ON member_info(member_id)`); err != nil {
		return fmt.Errorf("create member_info index: %w", err)
	}

	// Provenance of the member_info dataset the matches derive from, stamped
	// onto the member_info table by ingest. Empty when the table predates
	// provenance stamping.
	provVersion, provCroid := tableProvenance(ctx, db, "member_info")

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := buildMemberRecordsView(ctx, tx); err != nil {
		return err
	}
	if err := buildMemberWorkMatches(ctx, tx, provVersion, provCroid); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// buildMemberRecordsView atomically creates (or replaces) the `member_records`
// view inside the caller's transaction, so the view lands or rolls back exactly
// with the rest of the matching run. It is a no-op if the `nauvis` or
// `member_info` table has not yet been ingested — providers can be imported at
// different times, and the view simply becomes available the moment both
// tables are present.
func buildMemberRecordsView(ctx context.Context, tx *sql.Tx) error {
	if exist, err := tablesExist(ctx, tx, "nauvis", "member_info"); err != nil {
		return fmt.Errorf("check for source tables: %w", err)
	} else if !exist {
		return nil
	}
	stmt := `
		CREATE OR REPLACE VIEW ` + memberRecordsViewName + ` AS
		SELECT
			n.record AS nauvis_record,
			n.doi,
			m.member_id,
			m.primary_name AS member_name
		FROM nauvis AS n
		JOIN member_info AS m
		    ON json_extract_string(n.record, '$.member') = m.member_id`
	if _, err := tx.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("create view %s: %w", memberRecordsViewName, err)
	}
	return nil
}

// buildMemberWorkMatches atomically creates (or replaces) the
// `member_work_matches` table inside the caller's transaction: every nauvis
// record next to its roster member, with the member_info dataset provenance
// stamped on each row. It is a no-op if the `nauvis` or `member_info` table
// has not yet been ingested.
func buildMemberWorkMatches(ctx context.Context, tx *sql.Tx, provVersion, provCroid string) error {
	if exist, err := tablesExist(ctx, tx, "nauvis", "member_info"); err != nil {
		return fmt.Errorf("check for source tables: %w", err)
	} else if !exist {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+quoted(memberWorkMatchesTable)); err != nil {
		return fmt.Errorf("drop %s: %w", memberWorkMatchesTable, err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE `+quoted(memberWorkMatchesTable)+` (
		nauvis_item_doi  TEXT,
		member_id        TEXT,
		member_name      TEXT,
		dataset_version  TEXT,
		dataset_croid    TEXT
	)`); err != nil {
		return fmt.Errorf("create %s: %w", memberWorkMatchesTable, err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO `+quoted(memberWorkMatchesTable)+`
		    (nauvis_item_doi, member_id, member_name, dataset_version, dataset_croid)
		SELECT n.doi, m.member_id, m.primary_name, ?, ?
		FROM nauvis AS n
		JOIN member_info AS m
		    ON json_extract_string(n.record, '$.member') = m.member_id`,
		provVersion, provCroid); err != nil {
		return fmt.Errorf("insert %s: %w", memberWorkMatchesTable, err)
	}
	return nil
}