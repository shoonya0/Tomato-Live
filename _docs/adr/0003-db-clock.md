# 3. Time-based rules use the database clock
Status: accepted

**Decision.** Offer expiry, retry times and backoff use `now()` in SQL. Accept uses `clock_timestamp()` because its transaction can wait on a row lock past the deadline.
**Consequences.** A late accept loses even if the sweeper has not run, and several app instances with skewed clocks cannot disagree.
