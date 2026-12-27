// Package realtime builds tracking messages and issues WebSocket tickets.
// The socket itself is handled in package api.
package realtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"tomatolive/internal/eta"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
	"tomatolive/internal/routing"
)

const (
	TicketTTL = 30 * time.Second
	etaEvery  = 15 * time.Second
	// riderWait is assumed; the design gives no value for "estimated wait".
	riderWait = 5 * time.Minute
)

type ticket struct {
	orderID string
	expires time.Time
}

// TicketStore issues and redeems single-use tickets. Issue returns ""
// if the ticket could not be saved.
type TicketStore interface {
	Issue(orderID string, now time.Time) string
	Redeem(id, orderID string, now time.Time) bool
}

// Tickets is the in-memory TicketStore. Tickets are single use.
type Tickets struct {
	mu sync.Mutex
	m  map[string]ticket
}

func (t *Tickets) Issue(orderID string, now time.Time) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]ticket{}
	}
	for k, v := range t.m {
		if !now.Before(v.expires) {
			delete(t.m, k)
		}
	}
	t.m[id] = ticket{orderID, now.Add(TicketTTL)}
	return id
}

func (t *Tickets) Redeem(id, orderID string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.m[id]
	if !ok || v.orderID != orderID || !now.Before(v.expires) {
		return false
	}
	delete(t.m, id)
	return true
}

type Location struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Message type is snapshot, status, location or eta.
type Message struct {
	Type     string       `json:"type"`
	Order    *model.Order `json:"order,omitempty"`
	Location *Location    `json:"location,omitempty"`
	ETA      *int         `json:"eta_seconds,omitempty"`
}

// Tracker remembers what one connection has been sent.
type Tracker struct {
	Store   model.Store
	Router  routing.Router
	OrderID string
	// Follow, if set, is told which rider's positions to deliver. It is
	// called before the rider is read, so no ping falls in between.
	Follow func(riderID string)

	started bool
	status  order.Status
	rider   string
	etaAt   time.Time
}

// ETAIn is how long to wait before calling Next for a new ETA.
func (t *Tracker) ETAIn(now time.Time) time.Duration {
	if !t.started {
		return time.Second // the first read failed; try again soon
	}
	if d := t.etaAt.Add(etaEvery).Sub(now); d > 0 {
		return d
	}
	return etaEvery
}

// Next returns what changed, and done once the order has ended.
func (t *Tracker) Next(ctx context.Context, now time.Time) (out []Message, done bool) {
	o, ok, err := t.Store.Order(ctx, t.OrderID)
	if err != nil {
		return nil, false // a storage fault must not end the stream
	}
	if !ok {
		return nil, true
	}
	done = o.Status == order.Delivered || o.Status == order.Cancelled
	statusChanged := !t.started || o.Status != t.status
	if !t.started {
		out = append(out, Message{Type: "snapshot", Order: &o})
	} else if statusChanged {
		out = append(out, Message{Type: "status", Order: &o})
	}
	t.started, t.status = true, o.Status
	if done {
		return out, true
	}
	newRider := o.RiderID != t.rider
	if newRider && t.Follow != nil {
		t.Follow(o.RiderID)
	}
	due := now.Sub(t.etaAt) >= etaEvery
	if !newRider && !due {
		return out, false
	}
	rider, assigned, err := t.Store.Actor(ctx, o.RiderID)
	assigned = assigned && err == nil
	if err == nil {
		t.rider = o.RiderID
	}
	// Later positions arrive as announcements.
	if newRider && assigned && !rider.LastPing.IsZero() {
		out = append(out, Message{Type: "location", Location: &Location{rider.Lat, rider.Lng}})
	}
	if due {
		if d, ok := estimate(ctx, t.Store, t.Router, o, rider, assigned, now); ok {
			t.etaAt = now
			s := int(d.Seconds())
			out = append(out, Message{Type: "eta", ETA: &s})
		}
	}
	return out, false
}

// Estimate is the time left until the order is delivered.
func Estimate(ctx context.Context, store model.Store, router routing.Router, o model.Order, now time.Time) (time.Duration, bool) {
	rider, assigned, err := store.Actor(ctx, o.RiderID)
	return estimate(ctx, store, router, o, rider, assigned && err == nil, now)
}

func estimate(ctx context.Context, store model.Store, router routing.Router, o model.Order, rider model.Actor, assigned bool, now time.Time) (time.Duration, bool) {
	restaurant := func(id string) (routing.Point, bool) {
		a, ok, err := store.Actor(ctx, id)
		return routing.Point{Lat: a.Lat, Lng: a.Lng}, ok && err == nil
	}
	from, ok := restaurant(o.RestaurantID)
	if !ok {
		return 0, false
	}
	// paths times each list of stops, using one request for all of them.
	paths := func(lists ...[]routing.Point) []time.Duration {
		var trips []routing.Trip
		for _, p := range lists {
			for i := 1; i < len(p); i++ {
				trips = append(trips, routing.Trip{From: p[i-1], To: p[i]})
			}
		}
		times := routing.Times(ctx, router, trips)
		out := make([]time.Duration, len(lists))
		for n, p := range lists {
			for i := 1; i < len(p); i++ {
				out[n] += times[routing.Trip{From: p[i-1], To: p[i]}]
			}
		}
		return out
	}
	to := routing.Point{Lat: o.Lat, Lng: o.Lng}
	at := routing.Point{Lat: rider.Lat, Lng: rider.Lng}

	// A batched rider collects everything first, then delivers in the
	// order the orders were placed.
	var pickups, drops []routing.Point
	if assigned {
		others, err := store.RiderOrders(ctx, o.RiderID)
		if err != nil {
			return 0, false
		}
		for _, x := range others {
			if x.ID == o.ID {
				continue
			}
			if x.Status != order.PickedUp {
				p, ok := restaurant(x.RestaurantID)
				if !ok {
					return 0, false
				}
				pickups = append(pickups, p)
			}
			if x.PlacedAt.Before(o.PlacedAt) {
				drops = append(drops, routing.Point{Lat: x.Lat, Lng: x.Lng})
			}
		}
	}
	if o.Status == order.PickedUp {
		points := append(append([]routing.Point{at}, pickups...), drops...)
		return paths(append(points, to))[0], true
	}
	prep := eta.DefaultPrep
	if !o.AcceptedAt.IsZero() {
		prep -= now.Sub(o.AcceptedAt)
	}
	if o.Status == order.Ready {
		prep = 0
	}
	switch {
	case assigned:
		collect := append([]routing.Point{at, from}, pickups...)
		deliver := append([]routing.Point{collect[len(collect)-1]}, drops...)
		t := paths(collect, append(deliver, to))
		return eta.Assigned(prep, t[0], t[1]), true
	case o.Status == order.Ready:
		return eta.ReadyNoRider(riderWait, paths([]routing.Point{from, to})[0]), true
	}
	return eta.Cooking(prep, paths([]routing.Point{from, to})[0]), true
}
