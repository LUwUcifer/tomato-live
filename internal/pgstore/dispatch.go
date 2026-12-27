package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"tomatolive/internal/model"
	"tomatolive/internal/order"
)

// Waiting returns orders that need an offer, oldest first.
func (s *Store) Waiting(ctx context.Context, now time.Time) ([]model.Order, error) {
	rows, err := s.db.Query(ctx, selectOrder+` o WHERE rider_id IS NULL AND status = 'READY'
		AND NOT EXISTS (SELECT 1 FROM offers f
			WHERE f.order_id = o.id AND f.status = 'PENDING' AND f.expires_at > $1)
		ORDER BY placed_at, id`, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Order, error) { return scanOrder(r) })
}

// Riders surveys online riders around the order's restaurant.
func (s *Store) Riders(ctx context.Context, orderID string, now time.Time) (model.Area, error) {
	var area model.Area
	n, ok := parseID(orderID)
	if !ok {
		return area, nil
	}
	var lat, lng float64
	err := s.db.QueryRow(ctx, `SELECT r.lat, r.lng FROM orders o JOIN restaurants r ON r.id = o.restaurant_id
		WHERE o.id = $1`, n).Scan(&lat, &lng)
	if noRows(err) {
		return area, nil
	}
	if err != nil {
		return area, err
	}
	near, err := s.rdb.GeoSearchLocation(ctx, geoKey, &redis.GeoSearchLocationQuery{
		GeoSearchQuery: redis.GeoSearchQuery{
			Latitude: lat, Longitude: lng, Radius: model.RushRadiusKM, RadiusUnit: "km", Sort: "ASC",
		},
		WithCoord: true, WithDist: true,
	}).Result()
	if err != nil || len(near) == 0 {
		return area, err
	}
	names := make([]string, len(near))
	for i, g := range near {
		names[i] = g.Name
	}
	seen, err := s.rdb.ZMScore(ctx, seenKey, names...).Result()
	if err != nil {
		return area, err
	}
	var ids []int64
	for i, g := range near {
		if id, ok := parseID(g.Name); ok && (model.Actor{LastPing: time.UnixMilli(int64(seen[i]))}).Online(now) {
			ids = append(ids, id)
		}
	}

	type load struct {
		capacity, reserved, active int
		eligible                   bool
	}
	rows, err := s.db.Query(ctx, `SELECT d.id, d.capacity, d.reserved_slots,
			(SELECT count(*) FROM orders o WHERE o.rider_id = d.id
				AND o.status NOT IN ('DELIVERED','CANCELLED')),
			d.reserved_slots < d.capacity
			AND NOT EXISTS (SELECT 1 FROM orders o WHERE o.rider_id = d.id AND o.status = 'PICKED_UP')
			AND NOT EXISTS (SELECT 1 FROM offers f WHERE f.rider_id = d.id AND f.status = 'PENDING')
			AND NOT EXISTS (SELECT 1 FROM offers f WHERE f.order_id = $2 AND f.rider_id = d.id
				AND f.status = 'EXPIRED')
		FROM riders d WHERE d.id = ANY($1)`, ids, n)
	if err != nil {
		return area, err
	}
	loads := map[string]load{}
	var (
		id int64
		l  load
	)
	if _, err := pgx.ForEachRow(rows, []any{&id, &l.capacity, &l.reserved, &l.active, &l.eligible}, func() error {
		loads[str(id)] = l
		return nil
	}); err != nil {
		return area, err
	}
	held := map[string][]model.Leg{}
	legs, err := s.db.Query(ctx, `SELECT o.rider_id, r.lat, r.lng, o.lat, o.lng
		FROM orders o JOIN restaurants r ON r.id = o.restaurant_id
		WHERE o.rider_id = ANY($1) AND o.status NOT IN ('DELIVERED','CANCELLED')`, ids)
	if err != nil {
		return area, err
	}
	var (
		rider int64
		leg   model.Leg
	)
	if _, err := pgx.ForEachRow(legs, []any{&rider, &leg.Pickup.Lat, &leg.Pickup.Lng, &leg.Drop.Lat, &leg.Drop.Lng}, func() error {
		held[str(rider)] = append(held[str(rider)], leg)
		return nil
	}); err != nil {
		return area, err
	}
	for i, g := range near {
		l, ok := loads[g.Name]
		if !ok {
			continue
		}
		area.Online++
		if l.active > 0 {
			area.Busy++
		}
		if l.eligible && g.Dist <= model.SearchKM {
			area.Riders = append(area.Riders, model.Candidate{
				Actor: model.Actor{ID: g.Name, Role: "rider", Lat: g.Latitude, Lng: g.Longitude,
					Capacity: l.capacity, LastPing: time.UnixMilli(int64(seen[i]))},
				Active: l.active, Reserved: l.reserved, Held: held[g.Name],
			})
		}
	}
	return area, nil
}

