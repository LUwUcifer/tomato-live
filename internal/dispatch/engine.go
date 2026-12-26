package dispatch

import (
	"context"
	"log"
	"slices"
	"sync"
	"time"

	"tomatolive/internal/model"
	"tomatolive/internal/routing"
)

type Engine struct {
	Store  model.Store
	Router routing.Router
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

	tried := map[string]bool{}
	for _, radius := range SearchRadiiKM {
		var near []model.Candidate
		for _, r := range area.Riders {
			if len(near) == MaxCandidates {
				break
			}
			eligible := rush || r.Active == 0
			if eligible && !tried[r.ID] &&
				routing.DistanceKM(routing.Point{Lat: r.Lat, Lng: r.Lng}, at) <= radius {
				near = append(near, r)
			}
		}
		cs := e.rank(ctx, near, at)
		// A rider may be taken by another order meanwhile: try the next.
		for {
			c, ok := Choose(cs, rush)
			if !ok {
				break
			}
			made, err := e.Store.Reserve(ctx, orderID, c.ID, rush, now, OfferTTL)
			if err != nil || made {
				return err
			}
			tried[c.ID] = true
			cs = slices.DeleteFunc(cs, func(x Candidate) bool { return x.ID == c.ID })
		}
	}
	return nil
}

// rank asks for road times together, so a slow router costs one timeout
// rather than one per rider.
func (e Engine) rank(ctx context.Context, riders []model.Candidate, at routing.Point) []Candidate {
	out := make([]Candidate, len(riders))
	var wg sync.WaitGroup
	for i, r := range riders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			from := routing.Point{Lat: r.Lat, Lng: r.Lng}
			eta, err := e.Router.TravelTime(ctx, from, at)
			if err != nil {
				eta = routing.Fallback(from, at)
			}
			out[i] = Candidate{ID: r.ID, Capacity: r.Capacity, Active: r.Active, Reserved: r.Reserved, ETA: eta}
		}()
	}
	wg.Wait()
	return out
}
