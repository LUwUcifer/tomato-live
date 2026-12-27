package memstore

import (
	"context"
	"slices"

	"tomatolive/internal/model"
	"tomatolive/internal/order"
)

func open(o Order) bool { return o.Status != order.Delivered && o.Status != order.Cancelled }

func (s *Store) list(keep func(Order) bool) []Order {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Order
	for _, o := range s.orders {
		if keep(o) {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b Order) int { return a.PlacedAt.Compare(b.PlacedAt) })
	return out
}

func (s *Store) RiderOrders(_ context.Context, riderID string) ([]Order, error) {
	return s.list(func(o Order) bool { return riderID != "" && o.RiderID == riderID && open(o) }), nil
}

func (s *Store) Live(context.Context) ([]Order, error) { return s.list(open), nil }

func (s *Store) LatestOrder(_ context.Context, customerID string) (string, error) {
	mine := s.list(func(o Order) bool { return o.CustomerID == customerID })
	for i := len(mine) - 1; i >= 0; i-- {
		if open(mine[i]) {
			return mine[i].ID, nil
		}
	}
	if len(mine) > 0 {
		return mine[len(mine)-1].ID, nil
	}
	return "", nil
}

// History is rebuilt from the order's times; memory keeps no event log.
func (s *Store) History(ctx context.Context, orderID string) ([]model.Step, error) {
	o, _, _ := s.Order(ctx, orderID)
	var out []model.Step
	for _, v := range []model.Step{{Event: "PLACED", At: o.PlacedAt}, {Event: "PAID", At: o.PaidAt},
		{Event: "ACCEPTED", At: o.AcceptedAt}, {Event: "READY", At: o.WaitSince}} {
		if !v.At.IsZero() {
			out = append(out, v)
		}
	}
	return out, nil
}