// Expire ends the order's overdue offer and frees the slot.
func (s *Store) Expire(ctx context.Context, orderID string, now time.Time) error {
	n, ok := parseID(orderID)
	if !ok {
		return nil
	}
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := lockOrder(ctx, tx, n); err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return nil
			}
			return err
		}
		return expire(ctx, tx, n, now)
	})
}

// expire ends the order's overdue offer. The order row must be locked.
func expire(ctx context.Context, tx pgx.Tx, orderID int64, now time.Time) error {
	if _, err := tx.Exec(ctx, `SELECT id FROM riders WHERE id IN
		(SELECT rider_id FROM offers WHERE order_id = $1 AND status = 'PENDING' AND expires_at <= $2)
		FOR UPDATE`, orderID, now); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `WITH gone AS (
			UPDATE offers SET status = 'EXPIRED', slot_held = false
			WHERE order_id = $1 AND status = 'PENDING' AND expires_at <= $2 RETURNING rider_id)
		UPDATE riders SET reserved_slots = reserved_slots - 1
		FROM gone WHERE riders.id = gone.rider_id`, orderID, now)
	return err
}

// Reserve rechecks under row locks, takes a slot and creates the offer.
func (s *Store) Reserve(ctx context.Context, orderID, riderID string, allowBusy bool, now time.Time, ttl time.Duration) (bool, error) {
	oid, ok1 := parseID(orderID)
	rid, ok2 := parseID(riderID)
	if !ok1 || !ok2 {
		return false, nil
	}
	var made bool
	err := s.tx(ctx, func(tx pgx.Tx) error {
		o, err := lockOrder(ctx, tx, oid)
		if err != nil {
			return err
		}
		if o.RiderID != "" || o.Status != order.Ready {
			return nil
		}
		if err := expire(ctx, tx, oid, now); err != nil {
			return err
		}
		var pending bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM offers
			WHERE order_id = $1 AND status = 'PENDING')`, oid).Scan(&pending); err != nil || pending {
			return err
		}
		// Lock the rider first: the checks below then see any offer a
		// competing transaction has just committed.
		if _, err := tx.Exec(ctx, `SELECT id FROM riders WHERE id = $1 FOR UPDATE`, rid); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE riders SET reserved_slots = reserved_slots + 1
			WHERE id = $1 AND reserved_slots < capacity AND (reserved_slots = 0 OR $2::boolean)
			AND NOT EXISTS (SELECT 1 FROM offers f WHERE f.rider_id = $1 AND f.status = 'PENDING')
			AND NOT EXISTS (SELECT 1 FROM orders o WHERE o.rider_id = $1 AND o.status = 'PICKED_UP')`,
			rid, allowBusy)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		expires := now.Add(ttl)
		if _, err := tx.Exec(ctx, `INSERT INTO offers (order_id, rider_id, expires_at) VALUES ($1, $2, $3)`,
			oid, rid, expires); err != nil {
			return err
		}
		made = true
		return emit(ctx, tx, "offer.created", map[string]string{
			"order_id": orderID, "rider_id": riderID, "expires_at": expires.Format(time.RFC3339Nano)})
	})
	return made && err == nil, err
}

