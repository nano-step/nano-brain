#!/usr/bin/env bash
# smoke:e2e for #782 - runs ONLY against nanobrain_test on :3199 (config.test.yml).
set -u
cd "$(git rev-parse --show-toplevel)"
export GOFLAGS=-buildvcs=false
export NANO_BRAIN_DATABASE_URL="postgres://nanobrain:nanobrain@localhost:5432/nanobrain_test?sslmode=disable"
# DATABASE_URL overrides the config file, so pin it to the test database too.
export DATABASE_URL="$NANO_BRAIN_DATABASE_URL"
export NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1
export NANO_BRAIN_SERVER_PORT=3199
export NANO_BRAIN_SERVER_HOST=127.0.0.1
BASE="http://localhost:3199"
PG=${PG_CONTAINER:-nanobrain-pg}
WS_DIR="$(mktemp -d)/express-app"
LOG="$(mktemp)"
fail=0

CGO_ENABLED=0 go build -o bin/nano-brain ./cmd/nano-brain || exit 1

mkdir -p "$WS_DIR/api/routes"
cat > "$WS_DIR/api/package.json" <<'EOF'
{ "name": "express-app", "dependencies": { "express": "^4.18.0" } }
EOF
cat > "$WS_DIR/api/app.js" <<'EOF'
import express from 'express';
import itemsRouter from './routes/items';
const app = express();
app.use('/api/v1/items', itemsRouter);
EOF
cat > "$WS_DIR/api/routes/items.js" <<'EOF'
import express from 'express';
const router = express.Router();
function getItemsData(req, res) { res.json([]); }
router.get('/data', getItemsData);
export default router;
EOF

./bin/nano-brain --config config.test.yml serve --unsafe-no-auth > "$LOG" 2>&1 &
SERVER_PID=$!
trap 'kill $SERVER_PID 2>/dev/null' EXIT
for i in $(seq 1 60); do curl -sf "$BASE/api/status" >/dev/null && break; sleep 1; done
echo "== server up on :3199 (pid $SERVER_PID)"

INIT=$(curl -s -X POST "$BASE/api/v1/init" -H 'Content-Type: application/json' -d "{\"root_path\":\"$WS_DIR\"}")
WS=$(echo "$INIT" | jq -r '.workspace_hash // .hash // .workspace.hash // empty')
[ -n "$WS" ] || { echo "no workspace hash: $INIT"; exit 1; }

counts() {
  docker exec "$PG" psql -U nanobrain -d nanobrain_test -tA -F' ' -c "SELECT
    (SELECT count(*) FROM documents WHERE workspace_hash = '$WS'),
    (SELECT count(*) FROM chunks WHERE workspace_hash = '$WS'),
    (SELECT count(*) FROM graph_edge_views WHERE workspace_hash = '$WS'),
    (SELECT count(*) FROM function_flowcharts WHERE workspace_hash = '$WS')"
}
endpoints() { curl -s "$BASE/api/v1/graph/flow/endpoints?workspace=$WS" | jq -c '[.endpoints[].source]'; }
# Waits until the counts stop changing (two equal reads 2s apart) and prints them.
settle() { local prev="" cur; for i in $(seq 1 30); do cur=$(counts); [ "$cur" = "$prev" ] && [ "${cur%% *}" != "0" ] && break; prev=$cur; sleep 2; done; echo "$cur"; }

echo "== 1. indexed (documents chunks graph_edges flowcharts)"
BEFORE=$(settle); echo "counts: $BEFORE"; echo "endpoints: $(endpoints)"
[ "$(echo "$BEFORE" | cut -d' ' -f3)" -gt 0 ] || { echo "FAIL no graph rows"; fail=1; }

psqlq() { docker exec "$PG" psql -U nanobrain -d nanobrain_test -tA -F' ' -c "$1"; }
OLD_IDS=$(psqlq "SELECT string_agg(quote_literal(id::text), ',') FROM documents WHERE workspace_hash = '$WS'")
T0=$(psqlq "SELECT now()")

echo "== 2. reset"
echo "+ curl -s -i -X POST $BASE/api/v1/reset-workspace -H 'Content-Type: application/json' -d '{\"workspace\":\"<workspace hash>\"}'"
curl -s -i -X POST "$BASE/api/v1/reset-workspace" -H 'Content-Type: application/json' -d "{\"workspace\":\"$WS\"}" | tr -d '\r' | sed -n '1p;/^{/p' | sed "s/$WS/<workspace hash>/g"
AFTER=$(counts); echo "counts right after the reset (the re-index has already started): $AFTER"

echo "== 3. no restart, no file touched: the watcher re-indexes the unchanged files"
AGAIN=$(settle); echo "counts: $AGAIN"; echo "endpoints: $(endpoints)"
grep -c "workspace reset" "$LOG" | sed 's/^/reset log lines: /'
# The reset nudges the watcher at once, so the re-index races any count taken
# right after the reset. Row identity proves the wipe instead: no document id
# and no edge or flowchart created before the reset may survive it.
SURV=$(psqlq "SELECT
  (SELECT count(*) FROM documents WHERE id::text IN ($OLD_IDS)),
  (SELECT count(*) FROM graph_edges WHERE workspace_id = resolve_workspace_short_id('$WS') AND created_at < '$T0'),
  (SELECT count(*) FROM function_flowcharts WHERE workspace_hash = '$WS' AND created_at < '$T0')")
echo "pre-reset rows surviving (documents graph_edges flowcharts): $SURV"
[ "$SURV" = "0 0 0" ] && echo "PASS every pre-reset document, edge and flowchart was deleted and re-created" || { echo "FAIL pre-reset rows survived: $SURV"; fail=1; }

[ "$(echo "$BEFORE" | cut -d' ' -f1-3)" = "$(echo "$AGAIN" | cut -d' ' -f1-3)" ] && echo "PASS documents, chunks and graph edges back to the original counts" || { echo "FAIL counts $AGAIN, want $BEFORE"; fail=1; }
grep -iE '"level":"(error|fatal)"|panic' "$LOG" | head -5
echo "== result: $([ $fail = 0 ] && echo ALL PASS || echo FAILURES)"
exit $fail
