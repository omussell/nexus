# FULGORA

Fulgora is the **data collection** system of the Research Nexus pipeline. It
downloads datasets from external sources, standardizes them, stores them in a
reproducible layout, and tracks their versions so other systems always know
what the newest available version is.

Currently three sources are implemented; each lives in its own package so new
contributors can add a source without touching the others:

| source              | upstream                                                        | version label        |
|---------------------|-----------------------------------------------------------------|----------------------|
| `ror`               | [ROR data dump](https://zenodo.org/communities/ror-data) (Zenodo) | `vX.X-...` -> `X.X` |
| `retractionwatch`   | [Retraction Watch CSV](https://gitlab.com/crossref/retraction-watch-data) | commit date of the CSV |
| `member_info`       | [Crossref member roster](https://api.crossref.org/members) (cursor-paginated REST API) | collection date (UTC) |

## Architecture

```
cmd: main.go            ->  fetch / status / serve
internal/source         ->  the Source interface + shared download helper
internal/source/ror     ->  ROR (Zenodo) source
internal/source/retractionwatch -> Retraction Watch (GitLab) source
internal/source/memberinfo -> Crossref member roster (cursor-paginated API) source
internal/sources        ->  the registry: add a source here
internal/collect        ->  the fetch workflow (check, download, process, record, mint CROID + entity CROIDs, export Parquet)
internal/store          ->  the query/persistence layer
internal/db             ->  sqlc-generated code (DO NOT EDIT)
internal/migrate        ->  schema.sql + Apply()
internal/server         ->  HTTP service for discovery
db/queries              ->  the SQL that sqlc reads
sqlc.yaml               ->  sqlc config
```

## Storage layout

Raw downloads are kept verbatim under `initial_input/`, and the standardized
result under `output/`, per source:

```
<root>/<source>/initial_input/<source>-<version>_<timestamp><ext>   (raw file)
<root>/<source>/output/<...>                                          (standardized)
<root>/<source>/output/<source>-<version>.parquet                    (consolidated Parquet export)
<parquetDir>/{croid}.parquet                                          (CROID-named Parquet export, if configured)
```

The `--root` flag (or `FULGORA_ROOT`) controls where this tree lives.
The `--parquet-dir` flag (or `FULGORA_PARQUET_DIR`) controls where Parquet
files are written. Metadata about every collected version — and which one is
the latest — is recorded in a SQLite database.

## Schema

Three tables: `datasets` (one row per collected version, with a `croid` column
for the minted Crossref Research Object ID), `latest` (one row per source
pointing at the newest `datasets` row), and `entities` (entity ID → CROID
mapping for sources that implement `source.EntityIDSource` — e.g. one CROID
per ROR ID in the ROR dataset). See `internal/migrate/schema.sql`.

## CLI

```
fulgora fetch   [source ...]   check for & download new dataset versions
fulgora status  [source ...]   print the latest collected version per source
fulgora serve                 start the HTTP discovery service (default :8090)
```

`fetch` is idempotent: a version already recorded in the database is skipped,
so it is safe to run on a schedule (daily/weekly). If no source is named, all
registered sources are processed.

Flags (or `FULGORA_DB`, `FULGORA_ROOT`, `FULGORA_CROID_URL`, `FULGORA_PARQUET_DIR`, `FULGORA_ADDR` env vars):

| flag | env var | default | meaning |
|------|---------|---------|---------|
| `-db` | `FULGORA_DB` | `fulgora.db` | path to the SQLite database |
| `-root` | `FULGORA_ROOT` | `.` | root dir for per-source data |
| `-croid-url` | `FULGORA_CROID_URL` | `` | CROID service URL; empty disables CROID minting |
| `-parquet-dir` | `FULGORA_PARQUET_DIR` | `` | directory to write Parquet files; empty disables |
| `-addr` | `FULGORA_ADDR` | `:8090` | listen address for `serve` |

Example:

```console
$ fulgora fetch ror --croid-url http://localhost:9090 --parquet-dir ./parquet
[ror] collected 1.63 -> fulgora/ror/output/1.63 (croid: croid_croid_croid_croid-parquet_croid)
```

## HTTP API

Started with `fulgora serve`:

- `GET /`                         — service banner
- `GET /healthz`                  — liveness probe
- `GET /latest`                   — every source's latest version
- `GET /latest/{source}`          — one source's latest version
- `GET /latest/{source}/history`  — every version of a source (newest first)

Each dataset includes a `croid` field when CROID minting is enabled.

## Adding a new source

1. Create `internal/source/<name>/<name>.go` implementing the
   `source.Source` interface (`Name`, `CheckLatest`, `Process`).
2. Add a factory function to `internal/sources/sources.go`.
3. `go build ./... && go test ./...` — that's it. `fetch`, `status`, and `serve`
   pick the source up automatically.

## Development

- Go toolchain (module `github.com/nexus/fulgora`), `modernc.org/sqlite`.
- After changing `db/queries/*.sql`, regenerate with `sqlc generate`.
- `go vet ./...`, `go build ./...`, `go test ./...`.
