# smoke:e2e evidence: #775 Express backfill follow-ups

Server: `NANO_BRAIN_ALLOW_DUPLICATE_SERVER=1 NANO_BRAIN_SERVER_PORT=3198 (3199 was held by another worker; same nanobrain_test DB) ./bin/nano-brain --config config.test.yml serve --unsafe-no-auth` against `nanobrain_test`. Never :3100 or `nanobrain_dev`.
Fixture: the #769 Express workspace (items and users routers mounted under /api/v1). Full raw output: `fix-775-express-backfill-followups/smoke.log`. The unchanged #769 smoke also passes: `fix-775-express-backfill-followups/smoke-769-rerun.log`.

## Endpoint listing after the change

```
curl -s -i 'http://localhost:3199/api/v1/graph/flow/endpoints?workspace=<fixture workspace hash>'
HTTP/1.1 200 OK
{"endpoints":[{"source":"GET /api/v1/items/data","target":"api/routes/items.js::getItemsData"},{"source":"GET /api/v1/items/:id","target":"api/routes/items.js::getItem"},{"source":"GET /api/v1/users/data","target":"api/routes/users.js::getUserData"},{"source":"USE /api/v1/items","target":"itemsRouter"},{"source":"USE /api/v1/users","target":"usersRouter"}]}
```

The aliased router-local keys `GET /data` and `GET /:id` are no longer listed; the three full mounted keys are. The router-local key still resolves through `/api/v1/graph/flow` (smoke step 5, unchanged).

Raw lines for the gate:

curl -s -i http://localhost:3199/api/v1/graph/flow/endpoints
HTTP/1.1 200 OK
