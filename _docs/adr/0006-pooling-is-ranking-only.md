# 6. Pooling and surge only change candidate ranking
Status: accepted (advised by the Opus architect)

**Decision.** A rider already holding one nearby, compatible order is preferred for a second one (hex grid, detour cap); surge widens the search radius. Nothing in `internal/offers` changed. Pair offers (accepting two orders as a group) were dropped.
**Why.** A group accept would add two-order locking and partial-cancel rules inside the code that prevents double assignment. The ranking change cannot break that guarantee.
