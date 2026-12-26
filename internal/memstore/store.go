// Package memstore is a temporary in-memory store so the contract can be
// tested before Postgres is wired in. Data is lost on restart.
package memstore

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"tomatolive/internal/order"
)

var (
	ErrNotFound = errors.New("not found")
	ErrAmount   = errors.New("amount does not match order total")
)

type Actor struct {
	ID       string
	Role     string
	Lat, Lng float64
	Capacity int

	Email, PasswordHash string
	LastPing            time.Time
	Menu                map[string]int64 // item ID to price
}

// Order marshals to the order JSON; private parties are not exposed.
type Order struct {
	ID     string       `json:"id"`
	Status order.Status `json:"status"`
	Total  int64        `json:"total"`
	// TimeUpdated is the last status change.
	TimeUpdated time.Time `json:"time_updated,omitzero"`

	CustomerID   string    `json:"-"`
	RestaurantID string    `json:"-"`
	RiderID      string    `json:"-"`
	Paid         bool      `json:"-"`
	RefundNeeded bool      `json:"-"`
	AcceptedAt   time.Time `json:"-"`

	Lat, Lng                    float64   `json:"-"`
	PlacedAt, PaidAt, WaitSince time.Time `json:"-"`
	OfflineAlerted              bool      `json:"-"`
}

type Offer struct {
	ID      string    `json:"offer_id"`
	OrderID string    `json:"order_id"`
	RiderID string    `json:"-"`
	Status  string    `json:"-"`
	Expires time.Time `json:"-"`
}

type Alert struct {
	OrderID string    `json:"order_id"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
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
}

func New() *Store {
	return &Store{actors: map[string]Actor{}, orders: map[string]Order{}, events: map[string]bool{},
		keys: map[string]saved{}, created: map[string]Order{}}
}

func (s *Store) AddActor(a Actor) Actor {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	a.ID = strconv.Itoa(s.next)
	s.actors[a.ID] = a
	return a
}

// AddUser returns false if the email is taken.
func (s *Store) AddUser(a Actor) (Actor, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.actors {
		if u.Email == a.Email {
			return Actor{}, false
		}
	}
	s.next++
	a.ID = strconv.Itoa(s.next)
	s.actors[a.ID] = a
	return a, true
}

func (s *Store) UserByEmail(email string) (Actor, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.actors {
		if email != "" && u.Email == email {
			return u, true
		}
	}
	return Actor{}, false
}

// UpdateOrder applies fn atomically and saves only if it returns nil.
// Cancelling also closes the order's pending offers.
func (s *Store) UpdateOrder(id string, fn func(*Order) error) (Order, error) {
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
	if o.Status == order.Cancelled {
		s.offers = slices.DeleteFunc(s.offers, func(f Offer) bool { return f.OrderID == id })
	}
	return o, nil
}

func (s *Store) PutOrder(o Order) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.orders[o.ID] = o
}

func (s *Store) Order(id string) (Order, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orders[id]
	return o, ok
}

func (s *Store) AddOffer(o Offer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offers = append(s.offers, o)
}

func (s *Store) Offers(riderID string) []Offer {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Offer{} // encodes as [], not null
	for _, o := range s.offers {
		if o.RiderID == riderID && o.Status == OfferPending && time.Now().Before(o.Expires) {
			out = append(out, o)
		}
	}
	return out
}

// Pay records the event and marks the order paid in one step.
// A repeated event ID changes nothing.
func (s *Store) Pay(eventID, orderID string, amount int64) error {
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
