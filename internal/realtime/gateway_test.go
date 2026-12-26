package realtime

import (
	"context"
	"testing"
	"time"

	"tomatolive/internal/memstore"
	"tomatolive/internal/routing"
)

type line struct{}

func (line) TravelTime(_ context.Context, a, b routing.Point) (time.Duration, error) {
	return routing.Fallback(a, b), nil
}

func TestTracker(t *testing.T) {
	s := memstore.New()
	r, _ := s.AddActor(context.Background(), memstore.Actor{Role: "restaurant"})
	s.PutOrder(memstore.Order{ID: "o", Status: "PLACED", RestaurantID: r.ID})
	tr := &Tracker{Store: s, Router: line{}, OrderID: "o"}
	now := time.Now()
	if m, _ := tr.Next(context.Background(), now); len(m) != 2 || m[0].Type != "snapshot" || m[1].Type != "eta" {
		t.Fatal(m)
	}
	if m, _ := tr.Next(context.Background(), now.Add(time.Second)); len(m) != 0 {
		t.Fatal("nothing changed", m)
	}
	s.PutOrder(memstore.Order{ID: "o", Status: "CANCELLED", RestaurantID: r.ID})
	if m, done := tr.Next(context.Background(), now); !done || len(m) != 1 || m[0].Type != "status" {
		t.Fatal(m, done)
	}
}

func TestTicketSingleUse(t *testing.T) {
	var ts Tickets
	now := time.Now()
	id := ts.Issue("o", now)
	if ts.Redeem(id, "other", now) || !ts.Redeem(id, "o", now) || ts.Redeem(id, "o", now) {
		t.Fatal("ticket misuse")
	}
	if ts.Redeem(ts.Issue("o", now), "o", now.Add(TicketTTL)) {
		t.Fatal("expired ticket")
	}
}
