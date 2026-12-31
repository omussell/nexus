# CROID

The CROID (Crossref Research Object ID) system provides unique, URL-safe identifiers for research objects to track metadata across different systems.

## Overview

A CROID acts as an identifier separate from others like DOIs or ORCIDs, allowing tracking of research objects regardless of metadata changes or missing standards.

## API Reference

### Create CROID
**POST** `/croid`

Links an object's identity (via `cro_type`, `cro_value`, `system`) to a CROID.

**Request Body:**
```json
{
  "cro_type": "DOI",
  "cro_value": "10.5555/12345678",
  "system": "nauvis"
}
```

**Responses:**
- `201 Created`: New CROID minted.
- `200 OK`: Existing CROID found (Idempotent).
- `400 Bad Request`: Missing or invalid parameters.

### Retrieve Metadata
**GET** `/croid/{croid}`

Fetches the metadata associated with a specific CROID.

**Response Body:**
```json
{
  "cro_type": "DOI",
  "cro_value": "10.5555/12345678",
  "system": "nauvis",
  "croid": "aaaaa12345_aaaaa12345-aaaaa12345",
  "created_at": "2026-05-28T19:04:17Z"
}
```

**Responses:**
- `200 OK`: Success.
- `404 Not Found`: CROID does not exist.

### Resolve an Identity
**GET** `/identity/{cro_type}/{system}/{cro_value}`

Looks up the CROID already minted for an identity, without minting a new one. This is the read-only half of `POST /croid`: callers that already know an object's identity (a DOI, a ROR URL, a member id, …) can resolve it to its CROID here instead of minting. `cro_value` is percent-encoded when it contains `/` (DOIs, ROR URLs); the response body is identical to `GET /croid/{croid}`.

**Responses:**
- `200 OK`: Identity has a CROID.
- `404 Not Found`: No CROID was ever minted for this identity.

## Implementation Details

- **Language:** Go 1.27
- **Database:** SQLite (using `modernc.org/sqlite`: a pure-Go, CGO-free driver).
- **Querying:** `sqlc` generates type-safe database access logic.
- **Concurrency:** The service is idempotent; concurrent creation requests for the same identity safely return the single existing CROID.

## Client Usage

Other systems mint CROIDs by importing the shared HTTP client package:

```go
import "github.com/nexus/croid/client"

// The system name is sent with every mint request.
c := client.New("http://localhost:8080", "nauvis")

// Mint normalises the DOI (via github.com/nexus/pid) and mints with type "DOI".
croid, err := c.Mint(ctx, "10.1/paper")

// MintWith mints any type/value pair, e.g. Fulgora's datasets.
croid, err = c.MintWith(ctx, "dataset", "ror:1.63")
```

The client is used by both Nauvis and Fulgora, providing a uniform HTTP
interface to the CROID service; minting the same identity twice returns the
same CROID.

## Quick Start
To run the service:
```bash
go run main.go --addr :8080 --db croid.db
```

To test via HTTP:
```bash
curl -X POST -H "Content-Type: application/json" -d '{"cro_type":"DOI","cro_value":"10.5555/example","system":"nauvis"}' http://localhost:8080/croid
```

### CLI: Generate a CROID from the command line
The CLI can mint a CROID without starting the HTTP server, using the `--generate` flag. It runs the exact same code path as `POST /croid` (same SQLite setup, schema, and `store.Create`), so it mints, dedupes, and validates identically:

```bash
go run . --generate --db croid.db
```

With a JSON identity input, the CLI resolves or mints a CROID for that identity (deduplicating against whatever already lives in `--db`):

```bash
go run . --generate --db croid.db --input '{"cro_type":"DOI","cro_value":"10.5555/example","system":"nauvis"}'
```

The output matches the `POST /croid` response body:

```json
{
  "cro_type": "DOI",
  "cro_value": "10.5555/example",
  "system": "nauvis",
  "croid": "aaaaa12345_aaaaa12345-aaaaa12345",
  "created_at": "2026-09-17T20:11:10Z"
}
```

Re-running the command for the same identity returns the same CROID (`"created_at"` unchanged) rather than minting a new one. If `--input` omits a required field (`cro_type`, `cro_value`, or `system`) the command exits non-zero with an error, mirroring the `400 Bad Request` the HTTP endpoint returns.