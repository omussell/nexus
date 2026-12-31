# Adding a New Dataset

This page covers what Aquilo needs when a new Fulgora dataset reaches the end
of the pipeline. Aquilo keeps no data of its own: it reads the vulcanus
DuckDB (nauvis records, enrichment tables), the nexus SQLite (relationship
triples) and the fulgora SQLite (dataset registry, entity registry), so most
of the work is already done by the time data arrives. Collection is covered by
`systems/fulgora/docs/adding-a-dataset.md`; ingest and matching by
`systems/vulcanus/docs/adding-a-dataset.md`.

## What works with no code change

- `GET /dataset/{croid}` — `FulgoraQuery.ByCroid` reads the `datasets` table
  generically: any source Fulgora recorded is served (source, version,
  collected_at, input/output paths).
- `GET /entity/{croid}` — `FulgoraQuery.EntityByCroid` reads the `entities`
  table generically: any entity CROID Fulgora minted resolves to its source
  and entity ID.
- `GET /relationships/{croid}` and `?full=true` — relationship entries come
  straight from nexus; a new relationship *type* appears in responses
  automatically (the string is passed through, not enumerated).

## 1. Entity enrichment (optional)

`Store.EntityByCroid` (`internal/store/store.go`) switches on the entity's
source to attach display fields: `ror` entities get name/country/status from
the vulcanus `ror` table, `member_info` entities get the member's primary
name from `member_info`. A new source without a case simply returns
un-enriched (`name`, `country`, `status` empty).

To enrich a new source:

1. Add a `case "<source>":` to the switch, reading the vulcanus table.
2. If the vulcanus client (`systems/vulcanus/client/client.go`) has no method
   for the lookup yet, add one following the `RORByID` / `MemberByID`
   pattern: a typed struct, a `SELECT` over the denormalized columns, and a
   test in `client_test.go`. Expose it through `NauvisQuery` in
   `internal/store/store.go` the way `RorOrg`/`Member` do.

## 2. Reciprocal relationship pairs (optional)

Nexus stores two-sided relationships as two directed edges. When listing one
CROID, Aquilo drops the incoming phrasing of a pair so each fact appears once
(`reciprocalRelationship` in `internal/store/store.go`). If the new dataset
produces a two-sided relationship kind (like `funds`/`is-funded-by`), add
both directions to that map; one-directional kinds (like `ror_affiliation`)
need nothing.

## 3. A first-class endpoint (optional)

If the dataset deserves its own resource beyond `/dataset` and `/entity`
(e.g. a search or listing endpoint), follow the existing shape:

1. Query method in `internal/store/` (a `*Query` struct over the relevant
   database, opened in `NewStore`).
2. Handler + route in `internal/server/server.go`
   (`mux.HandleFunc("GET /...", srv.handleX)`), JSON in, `404` on
   `sql.ErrNoRows`, `500` with a logged detail otherwise.
3. Update the endpoint list in the `Server` doc comment and `printUsage` in
   `main.go`.

## 4. Verify

```bash
cd systems/aquilo
go build -o aquilo .
./aquilo status -duckdb ../vulcanus/vulcanus.duckdb -nexusdb ../nexus/nexus.db -fulgoradb ../fulgora/fulgora.db

./aquilo serve -duckdb ../vulcanus/vulcanus.duckdb -nexusdb ../nexus/nexus.db -fulgoradb ../fulgora/fulgora.db &
curl -s localhost:8080/dataset/<dataset-croid>    # the new source's registry row
curl -s localhost:8080/entity/<entity-croid>      # an entity of the new source
curl -s localhost:8080/croid/<work-croid>?full=true  # relationships of an enriched work
```

Pomus (the HTML UI) renders relationship types as nexus emits them, so new
types show up without changes; only add pomus wiring if the dataset needs a
dedicated page.