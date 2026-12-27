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
	// Surge, if set, serves the oldest orders first in rush hour.
	Surge *Surge
}

// Tick is the queue-free loop used with the in-memory store.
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
		if err := e.Dispatch(ctx, o.ID, now); err != nil {
			log.Printf("dispatch: order %s: %v", o.ID, err)
		}
	}
}

// Dispatch offers a READY order to one rider. It does nothing if the
// order does not need an offer, so it is safe to run more than once.
func (e Engine) Dispatch(ctx context.Context, orderID string, now time.Time) error {
	if err := e.Store.Expire(ctx, orderID, now); err != nil {
		return err
	}
	o, ok, err := e.Store.Order(ctx, orderID)
	if err != nil || !ok || o.Status != "READY" || o.RiderID != "" {
		return err
	}
	rest, ok, err := e.Store.Actor(ctx, o.RestaurantID)
	if err != nil || !ok {
		return err
	}
	at := routing.Point{Lat: rest.Lat, Lng: rest.Lng}
	area, err := e.Store.Riders(ctx, orderID, now)
	if err != nil {
		return err
	}
	rush := RushHour(area.Online, area.Busy)
	if rush && e.Surge != nil {
		return e.Surge.oldestFirst(ctx, e, now)
	}

	next := model.Leg{Pickup: at, Drop: routing.Point{Lat: o.Lat, Lng: o.Lng}}
	// Outside rush hour, idle riders come first at every radius. Only then
	// is a busy rider considered, within the batching limits.
	passes := []bool{false}
	if !rush {
		passes = append(passes, true)
	}
	tried := map[string]bool{}
	for _, batching := range passes {
		for _, radius := range SearchRadiiKM {
			var near []model.Candidate
			for _, r := range area.Riders {
				if len(near) == MaxCandidates {
					break
				}
				eligible := rush || r.Active == 0
				if batching {
					eligible = r.Active == 1 && len(r.Held) == 1 && gapM(r.Held[0].Pickup, at) <= MaxRestaurantGapM
				}
				if eligible && !tried[r.ID] &&
					routing.DistanceKM(routing.Point{Lat: r.Lat, Lng: r.Lng}, at) <= radius {
					near = append(near, r)
				}
			}
			cs := e.rank(ctx, near, at)
			// In rush hour a compatible rider is preferred.
			if rush || batching {
				e.markCompatible(ctx, cs, near, next)
			}
			// A rider may be taken by another order meanwhile: try the next.
			for {
				c, ok := Choose(cs, rush)
				if !ok {
					break
				}
				made, err := e.Store.Reserve(ctx, orderID, c.ID, rush || batching, now, OfferTTL)
				if err != nil || made {
					return err
				}
				tried[c.ID] = true
				cs = slices.DeleteFunc(cs, func(x Candidate) bool { return x.ID == c.ID })
			}
		}
	}
	return nil
}

// markCompatible applies the batching limits to riders with one order. cs and
// riders are in the same order.
func (e Engine) markCompatible(ctx context.Context, cs []Candidate, riders []model.Candidate, next model.Leg) {
	at := func(r model.Candidate) routing.Point { return routing.Point{Lat: r.Lat, Lng: r.Lng} }
	var ask []int
	var trips []routing.Trip
	for i, r := range riders {
		if r.Active != 1 || len(r.Held) != 1 || gapM(r.Held[0].Pickup, next.Pickup) > MaxRestaurantGapM {
			continue
		}
		ask = append(ask, i)
		trips = append(trips, delayTrips(at(r), r.Held[0], next)...)
	}
	// One request covers every rider being checked.
	times := routing.Times(ctx, e.Router, trips)
	for _, i := range ask {
		held := riders[i].Held[0]
		delay := addedDelay(times, at(riders[i]), held, next)
		cs[i].Compatible = CanBatch(false, gapM(held.Pickup, next.Pickup), delay)
	}
}

// rank times every rider's trip to the restaurant in one request.
func (e Engine) rank(ctx context.Context, riders []model.Candidate, at routing.Point) []Candidate {
	trips := make([]routing.Trip, len(riders))
	for i, r := range riders {
		trips[i] = routing.Trip{From: routing.Point{Lat: r.Lat, Lng: r.Lng}, To: at}
	}
	times := routing.Times(ctx, e.Router, trips)
	out := make([]Candidate, len(riders))
	for i, r := range riders {
		out[i] = Candidate{ID: r.ID, Capacity: r.Capacity, Active: r.Active, Reserved: r.Reserved, ETA: times[trips[i]]}
	}
	return out
}
