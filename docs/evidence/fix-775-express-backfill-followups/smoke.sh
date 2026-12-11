#!/usr/bin/env bash
# smoke:e2e for #775 follow-ups (extends the #769 smoke) - runs ONLY against nanobrain_test on :3199 (config.test.yml).
set -u
cd "$(git rev-parse --show-toplevel)"
export GOFLAGS=-buildvcs=false
export NANO_BRAIN_DATABASE_URL="postgres://nanobrain:nanobrain@localhost:5432/nanobrain_test?sslmode=disable"
export NANO_BRAIN_FLOW_ENABLED=true
export NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1
export NANO_BRAIN_SERVER_PORT=${SMOKE_PORT:-3199}
export NANO_BRAIN_SERVER_HOST=127.0.0.1
PORT=${SMOKE_PORT:-3199}
BASE="http://localhost:$PORT"
WS_DIR="$(mktemp -d)/express-mounts-fixture"
fail=0

CGO_ENABLED=0 go build -o bin/nano-brain ./cmd/nano-brain || exit 1

mkdir -p "$WS_DIR/api/routes" "$WS_DIR/web/network"
cat > "$WS_DIR/api/package.json" <<'EOF'
{ "name": "fixture-api", "dependencies": { "express": "^4.18.0" } }
EOF
cat > "$WS_DIR/api/app.js" <<'EOF'
import express from 'express';
import itemsRouter from './routes/items';
import usersRouter from './routes/users';
const app = express();
app.use('/api/v1/items', itemsRouter);
app.use('/api/v1/users', usersRouter);
EOF
cat > "$WS_DIR/api/routes/items.js" <<'EOF'
import express from 'express';
const router = express.Router();
function getItemsData(req, res) { res.json([]); }
function getItem(req, res) { res.json({}); }
router.get('/data', getItemsData);
router.get('/:id', getItem);
export default router;
EOF
cat > "$WS_DIR/api/routes/users.js" <<'EOF'
import express from 'express';
const router = express.Router();
function getUserData(req, res) { res.json([]); }
router.get('/data', getUserData);
export default router;
EOF
cat > "$WS_DIR/web/network/items.js" <<'EOF'
import axios from 'axios';
export function getItems() { return axios.get('/api/v1/items/data'); }
export function getItem(id) { return axios.get(`/api/v1/items/${id}?expand=1`); }
EOF

./bin/nano-brain --config config.test.yml serve --unsafe-no-auth > /tmp/nb-775-smoke-server.log 2>&1 &
SERVER_PID=$!
echo $SERVER_PID > /tmp/nb-775-smoke.pid
trap 'kill $SERVER_PID 2>/dev/null' EXIT
for i in $(seq 1 60); do curl -sf "$BASE/api/status" >/dev/null && break; sleep 1; done
echo "== server up on :$PORT (pid $SERVER_PID)"

INIT=$(curl -s -X POST "$BASE/api/v1/init" -H 'Content-Type: application/json' -d "{\"root_path\":\"$WS_DIR\"}")
echo "== init: $INIT"
WS=$(echo "$INIT" | jq -r '.workspace_hash // .hash // .workspace.hash // empty')
[ -n "$WS" ] || { echo "no workspace hash"; exit 1; }

flow() { curl -s -X POST "$BASE/api/v1/graph/flow" -H 'Content-Type: application/json' -d "{\"workspace\":\"$WS\",\"entry\":\"$1\",\"max_depth\":4,\"format\":\"json\"}"; }
impact() { curl -s -X POST "$BASE/api/v1/graph/impact" -H 'Content-Type: application/json' -d "{\"workspace\":\"$WS\",\"node\":\"$1\",\"max_depth\":3}"; }
check() { if [ "$2" = "$3" ]; then echo "PASS  $1"; else echo "FAIL  $1 (got: $2, want: $3)"; fail=1; fi; }

echo "== waiting for the watcher to index"
for i in $(seq 1 60); do
  F=$(flow "GET /api/v1/items/data")
  [ "$(echo "$F" | jq -r '.found')" = "true" ] && break
  sleep 1
done

echo "== 1. distinct routes, own handler only"
F1=$(flow "GET /api/v1/items/data"); echo "$F1" | jq -c '{entry, handlers: [.nodes[]|select(.role=="handler")|.id]}'
check "items/data handler" "$(echo "$F1" | jq -r '[.nodes[]|select(.role=="handler")|.id]|join(",")')" "api/routes/items.js::getItemsData"
F2=$(flow "GET /api/v1/users/data"); echo "$F2" | jq -c '{entry, handlers: [.nodes[]|select(.role=="handler")|.id]}'
check "users/data handler" "$(echo "$F2" | jq -r '[.nodes[]|select(.role=="handler")|.id]|join(",")')" "api/routes/users.js::getUserData"

echo "== 2. memory_impact on the handler lists the frontend caller (static URL)"
I1=$(impact "api/routes/items.js::getItemsData"); echo "$I1" | jq -c '.impacted'
check "static caller in impact" "$(echo "$I1" | jq -r '[.impacted[]|select(.node|startswith("web/network/items.js::getItems"))]|length>0')" "true"

echo "== 2b. memory_impact on the handler file"
I3=$(impact "api/routes/items.js"); echo "$I3" | jq -c '.impacted'
check "file-level impact lists callers" "$(echo "$I3" | jq -r '[.impacted[]|select(.node|startswith("web/network/items.js::getItem"))]|length>=2')" "true"

echo "== 3. :id route matches the template-string caller"
I2=$(impact "api/routes/items.js::getItem"); echo "$I2" | jq -c '.impacted'
check "template caller in impact" "$(echo "$I2" | jq -r '[.impacted[]|select(.node|startswith("web/network/items.js::getItem"))]|length>0')" "true"

echo "== 4. flow from the caller continues into the handler"
F3=$(flow "web/network/items.js::getItems"); echo "$F3" | jq -c '{entry, nodes: [.nodes[]|{id,role}], edges: [.edges[]|{from,to,kind}]}'
check "caller flow reaches handler" "$(echo "$F3" | jq -r '[.nodes[]|select(.role=="handler")|.id]|join(",")')" "api/routes/items.js::getItemsData"

echo "== 5. router-local key still resolves (alias kept)"
F4=$(flow "GET /data"); echo "$F4" | jq -c '{found, handlers: [.nodes[]|select(.role=="handler")|.id]}'
check "legacy key found" "$(echo "$F4" | jq -r '.found')" "true"

echo "== 6. endpoint listing hides aliased router-local keys, keeps full mounted keys"
echo "+ curl -s -i '$BASE/api/v1/graph/flow/endpoints?workspace=$WS'"
curl -s -i "$BASE/api/v1/graph/flow/endpoints?workspace=$WS" | tr -d '\r' | sed -n '1p;/^{/p'
EP=$(curl -s "$BASE/api/v1/graph/flow/endpoints?workspace=$WS")
check "full mounted keys listed" "$(echo "$EP" | jq -r '[.endpoints[].source] | (index("GET /api/v1/items/data") != null and index("GET /api/v1/items/:id") != null and index("GET /api/v1/users/data") != null)')" "true"
check "aliased router-local keys gone" "$(echo "$EP" | jq -r '[.endpoints[].source | select(. == "GET /data" or . == "GET /:id")] | length')" "0"

echo "== result: $([ $fail = 0 ] && echo ALL PASS || echo FAILURES)"
exit $fail
