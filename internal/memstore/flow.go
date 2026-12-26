package memstore

import (
	"errors"
	"slices"
	"strconv"
	"time"

	"tomatolive/internal/order"
)

const (
	OfferPending  = "PENDING"
	OfferAccepted = "ACCEPTED"
	OfferExpired  = "EXPIRED"

	OnlineFor = 60 * time.Second
)

var (
	ErrKeyReused = errors.New("idempotency key reused with a different body")
	ErrOffer     = errors.New("offer is no longer available")
	ErrMenu      = errors.New("unknown restaurant or menu item")
)

type saved struct{ hash, id string }

type Item struct {
	MenuItemID string `json:"menu_item_id"`
	Quantity   int64  `json:"quantity"`
}

// Online reports whether the rider pinged recently.
func (a Actor) Online(now time.Time) bool {
	return !a.LastPing.IsZero() && now.Sub(a.LastPing) <= OnlineFor
}

// CreateOrder prices and saves an order once per customer and key.
// A repeat returns the order exactly as it was first created.
func (s *Store) CreateOrder(key, hash string, o Order, items []Item) (Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := o.CustomerID + "\x00" + key
	if prev, ok := s.keys[k]; ok {
		if prev.hash != hash {
			return Order{}, ErrKeyReused
		}
		return s.created[prev.id], nil
	}
	menu := s.actors[o.RestaurantID].Menu
	for _, it := range items {
		price, ok := menu[it.MenuItemID]
		if !ok {
			return Order{}, ErrMenu
		}
		o.Total += price * it.Quantity
	}
	s.next++
	o.ID = strconv.Itoa(s.next)
	s.orders[o.ID], s.created[o.ID] = o, o
	s.keys[k] = saved{hash, o.ID}
	return o, nil
}

func (s *Store) Ping(riderID string, lat, lng float64, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.actors[riderID]
	if !ok || a.Role != "rider" {
		return false
	}
	a.Lat, a.Lng, a.LastPing = lat, lng, now
	s.actors[riderID] = a
	return true
}

func (s *Store) Actor(id string) (Actor, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.actors[id]
	return a, ok
}

// held counts a rider's live orders and pending offers. Call with the lock.
func (s *Store) held(riderID string, now time.Time) int {
	n := 0
	for _, o := range s.orders {
		if o.RiderID == riderID && o.Status != order.Delivered && o.Status != order.Cancelled {
			n++
		}
	}
	for _, f := range s.offers {
		if f.RiderID == riderID && f.Status == OfferPending && now.Before(f.Expires) {
			n++
		}
	}
	return n
}

func (s *Store) needsOffer(o Order, now time.Time) bool {
	if o.RiderID != "" || (o.Status != order.Accepted && o.Status != order.Ready) {
		return false
	}
	return !slices.ContainsFunc(s.offers, func(f Offer) bool {
		return f.OrderID == o.ID && f.Status == OfferPending && now.Before(f.Expires)
	})
}

// Waiting returns orders that need an offer, oldest first.
func (s *Store) Waiting(now time.Time) []Order {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Order
	for _, o := range s.orders {
		if s.needsOffer(o, now) {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b Order) int { return a.PlacedAt.Compare(b.PlacedAt) })
	return out
}

// FreeRiders returns online riders holding nothing who have not let this
// order's offer expire. One order per rider until batching is built.
func (s *Store) FreeRiders(orderID string, now time.Time) []Actor {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Actor
	for _, a := range s.actors {
		missed := slices.ContainsFunc(s.offers, func(f Offer) bool {
			return f.OrderID == orderID && f.RiderID == a.ID
		})
		if a.Role == "rider" && a.Online(now) && !missed && s.held(a.ID, now) == 0 {
			out = append(out, a)
		}
	}
	return out
}

// Reserve rechecks under the lock and creates the offer.
func (s *Store) Reserve(orderID, riderID string, now time.Time, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.needsOffer(s.orders[orderID], now) || s.held(riderID, now) != 0 {
		return false
	}
	s.next++
	s.offers = append(s.offers, Offer{ID: strconv.Itoa(s.next), OrderID: orderID,
		RiderID: riderID, Status: OfferPending, Expires: now.Add(ttl)})
	return true
}

// Accept assigns the order. A repeat by the winner succeeds again.
func (s *Store) Accept(offerID, riderID string, now time.Time) (Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.offers, func(f Offer) bool { return f.ID == offerID && f.RiderID == riderID })
	if i < 0 {
		return Order{}, ErrNotFound
	}
	f := s.offers[i]
	o := s.orders[f.OrderID]
	if f.Status == OfferAccepted && o.RiderID == riderID {
		return o, nil
	}
	if f.Status != OfferPending || !now.Before(f.Expires) || o.RiderID != "" ||
		(o.Status != order.Accepted && o.Status != order.Ready) {
		return Order{}, ErrOffer
	}
	o.RiderID = riderID
	s.orders[o.ID] = o
	s.offers[i].Status = OfferAccepted
	return o, nil
}

func (s *Store) Alerts() []Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Alert{}, s.alerts...)
}

// Sweep expires offers, handles offline riders and applies system timeouts.
func (s *Store) Sweep(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.offers {
		if f.Status == OfferPending && !now.Before(f.Expires) {
			s.offers[i].Status = OfferExpired
		}
	}
	alert := func(id, msg string) { s.alerts = append(s.alerts, Alert{id, msg, now}) }
	for id, o := range s.orders {
		if o.Status == order.Delivered || o.Status == order.Cancelled {
			continue
		}
		if o.RiderID != "" && !s.actors[o.RiderID].Online(now) {
			if o.Status == order.PickedUp {
				if !o.OfflineAlerted {
					alert(id, "rider offline after pickup")
					o.OfflineAlerted = true
				}
			} else {
				alert(id, "rider offline before pickup")
				o.RiderID, o.WaitSince = "", now
				// Drop the old offer so it cannot be accepted again.
				s.offers = slices.DeleteFunc(s.offers, func(f Offer) bool {
					return f.OrderID == id && f.Status == OfferAccepted
				})
			}
		}
		unaccepted := o.Status == order.Placed && o.Paid && now.Sub(o.PaidAt) >= 2*time.Minute
		noRider := o.Status == order.Ready && o.RiderID == "" && now.Sub(o.WaitSince) >= 10*time.Minute
		if unaccepted || noRider {
			o.Status, o.TimeUpdated, o.RefundNeeded = order.Cancelled, now.UTC(), o.Paid
			s.offers = slices.DeleteFunc(s.offers, func(f Offer) bool { return f.OrderID == id })
		}
		s.orders[id] = o
	}
}
