-- COMPLETED: an accepted offer whose order was delivered. It is no longer live, so the
-- partial unique index ignores it and the rider's reservation is released exactly once.
ALTER TABLE offers DROP CONSTRAINT offers_status_check;
ALTER TABLE offers ADD CONSTRAINT offers_status_check
  CHECK (status IN ('PENDING','ACCEPTED','EXPIRED','REJECTED','CANCELLED','COMPLETED'));
CREATE INDEX offers_order_idx ON offers(order_id);