// Accept assigns the order. A repeat by the winner succeeds again.
func (s *Store) Accept(ctx context.Context, offerID, riderID string, now time.Time) (model.Order, error) {
	fid, ok1 := parseID(offerID)
	rid, ok2 := parseID(riderID)
	if !ok1 || !ok2 {
		return model.Order{}, model.ErrNotFound
	}
	var o model.Order
	err := s.tx(ctx, func(tx pgx.Tx) error {
		// Find the order first so that it can be locked before the offer.
		var oid int64
		err := tx.QueryRow(ctx, `SELECT order_id FROM offers WHERE id = $1 AND rider_id = $2`, fid, rid).Scan(&oid)
		if noRows(err) {
			return model.ErrNotFound
		}
		if err != nil {
			return err
		}
		if o, err = lockOrder(ctx, tx, oid); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT id FROM riders WHERE id = $1 FOR UPDATE`, rid); err != nil {
			return err
		}
		var (
			status  string
			expires time.Time
		)
		if err := tx.QueryRow(ctx, `SELECT status, expires_at FROM offers WHERE id = $1 FOR UPDATE`, fid).
			Scan(&status, &expires); err != nil {
			return err
		}
		if status == model.OfferAccepted && o.RiderID == riderID {
			return nil
		}
		if status != model.OfferPending || !now.Before(expires) || o.RiderID != "" ||
			o.Status != order.Ready {
			return model.ErrOffer
		}
		// A second order is only for a rider who has collected nothing,
		// and that may have changed since the offer was made.
		var carrying bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orders
			WHERE rider_id = $1 AND status = 'PICKED_UP')`, rid).Scan(&carrying); err != nil {
			return err
		}
		if carrying {
			return model.ErrOffer
		}
		o.RiderID = riderID
		if err := save(ctx, tx, o); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE offers SET status = 'ACCEPTED' WHERE id = $1`, fid); err != nil {
			return err
		}
		return record(ctx, tx, o.ID, riderID, "RIDER_ASSIGNED")
	})
	if err != nil {
		return model.Order{}, err
	}
	return o, nil
}

func (s *Store) Offers(ctx context.Context, riderID string) ([]model.Offer, error) {
	out := []model.Offer{} // encodes as [], not null
	rid, ok := parseID(riderID)
	if !ok {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `SELECT id, order_id, expires_at FROM offers
		WHERE rider_id = $1 AND status = 'PENDING' AND expires_at > $2 ORDER BY id`, rid, time.Now())
	if err != nil {
		return nil, err
	}
	var (
		id, oid int64
		expires time.Time
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &oid, &expires}, func() error {
		out = append(out, model.Offer{ID: str(id), OrderID: str(oid), RiderID: riderID,
			Status: model.OfferPending, Expires: expires})
		return nil
	})
	return out, err
}

func (s *Store) Alerts(ctx context.Context) ([]model.Alert, error) {
	rows, err := s.db.Query(ctx, `SELECT COALESCE(order_id::text,''), message, created_at
		FROM admin_alerts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	out := []model.Alert{}
	var a model.Alert
	_, err = pgx.ForEachRow(rows, []any{&a.OrderID, &a.Message, &a.At}, func() error {
		out = append(out, a)
		return nil
	})
	return out, err
}

func (s *Store) ids(ctx context.Context, sql string, args ...any) ([]int64, error) {
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// Sweep expires offers, handles offline riders and applies system
// timeouts. Each order has its own transaction, so one failure does not
// block the rest.
func (s *Store) Sweep(ctx context.Context, now time.Time) error {
	var errs []error
	each := func(ids []int64, err error, fn func(pgx.Tx, int64) error) {
		errs = append(errs, err)
		for _, id := range ids {
			errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error { return fn(tx, id) }))
		}
	}

	ids, err := s.ids(ctx, `SELECT order_id FROM offers WHERE status = 'PENDING' AND expires_at <= $1`, now)
	each(ids, err, func(tx pgx.Tx, id int64) error {
		if _, err := lockOrder(ctx, tx, id); err != nil {
			return err
		}
		return expire(ctx, tx, id, now)
	})

	errs = append(errs, s.offline(ctx, now))

	const overdue = `((status = 'PLACED' AND paid_at <= $1) OR
		(status = 'READY' AND rider_id IS NULL AND rider_wait_since <= $2) OR
		(status = 'PLACED' AND paid_at IS NULL AND placed_at <= $3))`
	unpaid := now.Add(-model.UnpaidFor)
	unaccepted, noRider := now.Add(-2*time.Minute), now.Add(-10*time.Minute)
	ids, err = s.ids(ctx, `SELECT id FROM orders WHERE `+overdue, unaccepted, noRider, unpaid)
	each(ids, err, func(tx pgx.Tx, id int64) error {
		// Check again under the lock: the order may have moved on.
		o, err := scanOrder(tx.QueryRow(ctx, selectOrder+` WHERE id = $4 AND `+overdue+` FOR UPDATE`,
			unaccepted, noRider, unpaid, id))
		if noRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		o.Status, o.TimeUpdated, o.RefundNeeded = order.Cancelled, now.UTC().Truncate(time.Microsecond), o.Paid
		if err := save(ctx, tx, o); err != nil {
			return err
		}
		if err := finish(ctx, tx, o); err != nil {
			return err
		}
		return record(ctx, tx, o.ID, "", string(order.Cancelled))
	})
	return errors.Join(errs...)
}

