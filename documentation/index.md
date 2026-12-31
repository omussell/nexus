# NEXUS

NEXUS is a prototype pipeline that links metadata from journals, articles,
books, and people. It downloads Crossref and external research datasets,
standardizes them, mints stable identifiers, ingests everything into a
columnar store, and derives funding and retraction relationships between
items.

## Pipeline

```
nauvis (Crossref snapshots) ─┐
                             ├─▶ vulcanus (DuckDB ingest + ROR/retraction matching) ─▶ nexus (relationships) ─▶ aquilo (HTTP API) ─┐
fulgora (ROR, Retraction Watch, member roster) ─┘           vulcanus ─▶ gleba (stats, participation) ──────────────────────────────┴─▶ pomus (HTML UI)
```

CROID ([croid](https://omussell.github.io/nexus/systems/croid/)) mints the stable identifiers used across
the pipeline; [pid](https://omussell.github.io/nexus/systems/pid/) is the shared DOI-handling library every
system builds on.

## Systems

| System | Purpose |
|---|---|
| [NAUVIS](https://omussell.github.io/nexus/systems/nauvis/) | Decompresses Crossref `.json.gz` snapshots into SQLite-indexed JSON; mints CROIDs and Parquet exports |
| [FULGORA](https://omussell.github.io/nexus/systems/fulgora/) | Downloads and standardizes external datasets (ROR, Retraction Watch, Crossref member roster) with version tracking |
| [CROID](https://omussell.github.io/nexus/systems/croid/) | HTTP service minting and serving URL-safe CROID strings |
| [VULCANUS](https://omussell.github.io/nexus/systems/vulcanus/) | Ingests nauvis + fulgora data into DuckDB; runs funder and retraction matching |
| [NEXUS](https://omussell.github.io/nexus/systems/nexus/) | Generates relationship metadata (funding links, retractions) from the processed data |
| [AQUILO](https://omussell.github.io/nexus/systems/aquilo/) | JSON HTTP API serving nauvis records and relationships |
| [GLEBA](https://omussell.github.io/nexus/systems/gleba/) | Data statistics and metrics: citation counts, member participation reports |
| [POMUS](https://omussell.github.io/nexus/systems/pomus/) | HTML UI for browsing the processed data |
| [PID](https://omussell.github.io/nexus/systems/pid/) | Shared DOI normalization/extraction library used by all systems |