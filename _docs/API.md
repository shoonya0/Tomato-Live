# API guide (for evaluators)

Live: https://tomato-live-thg1.onrender.com. Interactive docs (Swagger UI): `/docs`. Machine-readable spec: `/docs/openapi.yaml` (a test fails if any route is missing from it).

**Cold start.** The free Render plan sleeps after 15 idle minutes; the first request then takes 30 to 60 s, and nothing dispatches or sweeps while it sleeps. Open `/healthz` and wait for `{"status":"ok"}` before testing.

## Conventions
- **Auth:** `Authorization: Bearer <JWT>`. Roles: `customer`, `restaurant`, `rider`, `admin`. The SSE stream also accepts `?token=<JWT>` because browsers' `EventSource` cannot set headers.
- **Errors:** always `{"error":{"code","message","details","request_id"}}`.
- **Money:** plain decimals in major units (`250.00`), numbers or strings, at most 2 decimals. Stored as integer minor units.
- **Rate limits:** 429 `RATE_LIMITED` with `Retry-After`. Defaults: 120 burst / 60 per second per user; 3000 / 1500 per IP; support and admin routes 10 burst / 0.5 per second.

| Code | HTTP | Meaning |
|---|---|---|
| `UNAUTHORIZED` | 401 | missing, invalid or expired token, or the token's user no longer exists |
| `FORBIDDEN` | 403 | wrong role, or not your order or rider id |
| `NOT_FOUND` | 404 | unknown id (also used for other people's orders) |
| `VALIDATION_ERROR` | 400 | bad body; `details` lists the fields |
| `IDEMPOTENCY_KEY_REQUIRED` | 400 | `Idempotency-Key` header missing |
| `UNKNOWN_RESTAURANT` | 400 | `restaurant_id` does not exist |
| `IDEMPOTENCY_MISMATCH` | 422 | same key, different body |
| `PAYMENT_REQUIRED` | 409 | restaurant tried to ACCEPT an unpaid order |
| `OFFER_EXPIRED` | 409 | accepted or rejected after the 30 s offer deadline |
| `OFFER_NOT_AVAILABLE` | 409 | offer taken, cancelled, or the rider is at capacity |
| `INVALID_SIGNATURE` | 401 | webhook signature wrong or timestamp outside 5 minutes |
| `RATE_LIMITED` | 429 | slow down |

## Order lifecycle
`PLACED` → `ACCEPTED` (restaurant, only after payment) → `READY` (restaurant) → `PICKED_UP` (the assigned rider) → `DELIVERED` (the assigned rider). `CANCELLED` is allowed from PLACED, ACCEPTED or READY: the customer only before ACCEPTED, the restaurant or an admin until pickup, never after pickup. Illegal transitions return 409. When an order becomes READY the system creates an offer for the nearest free rider (one live offer per order, 30 s to accept, then the next rider).

## Endpoints

### POST /api/eval/actors (test hook, no auth)
Only when the server runs with `EVAL_ENABLED=true`, otherwise 404. Creates users with tokens (24 h). Riders are placed near `near` and are immediately dispatchable. Restaurants have `auto_accept` off.
```bash
curl -s -X POST $U/api/eval/actors -H 'Content-Type: application/json' \
  -d '{"riders":2,"restaurants":1,"customers":1,"near":{"lat":12.97,"lng":77.59},"rider_capacity":2}'
```
```json
{"admin":{"id":"admin-…","token":"…"},
 "customers":[{"id":"cust-…","token":"…"}],
 "restaurants":[{"id":"rest-…","token":"…"}],
 "riders":[{"id":"rider-…","token":"…","capacity":2}]}
```

### POST /api/orders (customer)
Header `Idempotency-Key` is required. Body: `restaurant_id`, and either `total` or `items:[{quantity,price}]`; optional `delivery:{lat,lng}`. Same key and same body returns the original order (same status code); same key and a different body returns 422 `IDEMPOTENCY_MISMATCH`.
```bash
curl -s -X POST $U/api/orders -H "Authorization: Bearer $CUSTOMER" -H 'Idempotency-Key: k1' \
  -H 'Content-Type: application/json' \
  -d '{"restaurant_id":"'$REST'","total":250.00,"delivery":{"lat":12.98,"lng":77.6}}'
```
```json
{"id":"a4d1c918-…","status":"PLACED","total":250,"paid":false,"customer_id":"cust-…",
 "restaurant_id":"rest-…","rider_id":null,"drop_lat":12.98,"drop_lng":77.6,"created_at":"2026-12-26T14:40:57Z"}
```

### GET /api/orders/:id
The order's customer, restaurant, assigned rider, or an admin. Same JSON as above (`rider_id` is set after a rider accepts).

### POST /api/orders/:id/status
Body `{"status":"ACCEPTED"}` (also `READY`, `PICKED_UP`, `DELIVERED`, `CANCELLED`). Returns the updated order. Acting on an unpaid order with ACCEPTED returns 409 `PAYMENT_REQUIRED`.

### POST /api/payments/webhook (signed)
Header `X-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<raw body>")>`, secret `whsec_aiopen_r2_test`. The timestamp must be within 5 minutes. Body:
`{"id":"evt_1","type":"payment.succeeded","data":{"order_id":"…","amount":250.00}}`.
- First delivery: 200 `{"status":"processed"}`; the order becomes `paid`.
- Same event id again: 200 `{"status":"duplicate"}`, no effect.
- Bad signature or stale timestamp: 401 `INVALID_SIGNATURE`. Unknown order or amount different from the order total: 4xx and the event is not recorded.
```bash
RAW='{"id":"evt_1","type":"payment.succeeded","data":{"order_id":"'$ORDER'","amount":250.00}}'
T=$(date +%s)
SIG=$(printf '%s' "$T.$RAW" | openssl dgst -sha256 -hmac whsec_aiopen_r2_test | sed 's/.* //')
curl -s -X POST $U/api/payments/webhook -H 'Content-Type: application/json' \
  -H "X-Signature: t=$T,v1=$SIG" -d "$RAW"
```

### POST /api/riders/:id/location (the rider)
Body `{"lat":12.971,"lng":77.591}` (lat within ±85). Returns 204. The first ping after being offline marks the rider online; a rider silent for 60 s goes offline and gets no offers.

### GET /api/riders/:id/offers (the rider)
Live offers only: `{"offers":[{"offer_id":"…","order_id":"…"}]}`.

### POST /api/riders/:id/offers/:offerId/accept (the rider)
200 `{"offer_id","order_id","status":"ACCEPTED"}`; the order's `rider_id` is now this rider. Repeating the accept by the same rider is also 200. After 30 s it is 409 `OFFER_EXPIRED`; if the offer was taken, cancelled, or the rider already carries `capacity` orders it is 409 `OFFER_NOT_AVAILABLE`. Concurrent accepts of one order: exactly one succeeds.

### POST /api/riders/:id/offers/:offerId/reject (the rider)
200 `{"offer_id","order_id","status":"REJECTED"}`; the rider's slot is freed and the order is offered to the next rider within about a second (the decliner goes last). Repeating the reject is also 200. After 30 s it is 409 `OFFER_EXPIRED`; if the offer was already accepted or cancelled it is 409 `OFFER_NOT_AVAILABLE`. Another rider's offer is 404.

### GET /api/orders/:id/track (SSE)
Customer, the assigned rider, or an admin (`?token=` allowed). `Content-Type: text/event-stream`. Events: `snapshot` on connect, then `status`, `location` and `eta` as they change, with a comment heartbeat every 15 s. After a reconnect the snapshot restores the state.
```
event: snapshot
data: {"order_id":"…","status":"READY","rider_id":"rider-…","rider":{"lat":12.971,"lng":77.591},"eta_seconds":554}
```
```bash
curl -N "$U/api/orders/$ORDER/track?token=$CUSTOMER"   # session JWT in the URL: works, but can leak into logs
```
Preferably mint a stream token first. It is valid for 60 s and for this one order only, so the URL does not carry your session:
```bash
ST=$(curl -s -X POST $U/api/orders/$ORDER/track-token -H "Authorization: Bearer $CUSTOMER" | jq -r .token)
curl -N "$U/api/orders/$ORDER/track?token=$ST"
```
`POST /api/orders/:id/track-token` answers `{"token":"…","expires_in":60}` for the order's customer, its rider or an admin (else 404). A stream ends when the session that opened it expires, and a user may hold at most 10 open streams (then 429 `RATE_LIMITED`).
ETA is the rider to restaurant leg (before pickup) plus restaurant to customer, at an assumed city speed, and is recomputed on every location ping.

### POST /api/support/ask (any signed-in user)
Body `{"node_id":"…"}` or `{"question":"…"}` plus optional `order_id` (your own order, else 404). `node_id` wins. Send `{"node_id":"root"}` for the menu. An empty body is 400.
```bash
curl -s -X POST $U/api/support/ask -H "Authorization: Bearer $CUSTOMER" -H 'Content-Type: application/json' \
  -d '{"question":"where is my order?","order_id":"'$ORDER'"}'
```
```json
{"answer":"The order is ready, waiting for a rider to pick it up. Estimated time remaining: about 10 min.",
 "node":"where","source":"tree",
 "options":[{"id":"why_late","label":"Why is it late?"},{"id":"cancel","label":"Can I cancel my order?"},
            {"id":"human","label":"Talk to a person"},{"id":"root","label":"Main menu"}],
 "tools_used":["get_order","get_rider_eta"]}
```
`source` is `tree` (decision tree), `rag` (FAQ search) or `refusal`. Answers are built only from tool results (`get_order`, `get_rider_eta`, `get_order_events`). Off-topic questions (for example "who won the world cup") get `source:"refusal"` with the menu and make no LLM call. Limits: question 500 chars, body 16 KiB.

### GET /api/admin/delays (admin)
`?minutes=1..1440`, default 60. Classifies why recent orders were late:
```json
{"window_minutes":60,"orders_checked":2,"delayed":0,
 "reasons":{"no_rider_available":0,"offer_timeouts":0,"payment_delay":0,"restaurant_prep_delay":0,"rider_slow":0},
 "unclassified":0,"truncated":false,"worst":[]}
```
Use the `admin.token` from `/api/eval/actors`.

### GET /healthz
`{"status":"ok"}`.

## End-to-end check (copy and paste)
```bash
U=https://tomato-live-thg1.onrender.com
J(){ python -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
A=$(curl -s -X POST $U/api/eval/actors -H 'Content-Type: application/json' \
  -d '{"riders":1,"restaurants":1,"customers":1,"near":{"lat":12.97,"lng":77.59}}')
CUSTOMER=$(echo "$A"|J "d['customers'][0]['token']"); REST_T=$(echo "$A"|J "d['restaurants'][0]['token']")
RIDER_T=$(echo "$A"|J "d['riders'][0]['token']");     RIDER=$(echo "$A"|J "d['riders'][0]['id']")
REST=$(echo "$A"|J "d['restaurants'][0]['id']");       H='Content-Type: application/json'

ORDER=$(curl -s -X POST $U/api/orders -H "Authorization: Bearer $CUSTOMER" -H 'Idempotency-Key: k1' -H "$H" \
  -d '{"restaurant_id":"'$REST'","total":250.00}' | J "d['id']")
# pay (see webhook above), then:
curl -s -X POST $U/api/orders/$ORDER/status -H "Authorization: Bearer $REST_T" -H "$H" -d '{"status":"ACCEPTED"}'
curl -s -X POST $U/api/riders/$RIDER/location -H "Authorization: Bearer $RIDER_T" -H "$H" -d '{"lat":12.971,"lng":77.591}'
curl -s -X POST $U/api/orders/$ORDER/status -H "Authorization: Bearer $REST_T" -H "$H" -d '{"status":"READY"}'
sleep 3; curl -s -H "Authorization: Bearer $RIDER_T" $U/api/riders/$RIDER/offers      # -> offer_id
# POST /api/riders/$RIDER/offers/<offer_id>/accept, then PICKED_UP and DELIVERED as the rider
```

## Load and race checks
`go run ./cmd/sim -base $U -riders 100 -orders 300 -duration 2m` drives the whole flow through this API and exits non-zero on any double assignment or rider over capacity. `go test -race ./...` (needs Postgres and Redis, see `README.md`) runs the concurrency tests: 100 parallel accepts of one offer give one winner, a rider with capacity 2 never holds more than 2, and a late accept gets `OFFER_EXPIRED`.
