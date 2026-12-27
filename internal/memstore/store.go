// Package memstore is a temporary in-memory store so the contract can be
// tested before Postgres is wired in. Data is lost on restart.
package memstore

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"tomatolive/internal/model"
	"tomatolive/internal/order"
)

// The shared types live in package model.
type (
	Actor = model.Actor
	Order = model.Order
	Offer = model.Offer
	Alert = model.Alert
	Item  = model.Item
)

var (
	ErrNotFound = model.ErrNotFound
	ErrAmount   = model.ErrAmount
)

var (
	_ model.Store  = (*Store)(nil)
	_ model.Source = (*Store)(nil)
)

// Watch sends later changes to n.
func (s *Store) Watch(n model.Notifier) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watch = n
	return nil
}

// changed announces an order change. Call with the lock.
func (s *Store) changed(orderID string) {
	if s.watch != nil {
		s.watch.OrderChanged(orderID)
	}
}

type Store struct {
	mu     sync.Mutex
	next   int
	actors map[string]Actor
	orders map[string]Order
	offers []Offer
	alerts []Alert
	keys   map[string]saved
	// created keeps each order as first returned, for idempotent repeats.
	created map[string]Order
	events  map[string]bool
	watch   model.Notifier
	names   map[string]string // menu item names
}

func New() *Store {
	return &Store{actors: map[string]Actor{}, orders: map[string]Order{}, events: map[string]bool{},
		keys: map[string]saved{}, created: map[string]Order{}, names: map[string]string{}}
}

func (s *Store) AddActor(_ context.Context, a Actor) (Actor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	a.ID = strconv.Itoa(s.next)
	s.actors[a.ID] = a
	return a, nil
}

// AddUser returns false if the email is taken.
func (s *Store) AddUser(_ context.Context, a Actor) (Actor, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.actors {
		if u.Email == a.Email {
			return Actor{}, false, nil
		}
	}
	s.next++
	a.ID = strconv.Itoa(s.next)
	s.actors[a.ID] = a
	return a, true, nil
}

func (s *Store) UserByEmail(_ context.Context, email string) (Actor, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.actors {
		if email != "" && u.Email == email {
			return u, true, nil
		}
	}
	return Actor{}, false, nil
}

// UpdateOrder applies fn atomically and saves only if it returns nil.
// Cancelling also closes the order's pending offers.
func (s *Store) UpdateOrder(_ context.Context, id, _ string, fn func(*Order) error) (Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[id]
	if !ok {
		return Order{}, ErrNotFound
	}
	if err := fn(&o); err != nil {
		return Order{}, err
	}
	s.orders[id] = o
	s.changed(id)
	if o.Status == order.Cancelled {
		s.offers = slices.DeleteFunc(s.offers, func(f Offer) bool { return f.OrderID == id })
	}
	return o, nil
}

func (s *Store) PutOrder(o Order) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.orders[o.ID] = o
	s.changed(o.ID)
}

func (s *Store) Order(_ context.Context, id string) (Order, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[id]
	return o, ok, nil
}

func (s *Store) AddOffer(o Offer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offers = append(s.offers, o)
}

func (s *Store) Offers(_ context.Context, riderID string) ([]Offer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Offer{} // encodes as [], not null
	for _, o := range s.offers {
		if o.RiderID == riderID && o.Status == OfferPending && time.Now().Before(o.Expires) {
			out = append(out, o)
		}
	}
	return out, nil
}

// Pay records the event and marks the order paid in one step.
// A repeated event ID changes nothing.
func (s *Store) Pay(_ context.Context, eventID, orderID string, amount int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.events[eventID] {
		return nil
	}
	o, ok := s.orders[orderID]
	if !ok {
		return ErrNotFound
	}
	if o.Total != amount {
		return ErrAmount
	}
	s.events[eventID] = true
	o.Paid, o.PaidAt = true, time.Now()
	o.RefundNeeded = o.Status == order.Cancelled
	s.orders[orderID] = o
	return nil
}
