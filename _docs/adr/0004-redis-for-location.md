# 4. Rider locations go to Redis, not Postgres
Status: accepted

**Decision.** A ping is one pipeline: GEOADD, ZADD last-seen, HSET. A sweeper removes riders silent for 60 s. Nearest-rider search is GEOSEARCH. Pings are never written to Postgres on the hot path.
**Consequences.** About 1k writes/s for 5k riders is trivial for Redis. A restart loses positions until the next ping, which is acceptable. Multi-city scaling means one GEO key per city or zone.
