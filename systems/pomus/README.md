# Pomus

A frontend app for nicely displaying the data output from Aquilo and Nexus.

Minimal and server side rendered. HTML first. Styled with a small classless stylesheet in the spirit of Pico CSS (plain CSS, no framework). HTMX is vendored for handling API requests.

## Running

```sh
go build -o pomus
./pomus            # listens on :8092 (override with -addr or POMUS_ADDR)
```

The pages read the upstream services over HTTP at request time:

| flag | env | default | serves |
|---|---|---|---|
| `-aquilo` | `POMUS_AQUILO_URL` | `http://localhost:8080` | article metadata (`GET /croid/{croid}`), dataset metadata (`GET /dataset/{croid}`) |
| `-gleba` | `POMUS_GLEBA_URL` | `http://localhost:8091` | citation statistics (`GET /stats/{croid}`), member participation reports (`GET /members`, `GET /members/{id}`) |
| `-nexus` | `POMUS_NEXUS_URL` | `http://localhost:8080` | relationships (`GET /croid/{croid}`) |
| `-croid` | `POMUS_CROID_URL` | `http://localhost:9090` | identifier resolution (`GET /identity/{cro_type}/{system}/{cro_value}`) |

Point the flags at wherever the services actually listen (aquilo and nexus
both default to `:8080`, so at least one must be overridden when both run).
A CROID names one entity: an article when aquilo holds a nauvis record,
otherwise a fulgora dataset when its registry knows it. On the article page
each section degrades on its own: an unreachable service shows an
`unavailable` notice, a 404 shows a `not found`/`no statistic`/`none`
notice, and the rest of the page still renders.

Pages:

- `GET /` — lookup home
- `GET /lookup` — resolve an identifier to its CROID and redirect (`?type=doi|ror|member|retraction`, `?id=`); croid mints every identity
- `GET /croid/{croid}` — article page: metadata (aquilo), statistics (gleba), relationships (nexus); or, when the CROID is a fulgora dataset, a dataset page: registry metadata (aquilo ← fulgora), relationships (nexus)
- `GET /members` — participation member search (`?q=`, `?limit=`): member ids, names, record counts (gleba)
- `GET /members/{id}` — one member's participation report, Crossref participation-report style (`?period=`, `?type=`): date and work-type filters, and one percentage per relevant key metadata element (gleba)
- `GET /healthz` — liveness probe