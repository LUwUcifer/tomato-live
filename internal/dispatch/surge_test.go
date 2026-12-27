package dispatch_test

import (
	"context"
	"testing"
	"time"

	"tomatolive/internal/dispatch"
	"tomatolive/internal/memstore"
	"tomatolive/internal/realtime"
	"tomatolive/internal/routing"
)

// Everyone is busy and one rider has room. Dispatching the newer order
// must still give the slot to the older one.
func TestRushHourServesOldestFirst(t *testing.T) {
	ctx := context.Background()
	s := memstore.New()
	add := func(role string) string {
		a, _ := s.AddActor(ctx, memstore.Actor{Role: role, Lat: 28.55, Lng: 77.55, Capacity: 2})
		return a.ID
	}
	rest, rider := add("restaurant"), add("rider")
	now := time.Now()
	_, _ = s.Ping(ctx, rider, 28.55, 77.55, now)
	order := func(id, riderID string, age time.Duration) {
		drop := 28.56
		if id == "held" {
			drop = 28.57
		}
		s.PutOrder(memstore.Order{ID: id, Status: "READY", RiderID: riderID, RestaurantID: rest,
			Lat: drop, Lng: 77.55, PlacedAt: now.Add(-age)})
	}
	order("held", rider, time.Hour)
	order("old", "", time.Minute)
	order("new", "", time.Second)
	e := dispatch.Engine{Store: s, Router: line{}, Surge: &dispatch.Surge{}}
	if err := e.Dispatch(ctx, "new", now); err != nil {
		t.Fatal(err)
	}
	if f, _ := s.Offers(ctx, rider); len(f) != 1 || f[0].OrderID != "old" {
		t.Fatal(f)
	}

	// The batched ETA includes the earlier order's drop-off.
	o, _, _ := s.Order(ctx, "new")
	alone, _ := realtime.Estimate(ctx, s, line{}, o, now)
	o.RiderID = rider
	s.PutOrder(o)
	batched, _ := realtime.Estimate(ctx, s, line{}, o, now)
	direct, _ := line{}.TravelTime(ctx, point(28.55), point(28.56))
	if batched < 2*direct || alone == 0 {
		t.Fatal(alone, batched, direct)
	}
}

func point(lat float64) routing.Point { return routing.Point{Lat: lat, Lng: 77.55} }
