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
