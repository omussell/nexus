# Adding a New Dataset

This page walks through adding a new third-party dataset (e.g. OpenCitations,
OpenAlex, a funder registry) to Fulgora, so the rest of the pipeline can pick
it up. Fulgora's job ends at collection: the standardized NDJSON output, the
registry rows, the CROIDs, and the Parquet export. What happens after that is
covered by `systems/vulcanus/docs/adding-a-dataset.md` (ingest + matching)
and `systems/aquilo/docs/adding-a-dataset.md` (publishing).

```
upstream provider ──fetch──▶ Fulgora (registry + NDJSON + Parquet + CROIDs)
                                   │
                                   ▼
                    Vulcanus ingests ──▶ Aquilo publishes
```

The canonical in-code guides live in the package comments of
`internal/source/source.go` and `internal/sources/sources.go`; this page is
the operational checklist around them.

## 1. Implement the source package

Create `internal/source/<name>/<name>.go` implementing the `Source`
interface:

| method | job |
|--------|-----|
| `Name() string` | the source identifier; used as the directory name under the data root, the database key, and the DuckDB table name downstream |
| `CheckLatest(ctx) (*source.Latest, error)` | query the upstream (HTTP API, git repo, ...) and report the newest **version label** and **download URL** without downloading the file |
| `Process(ctx, version, rawPath, outRoot) (string, error)` | parse the raw file and write the standardized NDJSON under `outRoot` with `output.JSONFile`; return the output path |
| `ConvertParquet(data []byte) ([]byte, error)` | convert the NDJSON to Parquet bytes via a row struct with `parquet` tags; return `nil` if Parquet is not wanted |

Skeleton:

```go
package mysource

import (
    "context"
    "github.com/nexus/fulgora/internal/output"
    "github.com/nexus/fulgora/internal/source"
)

const name = "mysource"

type Source struct {
    client *http.Client
}

func New() *Source { return &Source{client: &http.Client{Timeout: 30 * time.Second}} }

func (s *Source) Name() string { return name }
func (s *Source) CheckLatest(ctx context.Context) (*source.Latest, error) { ... }
func (s *Source) Process(ctx context.Context, version, rawPath, outRoot string) (string, error) {
    // Parse rawPath -> transform -> output.JSONFile(rows, outRoot, name+"-"+version)
}
func (s *Source) ConvertParquet(data []byte) ([]byte, error) { ... }
```

Rules the collector depends on:

- **The version label must change whenever the data changes.** Skip/dedup is
  keyed on `(source, version)`; a stable label means new data is never
  downloaded. For sources without explicit versioning, derive the label from
  the upstream commit date or the current date (see `retractionwatch`).
- **Network use is collection-time only.** All upstream calls belong in
  `CheckLatest`/`Process`. No other system queries external APIs at runtime
  (repo-wide rule).
- **Write output atomically.** Use `output.JSONFile` (temp file + rename);
  never leave partial content behind. The download helper
  `source.Download` already does this for the raw file.
- **One goroutine per source.** Sources run in parallel during `fetch` and
  must not share mutable state; construct everything inside `New`/`Process`.

### Entity CROIDs (optional)

If the dataset's records carry stable identifiers (ROR IDs, DOIs, member
ids, ...), also implement `source.EntityIDSource`:

```go
func (s *Source) EntityIDs(data []byte) ([]string, error)
```

The collector then mints a CROID for every identifier (cro_type = source
name, cro_value = entity id, system = `fulgora`) and records the
identifier → CROID mapping in the `entities` table. Downstream systems use
this to reference individual records and to build relationships — if you
skip this step, the dataset can still be ingested, but nothing downstream
can point at its individual records.

## 2. Register the source

Add one entry to the registry map in `internal/sources/sources.go` (plus the
import):

```go
"mysource": func() source.Source { return mysource.New() },
```

`fetch`/`status` with no source arguments then include it automatically.

## 3. Test

Add a test file in the package exercising `CheckLatest` and `Process` with
`httptest` or inline fixtures (see `ror_test.go`, `retractionwatch_test.go`),
then run `go test ./...` from `systems/fulgora`. Tests must not hit the real
upstream API.

## 4. Collect

With the CROID service running (`croid -addr :9090 -db croid.db` from
`systems/croid`):

```bash
cd systems/fulgora
./fulgora fetch -croid-url http://localhost:9090 -parquet-dir mysource/parquet mysource
./fulgora status mysource
```

One `fetch` run then produces, automatically:

- raw file at `<root>/mysource/initial_input/mysource-<version>_<timestamp>.<ext>`
- NDJSON output at `<root>/mysource/output/mysource-<version>.json`
- registry rows: `datasets` (with the dataset CROID) and the `latest` pointer
- consolidated Parquet next to the NDJSON, and `mysource/parquet/<croid>.parquet`
- dataset CROID (cro_type `dataset`, cro_value `mysource:<version>`) and, if
  `EntityIDSource` is implemented, one entity CROID per identifier in the
  `entities` table

Re-running is idempotent: a recorded `(source, version)` is skipped, and
entity CROIDs missing from an old version are backfilled.

## 5. What picks it up automatically

- **Discovery service:** `fulgora serve` exposes the new source through
  `GET /latest/mysource` and `GET /latest/mysource/history` with no changes.
- **Vulcanus:** the next fulgora ingest creates a `mysource` table in DuckDB
  holding the raw records (one JSON `record` column per row). Denormalized
  columns and matching are opt-in — see `systems/vulcanus/docs/adding-a-dataset.md`.