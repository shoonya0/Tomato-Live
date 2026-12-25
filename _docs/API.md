# API

The full contract is `api/openapi.yaml`, served at `/docs` (Swagger UI) and `/docs/openapi.yaml`. A test fails if a route is missing from it.

**Auth.** `Authorization: Bearer <JWT>` with role customer, restaurant, rider or admin. The SSE stream also accepts `?token=`.
**Errors.** Always `{"error":{"code","message","details","request_id"}}`. Stable codes: `OFFER_EXPIRED`, `OFFER_NOT_AVAILABLE`, `PAYMENT_REQUIRED`, `IDEMPOTENCY_MISMATCH`, `RATE_LIMITED` (429 with `Retry-After`).

| Method and path | Who | Notes |
|---|---|---|
| POST /api/orders | customer | `Idempotency-Key` required. Same key and body replays the first answer; same key and different body is 422 |
| GET /api/orders/:id | customer, rider, restaurant, admin | `id`, `status`, `total` |
| POST /api/orders/:id/status | restaurant, rider, customer, admin | `{"status":"ACCEPTED"}`. ACCEPTED needs payment first (402-style `PAYMENT_REQUIRED`) |
| GET /api/orders/:id/track | customer, assigned rider, admin | SSE: `snapshot`, `status`, `location`, `eta` events; heartbeat every 15 s |
| POST /api/riders/:id/location | the rider | `{"lat","lng"}`; silent for 60 s means offline |
| GET /api/riders/:id/offers | the rider | `{"offers":[{"offer_id","order_id"}]}`, live offers only |
| POST /api/riders/:id/offers/:offerId/accept | the rider | 409 `OFFER_EXPIRED` after 30 s, 409 `OFFER_NOT_AVAILABLE` if taken or no capacity |
| POST /api/payments/webhook | signed | `X-Signature: t=<unix>,v1=<hmac>`; replay window 5 min; duplicate event ids return 200 with no effect |
| POST /api/support/ask | any user | `{node_id?, question?, order_id?}`; `node_id` wins |
| GET /api/admin/delays | admin | delay reasons, `?minutes=1..1440` |
| POST /api/eval/actors | none | only when `EVAL_ENABLED=true`, else 404 |
| GET /healthz | none | liveness |

## Order lifecycle
PLACED, ACCEPTED, READY, PICKED_UP, DELIVERED. Cancel is allowed from PLACED, ACCEPTED or READY (customer only before ACCEPTED), never after pickup.
