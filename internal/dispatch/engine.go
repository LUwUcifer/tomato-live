package dispatch

import (
	"context"
	"log"
	"slices"
	"time"

	"tomatolive/internal/model"
	"tomatolive/internal/routing"
)

type Engine struct {
	Store  model.Store
	Router routing.Router
}

// Tick runs the sweep, then offers each waiting order to one rider.
func (e Engine) Tick(ctx context.Context, now time.Time) {
	if err := e.Store.Sweep(ctx, now); err != nil {
		log.Printf("dispatch: sweep: %v", err)
	}
	waiting, err := e.Store.Waiting(ctx, now)
	if err != nil {
		log.Printf("dispatch: waiting orders: %v", err)
		return
	}
	for _, o := range waiting {
		r, ok, err := e.Store.Actor(ctx, o.RestaurantID)
		if err != nil {
			log.Printf("dispatch: order %s: %v", o.ID, err)
		}
		if err != nil || !ok {
			continue
		}
		e.offer(ctx, o.ID, routing.Point{Lat: r.Lat, Lng: r.Lng}, now)
	}
}

func (e Engine) offer(ctx context.Context, orderID string, at routing.Point, now time.Time) {
	free, err := e.Store.FreeRiders(ctx, orderID, now)
	if err != nil {
		log.Printf("dispatch: riders for order %s: %v", orderID, err)
		return
	}
	km := func(a model.Actor) float64 {
		return routing.DistanceKM(routing.Point{Lat: a.Lat, Lng: a.Lng}, at)
	}
	slices.SortFunc(free, func(a, b model.Actor) int {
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
			if _, err := e.Store.Reserve(ctx, orderID, c.ID, now, OfferTTL); err != nil {
				log.Printf("dispatch: reserve order %s: %v", orderID, err)
			}
			return
		}
	}
}
