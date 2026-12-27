package pgstore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"tomatolive/internal/eta"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
	"tomatolive/internal/routing"
)

const selectOrder = `SELECT id, status, total_paise, time_updated, customer_id, restaurant_id,
	rider_id, paid_at, refund_needed, accepted_at, lat, lng, placed_at, rider_wait_since,
	offline_alerted, promised_at FROM orders`

type row interface{ Scan(...any) error }

func at(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

// orNull stores a zero time as NULL.
func orNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func scanOrder(r row) (model.Order, error) {
	var (
		o                               model.Order
		id, customer, restaurant        int64
		rider                           *int64
		updated, paid, accepted, waited *time.Time
		promised                        *time.Time
	)
	err := r.Scan(&id, &o.Status, &o.Total, &updated, &customer, &restaurant, &rider, &paid,
		&o.RefundNeeded, &accepted, &o.Lat, &o.Lng, &o.PlacedAt, &waited, &o.OfflineAlerted, &promised)
	if err != nil {
		return model.Order{}, err
	}
	o.ID, o.CustomerID, o.RestaurantID = str(id), str(customer), str(restaurant)
	if rider != nil {
		o.RiderID = str(*rider)
	}
	o.TimeUpdated, o.PaidAt, o.AcceptedAt, o.WaitSince = at(updated), at(paid), at(accepted), at(waited)
	o.PromisedAt = at(promised)
	o.Paid, o.PlacedAt = paid != nil, o.PlacedAt.UTC()
	return o, nil
}

func lockOrder(ctx context.Context, tx pgx.Tx, id int64) (model.Order, error) {
	o, err := scanOrder(tx.QueryRow(ctx, selectOrder+` WHERE id = $1 FOR UPDATE`, id))
	if noRows(err) {
		err = model.ErrNotFound
	}
	return o, err
}

func (s *Store) Order(ctx context.Context, id string) (model.Order, bool, error) {
	n, ok := parseID(id)
	if !ok {
		return model.Order{}, false, nil
	}
	o, err := scanOrder(s.db.QueryRow(ctx, selectOrder+` WHERE id = $1`, n))
	if noRows(err) {
		return model.Order{}, false, nil
	}
	return o, err == nil, err
}

func record(ctx context.Context, tx pgx.Tx, orderID, actorID, event string) error {
	var actor *int64 // NULL means the system
	if n, ok := parseID(actorID); ok {
		actor = &n
	}
	if _, err := tx.Exec(ctx, `INSERT INTO order_events (order_id, actor_id, event) VALUES ($1, $2, $3)`,
		orderID, actor, event); err != nil {
		return err
	}
	return emit(ctx, tx, "order."+event, map[string]string{"order_id": orderID})
}

// CreateOrder saves once per customer and key. A repeat, even a
// concurrent one, returns the first response.
func (s *Store) CreateOrder(ctx context.Context, key, hash string, o model.Order, items []model.Item) (model.Order, error) {
	customer, ok1 := parseID(o.CustomerID)
	restaurant, ok2 := parseID(o.RestaurantID)
	if !ok1 {
		return model.Order{}, model.ErrNotFound
	}
	// Postgres keeps microseconds; match it so later reads agree.
	o.PlacedAt, o.TimeUpdated = o.PlacedAt.Truncate(time.Microsecond), o.TimeUpdated.Truncate(time.Microsecond)

	var out model.Order
	err := s.tx(ctx, func(tx pgx.Tx) error {
		// A concurrent insert of the same key waits here for the first.
		tag, err := tx.Exec(ctx, `INSERT INTO idempotency_keys (customer_id, key, body_hash)
			VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, customer, key, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var (
				first    string
				response []byte
			)
			if err := tx.QueryRow(ctx, `SELECT body_hash, response FROM idempotency_keys
				WHERE customer_id = $1 AND key = $2`, customer, key).Scan(&first, &response); err != nil {
				return err
			}
			if first != hash {
				return model.ErrKeyReused
			}
			return json.Unmarshal(response, &out)
		}

		var from routing.Point
		if !ok2 {
			return model.ErrMenu
		}
		err = tx.QueryRow(ctx, `SELECT lat, lng FROM restaurants WHERE id = $1`, restaurant).
			Scan(&from.Lat, &from.Lng)
		if noRows(err) {
			return model.ErrMenu
		}
		if err != nil {
			return err
		}
		ids, prices := make([]int64, len(items)), make([]int64, len(items))
		for i, it := range items {
			id, ok := parseID(it.MenuItemID)
			if !ok {
				return model.ErrMenu
			}
			err := tx.QueryRow(ctx, `SELECT price_paise FROM menu_items WHERE restaurant_id = $1 AND id = $2`,
				restaurant, id).Scan(&prices[i])
			if noRows(err) {
				return model.ErrMenu
			}
			if err != nil {
				return err
			}
			ids[i] = id
			o.Total += prices[i] * it.Quantity
		}

		promised := o.PlacedAt.Add(eta.DefaultPrep + routing.Fallback(from, routing.Point{Lat: o.Lat, Lng: o.Lng}))
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO orders (customer_id, restaurant_id, status, total_paise,
				lat, lng, promised_at, placed_at, time_updated)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`,
			customer, restaurant, o.Status, o.Total, o.Lat, o.Lng, promised, o.PlacedAt, o.TimeUpdated).Scan(&id); err != nil {
			return err
		}
		o.ID = str(id)
		for i, it := range items {
			// The same item may be listed twice.
			if _, err := tx.Exec(ctx, `INSERT INTO order_items (order_id, menu_item_id, quantity, price_paise)
				VALUES ($1,$2,$3,$4) ON CONFLICT (order_id, menu_item_id)
				DO UPDATE SET quantity = order_items.quantity + EXCLUDED.quantity`,
				id, ids[i], it.Quantity, prices[i]); err != nil {
				return err
			}
		}
		response, err := json.Marshal(o)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE idempotency_keys SET response = $3
			WHERE customer_id = $1 AND key = $2`, customer, key, response); err != nil {
			return err
		}
		out = o
		return record(ctx, tx, o.ID, o.CustomerID, string(order.Placed))
	})
	if err != nil {
		return model.Order{}, err
	}
	return out, nil
}

// save writes the fields that can change after creation.
func save(ctx context.Context, tx pgx.Tx, o model.Order) error {
	var rider *int64
	if n, ok := parseID(o.RiderID); ok {
		rider = &n
	}
	_, err := tx.Exec(ctx, `UPDATE orders SET status=$2, time_updated=$3, rider_id=$4, refund_needed=$5,
			accepted_at=$6, rider_wait_since=$7, offline_alerted=$8,
			ready_at     = CASE WHEN $2 = 'READY'     THEN COALESCE(ready_at, $3)     ELSE ready_at END,
			picked_up_at = CASE WHEN $2 = 'PICKED_UP' THEN COALESCE(picked_up_at, $3) ELSE picked_up_at END,
			delivered_at = CASE WHEN $2 = 'DELIVERED' THEN COALESCE(delivered_at, $3) ELSE delivered_at END,
			cancelled_at = CASE WHEN $2 = 'CANCELLED' THEN COALESCE(cancelled_at, $3) ELSE cancelled_at END
		WHERE id = $1`,
		o.ID, string(o.Status), orNull(o.TimeUpdated), rider, o.RefundNeeded,
		orNull(o.AcceptedAt), orNull(o.WaitSince), o.OfflineAlerted)
	return err
}

// release gives back every slot the order holds, exactly once.
func release(ctx context.Context, tx pgx.Tx, orderID string) error {
	if _, err := tx.Exec(ctx, `SELECT id FROM riders WHERE id IN
		(SELECT rider_id FROM offers WHERE order_id = $1 AND slot_held)
		ORDER BY id FOR UPDATE`, orderID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `WITH freed AS (
			UPDATE offers SET slot_held = false WHERE order_id = $1 AND slot_held RETURNING rider_id)
		UPDATE riders SET reserved_slots = reserved_slots - f.n
		FROM (SELECT rider_id, count(*) AS n FROM freed GROUP BY rider_id) f
		WHERE riders.id = f.rider_id`, orderID)
	return err
}

// finish closes offers and frees slots once an order has ended.
func finish(ctx context.Context, tx pgx.Tx, o model.Order) error {
	switch o.Status {
	case order.Cancelled:
		if _, err := tx.Exec(ctx, `UPDATE offers SET status = 'CLOSED'
			WHERE order_id = $1 AND status IN ('PENDING','ACCEPTED')`, o.ID); err != nil {
			return err
		}
	case order.Delivered:
		// The offer stays ACCEPTED so a repeated accept still succeeds.
	default:
		return nil
	}
	return release(ctx, tx, o.ID)
}

func (s *Store) UpdateOrder(ctx context.Context, id, actorID string, fn func(*model.Order) error) (model.Order, error) {
	n, ok := parseID(id)
	if !ok {
		return model.Order{}, model.ErrNotFound
	}
	var o model.Order
	err := s.tx(ctx, func(tx pgx.Tx) (err error) {
		if o, err = lockOrder(ctx, tx, n); err != nil {
			return err
		}
		before := o.Status
		if err = fn(&o); err != nil {
			return err
		}
		o.TimeUpdated = o.TimeUpdated.Truncate(time.Microsecond)
		if err = save(ctx, tx, o); err != nil || o.Status == before {
			return err
		}
		if err = finish(ctx, tx, o); err != nil {
			return err
		}
		return record(ctx, tx, o.ID, actorID, string(o.Status))
	})
	if err != nil {
		return model.Order{}, err
	}
	return o, nil
}

// Pay records the event and marks the order paid in one transaction.
func (s *Store) Pay(ctx context.Context, eventID, orderID string, amount int64) error {
	n, ok := parseID(orderID)
	return s.tx(ctx, func(tx pgx.Tx) error {
		var seen bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM payment_events WHERE event_id = $1)`,
			eventID).Scan(&seen); err != nil || seen {
			return err
		}
		if !ok {
			return model.ErrNotFound
		}
		o, err := lockOrder(ctx, tx, n)
		if err != nil {
			return err
		}
		if o.Total != amount {
			return model.ErrAmount
		}
		tag, err := tx.Exec(ctx, `INSERT INTO payment_events (event_id, order_id) VALUES ($1, $2)
			ON CONFLICT DO NOTHING`, eventID, n)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		// A second event must not restart the acceptance timeout.
		if _, err := tx.Exec(ctx, `UPDATE orders SET paid_at = COALESCE(paid_at, now()),
			refund_needed = (status = 'CANCELLED') WHERE id = $1`, n); err != nil {
			return err
		}
		return emit(ctx, tx, "order.paid", map[string]string{"order_id": orderID})
	})
}
