# Vulcanus Storage Design

> This page originally described a planned optimization. The plan has been
> implemented; this version documents the storage layout as it stands.

## Why denormalized columns

All data (nauvis/Crossref works, ROR organizations, Retraction Watch records)
lands verbatim in a `record JSON` column. Queries that match or join on
JSON-extracted fields are slow: no predicate pushdown, JSON parsing on every
row, no columnar benefit. Tables therefore also carry denormalized columns for
the fields used in matching and joins. The `record` column is preserved
byte-for-byte, so consumers that rely on it keep working.

## Current schema

### nauvis table

| Column | Type | Source |
|--------|------|--------|
| `record` | JSON | Full Crossref work JSON (verbatim) |
| `croid` | TEXT | CROID minted for the item's DOI |
| `doi` | TEXT | The item's DOI |
| `funder_names` | JSON | `$.funder[*].name` as a JSON array |
| `affiliation_names` | JSON | `$.author[*].affiliation[*].name` as a JSON array |

### ror table

| Column | Type | Source |
|--------|------|--------|
| `record` | JSON | Full ROR organization JSON (verbatim) |
| `ror_id` | TEXT | `$.id` |
| `country` | TEXT | `$.country` |
| `status` | TEXT | `$.status` |
| `names` | JSON | `$.names[*].value` as a JSON array |

### retractionwatch table

| Column | Type | Source |
|--------|------|--------|
| `record` | JSON | Full record (verbatim) |
| `original_paper_doi` | TEXT | `$.original_paper_doi` — indexed (`idx_retraction_doi`) for retraction joins |
| `retraction_doi` | TEXT | `$.retraction_doi` |

### Other Fulgora sources

Each additional source gets a table with just `record JSON`, ingested through
the generic path (`to_json(STRUCT_PACK(...))` over `read_parquet()`).

### Match results

* `ror_funder_matches` and `ror_affiliation_matches` (`nauvis_item_doi`,
  `name`, `ror_id`, `ror_name`, `confidence`) — written by `-match-ror`; both
  tables are reset at the start of each matching run.
* `retractions` — a DuckDB **view** (not a table) joining `nauvis` with
  `retractionwatch` on the paper's DOI, rebuilt by `-match-retractions`.

## Migration

`internal/ingest/migration.go` upgrades existing databases in place:
`ALTER TABLE ... ADD COLUMN` for each denormalized column, then an
`UPDATE ... WHERE <column> IS NULL` backfill that extracts the values from
`record` via `json_extract_string` / `json_extract`. Tables created fresh
already carry the full column set.

## Ingestion paths

* **Parquet** — the nauvis and ror ingestors project typed columns directly
  from the Parquet file into the denormalized columns (`record` still built
  with `to_json(T)`); the nauvis CROID comes from the `{croid}.parquet`
  filename. Generic sources go through `to_json(STRUCT_PACK(...))` into
  `record` only.
* **NDJSON/JSON files** — rows are inserted with the denormalized fields
  extracted; the nauvis CROID is looked up per DOI from the nauvis SQLite
  database.
* **Reset semantics** — each run empties the target tables before re-inserting,
  so re-running replaces the previous snapshot rather than accumulating
  duplicates.