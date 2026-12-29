# AQUILO

The Aquilo system provides the final API and data delivery layer for the Nexus pipeline, serving the processed and enriched data in a usable format.

## Overview

Once all data processing and enrichment steps are complete, Aquilo exposes the final dataset through an API. It keeps no copy of the data itself: nauvis records are read directly from the vulcanus DuckDB database and relationship triples are read directly from the nexus SQLite database. This allows external organizations to access the high-quality JSON data produced by the pipeline.

## Key Functionalities

* **Data API:** Serves nauvis records and relationship metadata as JSON over HTTP.
* **In-place reads:** Records come from the vulcanus DuckDB database; relationships come from the nexus SQLite database — no separate datastore to maintain.
* **Service Delivery:** Acts as the primary entry point for consumers of the Nexus data ecosystem.

## Commands

```
aquilo serve   [-duckdb vulcanus.duckdb] [-nexusdb nexus.db] [-listen localhost:8080]
aquilo status  [-duckdb vulcanus.duckdb] [-nexusdb nexus.db]
```

`status` prints how many nauvis records and relationships are available. Relative paths are resolved from the working directory.

## HTTP API

Started with `aquilo serve`. All responses are JSON.

* `GET /croid/{croid}` — the nauvis record for a CROID:

  ```json
  {
    "croid": "...",
    "doi": "10.5555/example",
    "record": { "...": "the full Crossref work JSON" },
    "funder_names": ["..."],
    "affiliation_names": ["..."]
  }
  ```

  Returns `404` if the CROID is unknown. With `?full=true`, the response also carries a `relationships` array of nexus triples for that CROID; a failing relationship lookup is non-fatal, so the record is still returned without it.

* `GET /relationships/{croid}` — every relationship entry the CROID participates in:

  ```json
  [
    {
      "croid": "...",
      "relationship": "is-funded-by",
      "related_croid": "...",
      "created_at": "..."
    }
  ]
  ```

* `GET /healthz` — liveness probe reporting the nauvis record and relationship counts.