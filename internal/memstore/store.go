// Package memstore is a temporary in-memory store so the contract can be
// tested before Postgres is wired in. Data is lost on restart.
package memstore

import (
	"errors"
	"strconv"
	"sync"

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
}

// Order marshals to the order JSON; private parties are not exposed.
type Order struct {
	ID     string       `json:"id"`
	Status order.Status `json:"status"`
	Total  int64        `json:"total"`

	CustomerID   string `json:"-"`
	RestaurantID string `json:"-"`
	RiderID      string `json:"-"`
	Paid         bool   `json:"-"`
	RefundNeeded bool   `json:"-"`
}

type Offer struct {
	ID      string `json:"offer_id"`
	OrderID string `json:"order_id"`
	RiderID string `json:"-"`
}

type Store struct {
	mu     sync.Mutex
	next   int
	actors map[string]Actor
	orders map[string]Order
	offers []Offer // pending only
	events map[string]bool
}

func New() *Store {
	return &Store{actors: map[string]Actor{}, orders: map[string]Order{}, events: map[string]bool{}}
}

func (s *Store) AddActor(a Actor) Actor {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	a.ID = strconv.Itoa(s.next)
	s.actors[a.ID] = a
	return a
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
		if o.RiderID == riderID {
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
	o.Paid = true
	o.RefundNeeded = o.Status == order.Cancelled
	s.orders[orderID] = o
	return nil
}