// offline handles assigned riders who have stopped pinging.
func (s *Store) offline(ctx context.Context, now time.Time) error {
	// If Redis is unreachable, stop: silence would look like offline.
	if err := s.dropSilent(ctx, now); err != nil {
		return err
	}
	rows, err := s.db.Query(ctx, `SELECT id, rider_id::text FROM orders
		WHERE rider_id IS NOT NULL AND status NOT IN ('DELIVERED','CANCELLED')`)
	if err != nil {
		return err
	}
	var (
		id     int64
		rider  string
		orders []int64
		riders []string
	)
	if _, err := pgx.ForEachRow(rows, []any{&id, &rider}, func() error {
		orders, riders = append(orders, id), append(riders, rider)
		return nil
	}); err != nil || len(orders) == 0 {
		return err
	}
	seen, err := s.rdb.ZMScore(ctx, seenKey, riders...).Result()
	if err != nil {
		return err
	}
	var errs []error
	for i, oid := range orders {
		// A missing member scores zero, which is long ago.
		if (model.Actor{LastPing: time.UnixMilli(int64(seen[i]))}).Online(now) {
			continue
		}
		errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error {
			o, err := lockOrder(ctx, tx, oid)
			if err != nil || o.RiderID != riders[i] ||
				o.Status == order.Delivered || o.Status == order.Cancelled {
				return err
			}
			msg := "rider offline before pickup"
			if o.Status == order.PickedUp {
				if o.OfflineAlerted {
					return nil
				}
				msg, o.OfflineAlerted = "rider offline after pickup", true
			} else {
				o.RiderID, o.WaitSince = "", now
				if _, err := tx.Exec(ctx, `SELECT id FROM riders WHERE id = $1::bigint FOR UPDATE`, riders[i]); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE offers SET status = 'CLOSED'
					WHERE order_id = $1 AND status = 'ACCEPTED'`, oid); err != nil {
					return err
				}
				if err := release(ctx, tx, o.ID); err != nil {
					return err
				}
			}
			if err := save(ctx, tx, o); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO admin_alerts (order_id, message, created_at)
				VALUES ($1, $2, $3)`, oid, msg, now); err != nil {
				return err
			}
			return emit(ctx, tx, "rider.offline", map[string]string{"order_id": o.ID, "rider_id": riders[i]})
		}))
	}
	return errors.Join(errs...)
}
