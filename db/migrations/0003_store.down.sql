DROP INDEX orders_live, offers_rider_pending, offers_held;
ALTER TABLE offers DROP COLUMN slot_held;
ALTER TABLE orders DROP COLUMN offline_alerted;
ALTER TABLE menu_items DROP CONSTRAINT menu_items_pkey;
ALTER TABLE menu_items ADD PRIMARY KEY (id);
ALTER TABLE order_items ADD CONSTRAINT order_items_menu_item_id_fkey
  FOREIGN KEY (menu_item_id) REFERENCES menu_items;
