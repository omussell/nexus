#!/usr/bin/env bash
#
# Run the full Crossref Research Nexus pipeline from scratch.
#
#   1. Clean existing artifacts (SQLite DBs, output dirs, DuckDB, Parquet dirs)
#   2. Build nauvis, croid, fulgora, vulcanus, aquilo, nexus, pomus from source
#   3. Start croid as an HTTP server
#   4. Run nauvis to decompress Crossref snapshots, mint CROIDs, and record DOIs
#   5. Run fulgora fetch per-source (ror, retractionwatch)
#   6. Run vulcanus to ingest nauvis + fulgora data and run ROR/retraction
#      matching
#   7. Run aquilo status to show record counts from vulcanus DuckDB and nexus SQLite
#   8. Run nexus init + fetch to load relationship metadata (reads from
#      vulcanus DuckDB and fulgora SQLite)
#   9. Start pomus and smoke-check its home page, then shut it down
#   10. Shut down croid
#
# Every step fails fast: any non-zero exit aborts the script immediately and
# kills the background croid and pomus processes.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(dirname "$SCRIPT_DIR")"

NAUVIS_DIR="$REPO_ROOT/systems/nauvis"
CROID_DIR="$REPO_ROOT/systems/croid"
FULGORA_DIR="$REPO_ROOT/systems/fulgora"
VULCANUS_DIR="$REPO_ROOT/systems/vulcanus"
AQUILO_DIR="$REPO_ROOT/systems/aquilo"
NEXUS_DIR="$REPO_ROOT/systems/nexus"
POMUS_DIR="$REPO_ROOT/systems/pomus"

CROID_PORT=9090
CROID_URL="http://localhost:${CROID_PORT}"
POMUS_PORT=9092
POMUS_URL="http://localhost:${POMUS_PORT}"

CROID_PID=""
POMUS_PID=""

cleanup() {
  for pid in "$CROID_PID" "$POMUS_PID"; do
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
  done
}
trap cleanup EXIT

###############################################################################
# 1. Clean existing artifacts
###############################################################################
echo "=== Cleaning existing artifacts ==="

rm -f "$NAUVIS_DIR/nauvis.db"
rm -rf "$NAUVIS_DIR/out" "$NAUVIS_DIR/parquet"
rm -f "$CROID_DIR/croid.db"
rm -f "$FULGORA_DIR/fulgora.db"
rm -f "$NEXUS_DIR/nexus.db"
rm -rf "$FULGORA_DIR/ror/output" "$FULGORA_DIR/retractionwatch/output"
rm -f "$VULCANUS_DIR/vulcanus.duckdb"

echo "=== Cleaning complete ==="

###############################################################################
# 2. Build binaries
###############################################################################
echo ""
echo "=== Building nauvis ==="
cd "$NAUVIS_DIR" && go build -o nauvis .

echo ""
echo "=== Building croid ==="
cd "$CROID_DIR" && go build -o croid .

echo ""
echo "=== Building fulgora ==="
cd "$FULGORA_DIR" && go build -o fulgora .

echo ""
echo "=== Building vulcanus ==="
cd "$VULCANUS_DIR" && go build -o vulcanus .

echo ""
echo "=== Building aquilo ==="
cd "$AQUILO_DIR" && go build -o aquilo .

echo ""
echo "=== Building nexus ==="
cd "$NEXUS_DIR" && go build -o nexus .

echo ""
echo "=== Building pomus ==="
cd "$POMUS_DIR" && go build -o pomus .

echo "=== Build complete ==="

###############################################################################
# 3. Start croid (background)
###############################################################################
echo ""
echo "=== Step 1/8: croid (HTTP server on port $CROID_PORT) ==="
cd "$CROID_DIR" && ./croid -addr ":${CROID_PORT}" -db croid.db &
CROID_PID=$!

