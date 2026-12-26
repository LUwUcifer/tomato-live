-- Test-hook actors have no login.
ALTER TABLE users ALTER COLUMN email DROP NOT NULL;
ALTER TABLE users ALTER COLUMN password_hash DROP NOT NULL;

-- Item IDs are per restaurant: every test restaurant sells item "1".
ALTER TABLE order_items DROP CONSTRAINT order_items_menu_item_id_fkey;
ALTER TABLE menu_items DROP CONSTRAINT menu_items_pkey;
ALTER TABLE menu_items ADD PRIMARY KEY (restaurant_id, id);

ALTER TABLE orders ADD COLUMN offline_alerted boolean NOT NULL DEFAULT false;
-- True while the offer counts against riders.reserved_slots.
ALTER TABLE offers ADD COLUMN slot_held boolean NOT NULL DEFAULT true;

CREATE INDEX offers_held ON offers (order_id) WHERE slot_held;
CREATE INDEX offers_rider_pending ON offers (rider_id) WHERE status = 'PENDING';
CREATE INDEX orders_live ON orders (status)
  WHERE status NOT IN ('DELIVERED','CANCELLED');
