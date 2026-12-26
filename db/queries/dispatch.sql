-- Lock in this order: order, rider, offer.

-- name: LockOrder :one
SELECT * FROM orders WHERE id = $1 FOR UPDATE;

-- name: LockRider :one
SELECT * FROM riders WHERE id = $1 FOR UPDATE;

-- name: LockOffer :one
SELECT * FROM offers WHERE id = $1 FOR UPDATE;

-- name: ReserveSlot :execrows
UPDATE riders SET reserved_slots = reserved_slots + 1
WHERE id = $1 AND reserved_slots < capacity;

-- name: CreateOffer :one
INSERT INTO offers (order_id, rider_id, expires_at)
VALUES ($1, $2, now() + interval '30 seconds') RETURNING *;
