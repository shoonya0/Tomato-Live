# Live tracking (SSE) and ETA

`GET /api/orders/:id/track` (Bearer header, or `?token=` on this route only, since EventSource cannot set headers). Only the order's customer, restaurant, assigned rider or an admin may watch; anyone else gets 404.

Events (`text/event-stream`, `X-Accel-Buffering: no`, a `: ping` comment every 15 s):
- `snapshot` on connect: `{order_id, status, rider_id, rider?:{lat,lng}, eta_seconds?}`
- `status` whenever the order changes (re-read from Postgres, so it cannot be stale or invented)
- `location` on each rider ping: `{lat, lng, eta_seconds?}`
The stream ends after DELIVERED or CANCELLED. No `Last-Event-ID` replay: pub/sub cannot replay, and the snapshot on reconnect covers it.

## How it works
- Services call `notify.Notifier` after commit: `orders.Transition`, `payments.Apply`, `offers.Accept` publish `order:{id}`; `riders.Ping` publishes `rider:{id}:moved`. Publishing is best effort and never fails a request.
- The handler subscribes to `order:{id}` first, then reads the Postgres snapshot (nothing falls between). When the order has a rider it also follows that rider's channel, so a rider assigned later is picked up on the next `status`.
- A ping costs one extra PUBLISH and no SQL; the fan-out is per rider, not per order.

## ETA
`tracking.ETASeconds`: before pickup, rider to restaurant plus restaurant to customer; after pickup, rider to customer. Haversine x 1.3 road factor at 20 km/h. No rider or a finished order gives no ETA (the field is omitted rather than guessed).

Known limit: straight-line distance, not routing. Good enough for a one-city dispatch demo; a routing engine would replace `legSeconds`.

## Review fixes
- Authorization runs before a Redis connection is taken; the subscription wait has a 5 s limit.
- When the rider changes, the stream unsubscribes from the old rider and ignores late messages from it. Access is re-checked on every `status`; a party who lost the order is disconnected.
- Publishes are detached from the request context (2 s limit), so a client disconnect after commit cannot drop an announcement. A ping is published only after it was accepted.
- `?token=` puts the JWT in the URL. The server does not log request URLs (no access logger), but a proxy might: strip `token` from proxy logs, or use the short-lived stream token from `POST /api/orders/:id/track-token` (60 s, scoped to one order). A stream closes when its token's session expires, and one user can hold at most 10 streams (`MaxStreamsPerUser`); the 11th gets 429.
