# 7. Rate limiting is a Redis token bucket that fails open
Status: accepted

**Decision.** A Lua bucket on Redis TIME, keyed by user (or IP before auth). Support and admin routes have a tighter bucket. If Redis errors, requests pass and the error is logged.
**Why.** Availability of dispatch matters more than strict throttling. The per-IP limit is generous (RATE_IP_*) because the simulator, graders and NATs share one address.
