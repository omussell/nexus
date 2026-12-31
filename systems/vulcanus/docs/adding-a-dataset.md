# Adding a New Dataset

This page walks through wiring a new Fulgora dataset into Vulcanus: ingest,
(optional) denormalized columns, (optional) matching, and what Nexus needs if
the matches should become relationships. Collection itself is covered by
`systems/fulgora/docs/adding-a-dataset.md`; publishing by
`systems/aquilo/docs/adding-a-dataset.md`.

```
Fulgora registry + NDJSON/Parquet ──ingest──▶ DuckDB `<source>` table
                                     ──match──▶ match tables ──▶ Nexus relationships
```

## 1. Ingest happens automatically

`runFulgora` in `internal/ingest/ingest.go` iterates every source recorded in
the Fulgora registry. A source with no explicit case in the switch falls into
the `default` branch: a table named after the source is created (reset on each
run) and every NDJSON line — or Parquet row, via `ingestParquet` — is stored
verbatim in a single `record` JSON column. **No code change is required to
get the data into DuckDB.**

What the default path does *not* give you:

- typed/denormalized columns for efficient querying
- `dataset_version` / `dataset_croid` provenance columns (the default table
  has no such columns and `stampProvenance` is not called for it)
- matching

Add the explicit wiring below when you need any of those.

## 2. Denormalized columns (optional)

Follow the `member_info` pattern (the simplest of the three):

1. **Table shape** — add `ensureMemberInfoTable`-style helpers in
   `internal/ingest/ingest.go`:

   ```go
   func ensureMysourceTable(ctx context.Context, tx *sql.Tx) error // CREATE TABLE IF NOT EXISTS mysource (record JSON, <typed columns>, dataset_version TEXT, dataset_croid TEXT)
   func resetMysourceTable(ctx context.Context, tx *sql.Tx) error  // ensure + DELETE FROM
   func ingestParquetMysource(ctx context.Context, tx *sql.Tx, path string, lg *slog.Logger) (int, error) // INSERT ... SELECT to_json(T), <extraction> FROM read_parquet(?) AS T
   ```

   Keep `dataset_version`/`dataset_croid` in the shape: Nexus reads them as
   relationship evidence.
2. **Ingest case** — add `case "mysource":` to the switch in `runFulgora`:
   reset the table, ingest Parquet (`src.ParquetPath()`) or NDJSON with a
   prepared `INSERT` using `json_extract_string(?, '$.<field>')` per typed
   column (`ingestFileDenormalized`, argument count = columns + record), then
   `stampProvenance(ctx, tx, "mysource", src.Version(), src.Croid())`.
3. **Migration** — add `migrateMysource` in `internal/ingest/migration.go`
   (`addColumn` + backfill `UPDATE` from `record`), called from
   `migrateSchema`, so existing DuckDB files gain the columns on the next run.
4. **Index** (optional) — for large tables used by matching, create an index
   on the join column after the insert (`CREATE INDEX IF NOT EXISTS`, as
   `member_matches.go` and `retractions.go` do).

## 3. Matching (optional)

Each matcher is one file in `internal/ingest/` plus one flag:

1. **`internal/ingest/<name>_matches.go`** — export
   `RunMysourceMatches(ctx context.Context, dbPath string) error`. Pattern
   (see `member_matches.go` for the simple join, `ror_matches.go` for the
   parallel worker-pool variant):
   - open DuckDB; no-op when either input table is missing (`hasTable`)
   - read dataset provenance with `tableProvenance(ctx, db, "<source>")`
   - compute matches (exact join, or fuzzy via `internal/match` — add a
     `DuckDBClient` method there when the matcher needs scoring/normalization
     from `internal/match/normalize.go`)
   - drop and recreate the result table so re-runs are idempotent, with the
     match columns **plus `dataset_version`/`dataset_croid`**, and insert the
     stamped provenance on every row
2. **Flag** — add `-match-mysource` to `main.go` and call
   `ingest.RunMysourceMatches(ctx, *outDB)` when set.
3. **Tests** — follow `member_matches_test.go` / `ror_matches_test.go`:
   build a small DuckDB fixture, run the matcher, assert the result table.

## 4. Run and verify

```bash
cd systems/vulcanus
go build -o vulcanus .
./vulcanus -nauvis-db ../nauvis/nauvis.db -nauvis-dir ../nauvis/out \
  -fulgora-db ../fulgora/fulgora.db -fulgora-dir ../fulgora \
  -parquet -match-mysource
```

Check with the DuckDB CLI:

```
duckdb vulcanus.duckdb
.tables                       -- mysource table present
SELECT COUNT(*) FROM mysource;
SELECT dataset_version, dataset_croid FROM mysource LIMIT 1;
```

## 5. If the matches should become relationships (Nexus)

Nexus turns Vulcanus match tables into relationship triples
(`systems/nexus/internal/fetcher/fetcher.go`). Relationship *types* are
dynamic — `relationship_types` rows are inserted on demand, no schema change —
but the fetcher hard-codes which sources and tables it reads. To publish a
new relationship kind:

1. `queryEntityCroids(ctx, fulgoraDB, "<source>")` — the entity IDs the
   Fulgora source minted CROIDs for (requires `EntityIDSource` in Fulgora).
2. `nexusStore.ReplaceEntityCroids(ctx, "<source>", croids)` — register them
   in Nexus's `entity_croids` table (the service's `GET
   /entity/{source}/{entity_id}` lookup).
3. A `collect<Name>Matches` function reading the Vulcanus result table
   (DOI → entity ID + provenance, via `hasProvenanceColumns`), wired into
   `fetcher.Run`.
4. `insertIfNew` calls with the new relationship names; add the pair to
   `reciprocalRelationship` in Aquilo's `internal/store/store.go` only if the
   new type is a two-sided pair (see the Aquilo guide).

## 6. Pipeline script

`scripts/run_pipeline.sh` cleans and re-runs everything end to end. When
adding a dataset, extend its fulgora fetch step (one `./fulgora fetch ...
<name>` line) and, if matching was added, the vulcanus flags — otherwise the
new source is simply ingested by the existing `-only all` run.