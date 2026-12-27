package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	"tomatolive/internal/model"
)

func (s *Store) orders(ctx context.Context, where string, args ...any) ([]model.Order, error) {
	rows, err := s.db.Query(ctx, selectOrder+" "+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Order, error) { return scanOrder(r) })
}

func (s *Store) RiderOrders(ctx context.Context, riderID string) ([]model.Order, error) {
	n, ok := parseID(riderID)
	if !ok {
		return nil, nil
	}
	return s.orders(ctx, `WHERE rider_id = $1 AND status NOT IN ('DELIVERED','CANCELLED')
		ORDER BY placed_at, id`, n)
}

func (s *Store) Live(ctx context.Context) ([]model.Order, error) {
	return s.orders(ctx, `WHERE status NOT IN ('DELIVERED','CANCELLED') ORDER BY placed_at, id`)
}

func (s *Store) LatestOrder(ctx context.Context, customerID string) (string, error) {
	n, ok := parseID(customerID)
	if !ok {
		return "", nil
	}
	var id int64
	err := s.db.QueryRow(ctx, `SELECT id FROM orders WHERE customer_id = $1
		ORDER BY status IN ('DELIVERED','CANCELLED'), placed_at DESC, id DESC LIMIT 1`, n).Scan(&id)
	if noRows(err) {
		return "", nil
	}
	return str(id), err
}

func (s *Store) History(ctx context.Context, orderID string) ([]model.Step, error) {
	n, ok := parseID(orderID)
	if !ok {
		return nil, nil
	}
	rows, err := s.db.Query(ctx, `SELECT event, at FROM (
			SELECT event, at FROM order_events WHERE order_id = $1
			UNION ALL SELECT 'PAID', paid_at FROM orders WHERE id = $1 AND paid_at IS NOT NULL
		) h ORDER BY at`, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Step, error) {
		var v model.Step
		err := r.Scan(&v.Event, &v.At)
		v.At = v.At.UTC()
		return v, err
	})
}
