# GLEBA 

Keeps track of statistics associated with data, like number of citations associated with a journal article

As data is processed we should create metrics about the data to make it easier to find patterns.

These statistics can also be used for billing purposes, for example, you may charge based on the amount of new data added per organization.

This statistics data "spoils" or becomes stale because it needs to be regularly updated and causes problems if the data is old.

## Running

Gleba reads the vulcanus DuckDB database (read-only) and records its statistics,
with the fingerprint of the database they were computed from, in its SQLite
registry:

```bash
go build -o gleba .
./gleba -duckdb ../vulcanus/vulcanus.duckdb -db gleba.db
```

Each run replaces the previous snapshot of a statistic. A statistic is stale
when the vulcanus database has changed since its last run. The `citations`
statistic counts the citation edges vulcanus's citation matching recorded
(`-match-citations`), so run that before computing citations:

```bash
./gleba -check -duckdb ../vulcanus/vulcanus.duckdb -db gleba.db
```

## HTTP service

With `-serve`, gleba runs an HTTP service over the registry instead of
computing, serving the citation statistic for one item by CROID:

```bash
./gleba -serve -addr :8091 -db gleba.db
```

| endpoint | response |
|---|---|
| `GET /stats/{croid}` | `{"croid", "doi", "cited_by"}` or 404 |
| `GET /healthz` | liveness probe |

| flag | default | meaning |
|------|---------|---------|
| `-duckdb` | `vulcanus.duckdb` | path to the vulcanus DuckDB database (read) |
| `-db` | `gleba.db` | path to the gleba SQLite registry |
| `-only` | `all` | which statistics to compute: citations, volume, retractions, ror-match, or all |
| `-check` | `false` | report which statistics are stale without computing |
| `-serve` | `false` | run the HTTP statistics service instead of computing |
| `-addr` | `:8091` (`GLEBA_ADDR`) | listen address for `-serve` |