for i in $(seq 1 10); do
  if curl -sf "${CROID_URL}/healthz" >/dev/null 2>&1; then
    echo "croid is ready (pid $CROID_PID)"
    break
  fi
  if [ "$i" -eq 10 ]; then
    echo "ERROR: croid failed to start within 10 seconds" >&2
    exit 1
  fi
  sleep 1
done

###############################################################################
# 4. Run nauvis: decompress + mint CROIDs + record DOIs
###############################################################################
echo ""
echo "=== Step 2/8: nauvis (decompress + record DOIs) ==="
cd "$NAUVIS_DIR" && ./nauvis \
  -in data -out out -db nauvis.db \
  -croid-url "$CROID_URL" \
  -parquet-dir parquet/

###############################################################################
# 5. Run fulgora fetch per-source
###############################################################################
echo ""
echo "=== Step 3/8: fulgora fetch (per-source) ==="
cd "$FULGORA_DIR"

echo "--- fulgora fetch ror ---"
./fulgora fetch -croid-url "$CROID_URL" -parquet-dir ror/parquet ror

echo "--- fulgora fetch retractionwatch ---"
./fulgora fetch -croid-url "$CROID_URL" -parquet-dir retractionwatch/parquet retractionwatch

echo "=== Fulgora fetch complete ==="

###############################################################################
# 6. Run vulcanus: ingest + matching
###############################################################################
echo ""
echo "=== Step 4/8: vulcanus (ingest + matching) ==="
cd "$VULCANUS_DIR" && ./vulcanus \
  -nauvis-db "$NAUVIS_DIR/nauvis.db" \
  -nauvis-dir "$NAUVIS_DIR/out" \
  -fulgora-db "$FULGORA_DIR/fulgora.db" \
  -fulgora-dir "$FULGORA_DIR" \
  -match-ror \
  -match-retractions \
  -match-members

###############################################################################
# 7. Run nexus: init
###############################################################################
echo ""
echo "=== Step 5/8: nexus init (create DB) ==="
cd "$NEXUS_DIR" && ./nexus init -db nexus.db

###############################################################################
# 8. Run nexus: fetch
###############################################################################
echo ""
echo "=== Step 6/8: nexus fetch (provenance + relationships) ==="
cd "$NEXUS_DIR" && ./nexus fetch \
  -db nexus.db \
  -vulcanus "$VULCANUS_DIR/vulcanus.duckdb" \
  -fulgora "$FULGORA_DIR/fulgora.db"

###############################################################################
# 9. Run aquilo: show record counts
###############################################################################
echo ""
echo "=== Step 7/8: aquilo status (nauvis + relationship counts) ==="
cd "$AQUILO_DIR" && ./aquilo status \
  -duckdb "$VULCANUS_DIR/vulcanus.duckdb" \
  -nexusdb "$NEXUS_DIR/nexus.db"

###############################################################################
# 10. Run pomus: start, smoke-check the home page, shut down
###############################################################################
echo ""
echo "=== Step 8/8: pomus (home page smoke check on port $POMUS_PORT) ==="
cd "$POMUS_DIR"
./pomus -addr ":${POMUS_PORT}" -croid "$CROID_URL" &
POMUS_PID=$!

for i in $(seq 1 10); do
  if curl -sf "${POMUS_URL}/healthz" >/dev/null 2>&1; then
    echo "pomus is ready (pid $POMUS_PID)"
    break
  fi
  if [ "$i" -eq 10 ]; then
    echo "ERROR: pomus failed to start within 10 seconds" >&2
    exit 1
  fi
  sleep 1
done

if curl -sf "${POMUS_URL}/" | grep -q "Pomus"; then
  echo "pomus home page rendered."
else
  echo "ERROR: pomus home page did not render" >&2
  exit 1
fi

kill "$POMUS_PID" 2>/dev/null || true
wait "$POMUS_PID" 2>/dev/null || true
POMUS_PID=""

echo ""
echo "=== Pipeline complete ==="
