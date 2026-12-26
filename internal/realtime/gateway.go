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
	"tomatolive/internal/memstore"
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

// Tickets are single use.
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
	Type     string          `json:"type"`
	Order    *memstore.Order `json:"order,omitempty"`
	Location *Location       `json:"location,omitempty"`
	ETA      *int            `json:"eta_seconds,omitempty"`
}

// Tracker remembers what one connection has been sent. Only the latest
// position is read, so a slow client skips old ones.
type Tracker struct {
	Store   *memstore.Store
	Router  routing.Router
	OrderID string

	started bool
	status  order.Status
	ping    time.Time
	etaAt   time.Time
}

// Next returns what changed, and done once the order has ended.
func (t *Tracker) Next(ctx context.Context, now time.Time) (out []Message, done bool) {
	o, ok := t.Store.Order(t.OrderID)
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
	rider, assigned := t.Store.Actor(o.RiderID)
	if assigned && rider.LastPing.After(t.ping) {
		t.ping = rider.LastPing
		out = append(out, Message{Type: "location", Location: &Location{rider.Lat, rider.Lng}})
	}
	if statusChanged || now.Sub(t.etaAt) >= etaEvery {
		if d, ok := t.estimate(ctx, o, rider, assigned, now); ok {
			t.etaAt = now
			s := int(d.Seconds())
			out = append(out, Message{Type: "eta", ETA: &s})
		}
	}
	return out, false
}

func (t *Tracker) estimate(ctx context.Context, o memstore.Order, rider memstore.Actor, assigned bool, now time.Time) (time.Duration, bool) {
	rest, ok := t.Store.Actor(o.RestaurantID)
	if !ok {
		return 0, false
	}
	travel := func(a, b routing.Point) time.Duration {
		d, err := t.Router.TravelTime(ctx, a, b)
		if err != nil {
			return routing.Fallback(a, b)
		}
		return d
	}
	from := routing.Point{Lat: rest.Lat, Lng: rest.Lng}
	to := routing.Point{Lat: o.Lat, Lng: o.Lng}
	at := routing.Point{Lat: rider.Lat, Lng: rider.Lng}
	if o.Status == order.PickedUp {
		return travel(at, to), true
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
		return eta.Assigned(prep, travel(at, from), travel(from, to)), true
	case o.Status == order.Ready:
		return eta.ReadyNoRider(riderWait, travel(from, to)), true
	}
	return eta.Cooking(prep, travel(from, to)), true
}
