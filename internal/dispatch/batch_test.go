package dispatch_test

import (
	"context"
	"testing"
	"time"

	"tomatolive/internal/dispatch"
	"tomatolive/internal/memstore"
	"tomatolive/internal/routing"
)

type line struct{}

func (line) TravelTime(_ context.Context, a, b routing.Point) (time.Duration, error) {
	return routing.Fallback(a, b), nil
}

// One busy rider, always one idle rider too far away to be found, so it is
// never rush hour.
func TestBusyFallbackKeepsBatchingLimits(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		restaurantLat, heldLat, dropLat float64
		status                          string
		want                            int
	}{
		"same way":               {28.551, 28.56, 28.561, "READY", 1},
		"restaurant 600 m away":  {28.5554, 28.56, 28.561, "READY", 0},
		"delay over ten minutes": {28.55, 28.57, 28.53, "READY", 0},
		"first order picked up":  {28.551, 28.56, 28.561, "PICKED_UP", 0},
	} {
		s := memstore.New()
		add := func(role string, lat float64) string {
			a, _ := s.AddActor(ctx, memstore.Actor{Role: role, Lat: lat, Lng: 77.55, Capacity: 2})
			return a.ID
		}
		first, second := add("restaurant", 28.55), add("restaurant", c.restaurantLat)
		busy, far := add("rider", 28.55), add("rider", 28.635) // 9 km
		now := time.Now()
		_, _ = s.Ping(ctx, busy, 28.55, 77.55, now)
		_, _ = s.Ping(ctx, far, 28.635, 77.55, now)
		held := memstore.Order{ID: "a", Status: "READY", RiderID: busy, RestaurantID: first, Lat: c.heldLat, Lng: 77.55}
		s.PutOrder(held)
		if c.status == "PICKED_UP" {
			held.Status = "PICKED_UP"
			s.PutOrder(held)
		}
		s.PutOrder(memstore.Order{ID: "b", Status: "READY", RestaurantID: second, Lat: c.dropLat, Lng: 77.55})
		if err := (dispatch.Engine{Store: s, Router: line{}}).Dispatch(ctx, "b", now); err != nil {
			t.Fatal(err)
		}
		offers, _ := s.Offers(ctx, busy)
		if len(offers) != c.want {
			t.Errorf("%s: got %d offers", name, len(offers))
		}
		if len(offers) == 1 { // picking up before accepting ends the offer
			held.Status = "PICKED_UP"
			s.PutOrder(held)
			if _, err := s.Accept(ctx, offers[0].ID, busy, now); err == nil {
				t.Error("batched after pickup")
			}
		}
	}
}
