CREATE TABLE users (
  id            bigserial PRIMARY KEY,
  email         text NOT NULL UNIQUE,
  password_hash text NOT NULL,
  role          text NOT NULL CHECK (role IN ('customer','restaurant','rider','admin'))
);
CREATE TABLE restaurants (
  id       bigserial PRIMARY KEY,
  owner_id bigint NOT NULL REFERENCES users,
  lat      double precision NOT NULL,
  lng      double precision NOT NULL
);
-- Addition to the spec: needed to calculate totals on the server.
CREATE TABLE menu_items (
  id            bigserial PRIMARY KEY,
  restaurant_id bigint NOT NULL REFERENCES restaurants,
  name          text NOT NULL,
  price_paise   bigint NOT NULL CHECK (price_paise >= 0)
);
CREATE TABLE riders (
  id             bigserial PRIMARY KEY,
  user_id        bigint NOT NULL UNIQUE REFERENCES users,
  online         boolean NOT NULL DEFAULT false,
  capacity       int NOT NULL DEFAULT 2 CHECK (capacity > 0),
  reserved_slots int NOT NULL DEFAULT 0,
  CHECK (reserved_slots BETWEEN 0 AND capacity)
);
CREATE TABLE orders (
  id            bigserial PRIMARY KEY,
  customer_id   bigint NOT NULL REFERENCES users,
  restaurant_id bigint NOT NULL REFERENCES restaurants,
  rider_id      bigint REFERENCES riders,
  status        text NOT NULL DEFAULT 'PLACED' CHECK (status IN
    ('PLACED','ACCEPTED','READY','PICKED_UP','DELIVERED','CANCELLED')),
  total_paise   bigint NOT NULL CHECK (total_paise >= 0),
  lat           double precision NOT NULL,
  lng           double precision NOT NULL,
  refund_needed boolean NOT NULL DEFAULT false,
  promised_at   timestamptz,
  placed_at     timestamptz NOT NULL DEFAULT now(),
  paid_at       timestamptz,
  accepted_at   timestamptz,
  ready_at      timestamptz,
  picked_up_at  timestamptz,
  delivered_at  timestamptz,
  cancelled_at  timestamptz,
  rider_wait_since timestamptz
);
CREATE TABLE order_items (
  order_id     bigint NOT NULL REFERENCES orders,
  menu_item_id bigint NOT NULL REFERENCES menu_items,
  quantity     int NOT NULL CHECK (quantity > 0),
  price_paise  bigint NOT NULL,
  PRIMARY KEY (order_id, menu_item_id)
);
CREATE TABLE order_events (
  id       bigserial PRIMARY KEY,
  order_id bigint NOT NULL REFERENCES orders,
  actor_id bigint REFERENCES users,
  event    text NOT NULL,
  at       timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE offers (
  id         bigserial PRIMARY KEY,
  order_id   bigint NOT NULL REFERENCES orders,
  rider_id   bigint NOT NULL REFERENCES riders,
  status     text NOT NULL DEFAULT 'PENDING'
             CHECK (status IN ('PENDING','ACCEPTED','EXPIRED','CLOSED')),
  expires_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX one_pending_offer ON offers (order_id) WHERE status = 'PENDING';
CREATE TABLE route_stops (
  rider_id bigint NOT NULL REFERENCES riders,
  order_id bigint NOT NULL REFERENCES orders,
  kind     text NOT NULL CHECK (kind IN ('PICKUP','DROPOFF')),
  seq      int NOT NULL,
  PRIMARY KEY (order_id, kind)
);
CREATE TABLE idempotency_keys (
  customer_id bigint NOT NULL REFERENCES users,
  key         text NOT NULL,
  body_hash   text NOT NULL,
  response    jsonb,
  PRIMARY KEY (customer_id, key)
);
CREATE TABLE payment_events (
  event_id    text PRIMARY KEY,
  order_id    bigint NOT NULL REFERENCES orders,
  received_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE outbox (
  id           bigserial PRIMARY KEY,
  kind         text NOT NULL,
  payload      jsonb NOT NULL,
  run_at       timestamptz NOT NULL DEFAULT now(),
  published_at timestamptz
);
CREATE INDEX outbox_unpublished ON outbox (id) WHERE published_at IS NULL;
CREATE TABLE admin_alerts (
  id         bigserial PRIMARY KEY,
  order_id   bigint REFERENCES orders,
  message    text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
