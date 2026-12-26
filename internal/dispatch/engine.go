package dispatch

import (
	"context"
	"slices"
	"time"

	"tomatolive/internal/memstore"
	"tomatolive/internal/routing"
)

type Engine struct {
	Store  *memstore.Store
	Router routing.Router
}

// Tick runs the sweep, then offers each waiting order to one rider.
func (e Engine) Tick(ctx context.Context, now time.Time) {
	e.Store.Sweep(now)
	for _, o := range e.Store.Waiting(now) {
		r, ok := e.Store.Actor(o.RestaurantID)
		if !ok {
			continue
		}
		e.offer(ctx, o.ID, routing.Point{Lat: r.Lat, Lng: r.Lng}, now)
	}
}

func (e Engine) offer(ctx context.Context, orderID string, at routing.Point, now time.Time) {
	free := e.Store.FreeRiders(orderID, now)
	km := func(a memstore.Actor) float64 {
		return routing.DistanceKM(routing.Point{Lat: a.Lat, Lng: a.Lng}, at)
	}
	slices.SortFunc(free, func(a, b memstore.Actor) int {
		if km(a) < km(b) {
			return -1
		}
		if km(a) > km(b) {
			return 1
		}
		return 0
	})
	for _, radius := range SearchRadiiKM {
		var cs []Candidate
		for _, a := range free {
			if len(cs) == MaxCandidates || km(a) > radius {
				break
			}
			// Routing happens outside the store lock.
			eta, err := e.Router.TravelTime(ctx, routing.Point{Lat: a.Lat, Lng: a.Lng}, at)
			if err == nil {
				cs = append(cs, Candidate{ID: a.ID, Capacity: a.Capacity, ETA: eta})
			}
		}
		if c, ok := Choose(cs, false); ok {
			e.Store.Reserve(orderID, c.ID, now, OfferTTL)
			return
		}
	}
}
