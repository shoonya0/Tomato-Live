ALTER TABLE idempotency_keys ADD COLUMN response_status INT NOT NULL DEFAULT 201;
ALTER TABLE orders ADD COLUMN delay_reason TEXT;
ALTER TABLE dispatch_jobs ADD COLUMN last_error TEXT;
-- One queued job per order: READY transition and sweeper recovery cannot double-queue.
CREATE UNIQUE INDEX dispatch_jobs_one_queued_per_order ON dispatch_jobs(order_id) WHERE state = 'QUEUED';
CREATE INDEX orders_drop_cell_idx ON orders(drop_cell);
CREATE INDEX offers_rider_accepted_idx ON offers(rider_id) WHERE status = 'ACCEPTED';
CREATE INDEX offers_group_idx ON offers(group_id) WHERE group_id IS NOT NULL;
