# 1. Postgres decides, Redis only hints
Status: accepted

**Context.** Orders must never go to two riders and riders must never exceed capacity, under parallel dispatch.
**Decision.** Assignment, offers and reservations live only in Postgres. A partial unique index (one live offer per order) plus a conditional `UPDATE riders SET reserved=reserved+1 WHERE reserved<capacity` enforce the rules. Redis GEO only suggests candidates, and Postgres re-checks them.
**Consequences.** Correctness does not depend on Redis, clocks in the app, or locks held by one process. Costs one transaction per offer, which is fine at 50k orders/day. See DISPATCH.md.
