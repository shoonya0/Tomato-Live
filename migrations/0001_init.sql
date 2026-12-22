-- Money is stored as integer minor units (e.g. cents).
CREATE TABLE users (
  id          TEXT PRIMARY KEY,
  role        TEXT NOT NULL CHECK (role IN ('customer','restaurant','rider','admin')),
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE restaurants (
  id          TEXT PRIMARY KEY REFERENCES users(id),
  lat         DOUBLE PRECISION NOT NULL,
  lng         DOUBLE PRECISION NOT NULL,
  auto_accept BOOLEAN NOT NULL DEFAULT false
);

CREATE TABLE riders (
  id        TEXT PRIMARY KEY REFERENCES users(id),
  capacity  INT NOT NULL DEFAULT 2 CHECK (capacity > 0),
  reserved  INT NOT NULL DEFAULT 0,
  online    BOOLEAN NOT NULL DEFAULT true,
  CONSTRAINT reserved_within_capacity CHECK (reserved >= 0 AND reserved <= capacity)
);

CREATE TABLE orders (
  id             TEXT PRIMARY KEY,
  customer_id    TEXT NOT NULL REFERENCES users(id),
  restaurant_id  TEXT NOT NULL REFERENCES restaurants(id),
  rider_id       TEXT REFERENCES riders(id),
  status         TEXT NOT NULL CHECK (status IN ('PLACED','ACCEPTED','READY','PICKED_UP','DELIVERED','CANCELLED')),
  total          BIGINT NOT NULL CHECK (total >= 0),
  paid           BOOLEAN NOT NULL DEFAULT false,
  drop_lat       DOUBLE PRECISION NOT NULL,
  drop_lng       DOUBLE PRECISION NOT NULL,
  pickup_cell    TEXT,
  drop_cell      TEXT,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX orders_status_idx ON orders(status);
CREATE INDEX orders_pickup_cell_idx ON orders(pickup_cell) WHERE status = 'READY';

CREATE TABLE idempotency_keys (
  customer_id  TEXT NOT NULL,
  key          TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  order_id     TEXT NOT NULL REFERENCES orders(id),
  PRIMARY KEY (customer_id, key)
);

CREATE TABLE order_events (
  id        BIGSERIAL PRIMARY KEY,
  order_id  TEXT NOT NULL REFERENCES orders(id),
  type      TEXT NOT NULL,
  data      JSONB NOT NULL DEFAULT '{}',
  at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX order_events_order_idx ON order_events(order_id, at);

CREATE TABLE offers (
  id        TEXT PRIMARY KEY,
  order_id  TEXT NOT NULL REFERENCES orders(id),
  rider_id  TEXT NOT NULL REFERENCES riders(id),
  group_id  TEXT,
  status    TEXT NOT NULL CHECK (status IN ('PENDING','ACCEPTED','EXPIRED','REJECTED','CANCELLED')),
  expires_at TIMESTAMPTZ NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Core guarantee: at most one live offer / assignment per order.
CREATE UNIQUE INDEX offers_one_live_per_order ON offers(order_id) WHERE status IN ('PENDING','ACCEPTED');
CREATE INDEX offers_rider_pending_idx ON offers(rider_id) WHERE status = 'PENDING';
CREATE INDEX offers_expiry_idx ON offers(expires_at) WHERE status = 'PENDING';

CREATE TABLE dispatch_jobs (
  id         BIGSERIAL PRIMARY KEY,
  order_id   TEXT NOT NULL REFERENCES orders(id),
  run_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  attempts   INT NOT NULL DEFAULT 0,
  state      TEXT NOT NULL DEFAULT 'QUEUED' CHECK (state IN ('QUEUED','DONE','POISON'))
);
CREATE INDEX dispatch_jobs_due_idx ON dispatch_jobs(run_at) WHERE state = 'QUEUED';

CREATE TABLE payment_events (
  id          TEXT PRIMARY KEY,
  order_id    TEXT NOT NULL REFERENCES orders(id),
  amount      BIGINT NOT NULL,
  received_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
