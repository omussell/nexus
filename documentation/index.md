# NEXUS

NEXUS is a prototype pipeline that links metadata from journals, articles,
books, and people. It downloads Crossref and external research datasets,
standardizes them, mints stable identifiers, ingests everything into a
columnar store, and derives funding and retraction relationships between
items.

## Pipeline

```
nauvis (Crossref snapshots) ─┐
                             ├─▶ vulcanus (DuckDB ingest + ROR/retraction matching) ─▶ nexus (relationships) ─▶ aquilo (HTTP API)
fulgora (ROR, Retraction Watch) ─┘
```

CROID ([croid](./systems/croid/)) mints the stable identifiers used across
the pipeline; [pid](./systems/pid/) is the shared DOI-handling library every
system builds on.

## Systems

| System | Purpose |
|---|---|
| [NAUVIS](./systems/nauvis/) | Decompresses Crossref `.json.gz` snapshots into SQLite-indexed JSON; mints CROIDs and Parquet exports |
| [FULGORA](./systems/fulgora/) | Downloads and standardizes external datasets (ROR, Retraction Watch) with version tracking |
| [CROID](./systems/croid/) | HTTP service minting and serving URL-safe CROID strings |
| [VULCANUS](./systems/vulcanus/) | Ingests nauvis + fulgora data into DuckDB; runs funder and retraction matching |
| [NEXUS](./systems/nexus/) | Generates relationship metadata (funding links, retractions) from the processed data |
| [AQUILO](./systems/aquilo/) | JSON HTTP API serving nauvis records and relationships |
| [GLEBA](./systems/gleba/) | Planned: data statistics and metrics (citation counts, patterns) |
| [POMUS](./systems/pomus/) | Planned: HTML UI for browsing the processed data |
| [PID](./systems/pid/) | Shared DOI normalization/extraction library used by all systems |