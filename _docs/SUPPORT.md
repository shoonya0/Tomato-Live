# Support (M7): decision tree first

Code: `internal/support`. No LLM key is needed; everything works without one.

## API
`POST /api/support/ask` (any authenticated role):
```
request:  {node_id?, question?, order_id?}      node_id wins over question
response: {answer, node, source: tree|rag|refusal, options:[{id,label}], tools_used:[...], delay?}
```
- `{"node_id":"root"}` returns the menu. Every reply carries the next options, so a user is one click from an answer.
- "Where is my order?" / "Why is it late?" with an `order_id` work in one call (keyword routing maps them to the `where` / `why_late` nodes).
- If `order_id` is sent it is authorized **before** routing: another user's order and a missing order give the identical 404, even with an off-topic question.
- A tool node without `order_id` asks for it and uses no tools. Neither `node_id` nor `question`, an unknown node, `question` > 500 chars or a non-ASCII `order_id` give 400 `VALIDATION_ERROR`. Body limit 16 KiB.
- `GET /api/admin/delays?minutes=60` (admin): delayed orders by reason (all five keys, zeros included), `unclassified`, `truncated`, and the 20 worst.

## Tree
`root` menu -> `where`, `why_late`, `payment`, `cancel` (tools), `refund` (FAQ), `human` (hand-off, promises nothing). Static `[]Node` in `tree.go`; options are ids so "back to root" needs no cycles.

Free text: normalized words; an intent word plus an order noun routes, or one intent word when at least half of the content words are tree vocabulary ("write a poem about refunds" is not a refund question). "food", "meal" and "package" count as order nouns only after "my"/"our", and "long"/"slow" count as intent words only with "my"/"our", a strict order noun or "taking"/"waiting", so "how long does food last in the fridge" is refused. Then the FAQ; otherwise a fixed refusal (200, `source: refusal`).

## Tools (read-only, `tools.go`)
`GetOrder` (the only access gate), `GetRiderETA` (reuses `tracking.ETASeconds`; no position means status only), `GetOrderEvents` (status, timestamps, offer outcomes and the DB clock in one statement; returns counts, never raw event data because it holds rider ids). Answers are Go templates over returned fields, so a status cannot be invented.

## Delay classifier (`delay.go`)
Pure `Classify(Facts, Thresholds)`. Stage budgets (our own targets; no promised time is stored): payment 2 min, preparation 20 min, rider search 30 s, pickup 15 min, delivery 30 min. The largest overrun wins (ties: earlier stage). Rider-search stage: expired-offer time >= half the wait -> `offer_timeouts`; else a `no_rider_available` event -> `no_rider_available`; else expired offers -> `offer_timeouts`; else unclassified (we do not claim "no rider" without evidence). Missing timestamps skip the stage. A DELIVERED or CANCELLED order stops the clock. Computed on demand, not stored: a stored value goes stale while an order waits, and `orders.delay_reason` is left unused.

## FAQ (`faq.md`, embedded)
Sections are `## id | title`. BM25 ranks, but relevance is decided by word overlap (>= half of the question's content words, and >= 2 unless the question has one), so out-of-scope questions are refused deterministically. **Refund wording is a placeholder to be approved**: no refund logic exists, so it states no timelines.

## LLM seam
`Paraphraser` is nil by default and called only for tool answers, with the finished answer and never the user's text. Not shipped as a real client.

## Known limits
- Keyword routing misses unusual phrasings; the options cover that.
- `rider_slow` ignores trip distance, so long trips can be over-reported.
- Only EXPIRED offers count as timeouts. REJECTED offers (the reject route) are not counted yet, so a delay caused by rejections reads as `no_rider_available` or unclassified.
- `no_rider_available` is recorded at most once per 60 s, so its count is not an attempt count.
