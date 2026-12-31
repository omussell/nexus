#!/usr/bin/env bash
#
# End-to-end integration test for the Crossref Research Nexus pipeline:
#
#   1. Build nauvis and croid from source.
#   2. Run nauvis to record the DOIs of the Crossref snapshot dataset.
#   3. For every recorded DOI, ask croid to mint (or look up) a CROID, storing
#      the result in the croid SQLite database via the same path the croid HTTP
#      server uses (POST /croid).
#   4. Confirm every DOI that nauvis recorded has a corresponding row in the
#      croid database.
#   5. Build pomus, start it, and smoke-check that its home page renders.
#
# Artifacts (built binaries and SQLite DBs) live under build/ and are ignored
# by git.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(dirname "$SCRIPT_DIR")"

NAUVIS_DIR="$REPO_ROOT/systems/nauvis"
NAUVIS_DATA_DIR="$NAUVIS_DIR/data"
CROID_DIR="$REPO_ROOT/systems/croid"
POMUS_DIR="$REPO_ROOT/systems/pomus"

WORK_DIR="$REPO_ROOT/build/integration"
SRC_DIR="$WORK_DIR/src"
NAU_DB="$WORK_DIR/nauvis.sqlite3"
CROID_DB="$WORK_DIR/croid.sqlite3"
NAUVIS_BIN="$WORK_DIR/nauvis"
CROID_BIN="$WORK_DIR/croid"
POMUS_BIN="$WORK_DIR/pomus"
POMUS_PORT=9091
POMUS_URL="http://localhost:${POMUS_PORT}"

POMUS_PID=""

# Reset the working directory.
rm -rf "$WORK_DIR"
mkdir -p "$SRC_DIR"

cleanup() {
  local exit_code=$?
  if [ -n "$POMUS_PID" ] && kill -0 "$POMUS_PID" 2>/dev/null; then
    kill "$POMUS_PID" 2>/dev/null || true
    wait "$POMUS_PID" 2>/dev/null || true
  fi
  rm -rf "$WORK_DIR"
  exit "$exit_code"
}
trap cleanup EXIT

echo "=== Integration Test: nauvis -> croid ==="

# --- Step 1: Build croid ---
echo "--- Building croid ---"
cd "$CROID_DIR"
go build -o "$CROID_BIN" .

# --- Step 2: Build nauvis ---
echo "--- Building nauvis ---"
cd "$NAUVIS_DIR"
go build -o "$NAUVIS_BIN" .

# --- Step 3: Copy one source file and record its DOIs with nauvis ---
echo "--- Copying one source file and running nauvis ---"
cp "$NAUVIS_DIR/data/0.json.gz" "$SRC_DIR/0.json.gz"
"$NAUVIS_BIN" -in "$SRC_DIR" -out "$WORK_DIR/out" -db "$NAU_DB"

# --- Step 4: Mint a Croid for every DOI nauvis recorded, via the croid CLI ---
echo "--- Minting Croids from recorded DOIs ---"
DOIS="$(sqlite3 "$NAU_DB" 'SELECT doi FROM nauvis ORDER BY doi;')"
NUM_DOIS="$(printf '%s\n' "$DOIS" | grep -c . || true)"

if [ "$NUM_DOIS" -eq 0 ]; then
  echo "❌ No DOIs found in the nauvis database; nothing to verify."
  exit 1
fi
echo "nauvis recorded $NUM_DOIS DOIs."

# Mint one croid per DOI, deduped against whatever is already in the croid DB.
while IFS= read -r doi; do
  [ -z "$doi" ] && continue
  "$CROID_BIN" --generate --input \
    "{\"cro_type\":\"DOI\",\"cro_value\":\"$doi\",\"system\":\"nauvis\"}" \
    --db "$CROID_DB" >/dev/null
done <<< "$DOIS"
echo "croid CLI processed $NUM_DOIS DOIs."

# --- Step 5: Verify each DOI has a Croid in the croid database ---
echo "--- Verifying Croids in the croid database ---"
EXPECTED=$NUM_DOIS
ACTUAL=$(sqlite3 "$CROID_DB" \
  "SELECT COUNT(*) FROM cro_ids WHERE cro_type='DOI';" 2>/dev/null || echo 0)

echo "Expected $EXPECTED DOI rows; found $ACTUAL in the croid database."
CROID_OK=0
if [ "$EXPECTED" -eq "$ACTUAL" ]; then
  echo "✅ Every DOI recorded by nauvis has a matching Croid in the croid database."
  CROID_OK=1
else
  echo "❌ Expected $EXPECTED DOI rows, found $ACTUAL."
fi

# --- Step 6: Build pomus and smoke-check its home page ---
echo "--- Building pomus and smoke-checking the home page ---"
cd "$POMUS_DIR"
go build -o "$POMUS_BIN" .
"$POMUS_BIN" -addr ":${POMUS_PORT}" &
POMUS_PID=$!

for i in $(seq 1 10); do
  if curl -sf "${POMUS_URL}/healthz" >/dev/null 2>&1; then
    break
  fi
  if [ "$i" -eq 10 ]; then
    echo "❌ pomus failed to start within 10 seconds."
    exit 1
  fi
  sleep 1
done

if curl -sf "${POMUS_URL}/" | grep -q "Pomus"; then
  echo "✅ pomus home page rendered."
else
  echo "❌ pomus home page did not render."
  exit 1
fi

kill "$POMUS_PID" 2>/dev/null || true
wait "$POMUS_PID" 2>/dev/null || true
POMUS_PID=""

# --- Final verdict ---
if [ "$CROID_OK" -eq 1 ]; then
  echo "✅ Integration test passed."
  exit 0
else
  echo "❌ Integration test failed."
  exit 1
fi
