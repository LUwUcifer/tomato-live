package memstore

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	"tomatolive/internal/eta"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
	"tomatolive/internal/routing"
)

const (
	OfferPending  = model.OfferPending
	OfferAccepted = model.OfferAccepted
	OfferExpired  = model.OfferExpired

	OnlineFor = model.OnlineFor
)

var (
	ErrKeyReused = model.ErrKeyReused
	ErrOffer     = model.ErrOffer
	ErrMenu      = model.ErrMenu
)

type saved struct{ hash, id string }

// CreateOrder prices and saves an order once per customer and key.
// A repeat returns the order exactly as it was first created.
func (s *Store) CreateOrder(_ context.Context, key, hash string, o Order, items []Item) (Order, error) {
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
	rest := s.actors[o.RestaurantID]
	o.PromisedAt = o.PlacedAt.Add(eta.DefaultPrep + routing.Fallback(
		routing.Point{Lat: rest.Lat, Lng: rest.Lng}, routing.Point{Lat: o.Lat, Lng: o.Lng}))
	s.orders[o.ID], s.created[o.ID] = o, o
	s.keys[k] = saved{hash, o.ID}
	return o, nil
}

func (s *Store) Ping(_ context.Context, riderID string, lat, lng float64, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.actors[riderID]
	if !ok || a.Role != "rider" {
		return false, nil
	}
	a.Lat, a.Lng, a.LastPing = lat, lng, now
	s.actors[riderID] = a
	if s.watch != nil {
		s.watch.RiderMoved(riderID, lat, lng)
	}
	return true, nil
}

func (s *Store) Actor(_ context.Context, id string) (Actor, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.actors[id]
	return a, ok, nil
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
	if o.RiderID != "" || o.Status != order.Ready {
		return false
	}
	return !slices.ContainsFunc(s.offers, func(f Offer) bool {
		return f.OrderID == o.ID && f.Status == OfferPending && now.Before(f.Expires)
	})
}

// Waiting returns orders that need an offer, oldest first.
func (s *Store) Waiting(_ context.Context, now time.Time) ([]Order, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Order
	for _, o := range s.orders {
		if s.needsOffer(o, now) {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b Order) int { return a.PlacedAt.Compare(b.PlacedAt) })
	return out, nil
}

// load counts a rider's slots, live orders and picked-up orders, and
// whether an offer is pending. Call with the lock.
func (s *Store) load(riderID string, now time.Time) (active, picked int, pending bool) {
	for _, o := range s.orders {
		if o.RiderID == riderID && o.Status != order.Delivered && o.Status != order.Cancelled {
			active++
			if o.Status == order.PickedUp {
				picked++
			}
		}
	}
	pending = slices.ContainsFunc(s.offers, func(f Offer) bool {
		return f.RiderID == riderID && f.Status == OfferPending && now.Before(f.Expires)
	})
	return active, picked, pending
}

func (s *Store) Riders(_ context.Context, orderID string, now time.Time) (model.Area, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var area model.Area
	rest := s.actors[s.orders[orderID].RestaurantID]
	at := routing.Point{Lat: rest.Lat, Lng: rest.Lng}
	km := func(a Actor) float64 { return routing.DistanceKM(routing.Point{Lat: a.Lat, Lng: a.Lng}, at) }
	for _, a := range s.actors {
		if a.Role != "rider" || !a.Online(now) || km(a) > model.RushRadiusKM {
			continue
		}
		active, picked, pending := s.load(a.ID, now)
		area.Online++
		if active > 0 {
			area.Busy++
		}
		missed := slices.ContainsFunc(s.offers, func(f Offer) bool {
			return f.OrderID == orderID && f.RiderID == a.ID
		})
		if !missed && !pending && picked == 0 && active < a.Capacity && km(a) <= model.SearchKM {
			var held []model.Leg
			for _, o := range s.orders {
				if o.RiderID == a.ID && o.Status != order.Delivered && o.Status != order.Cancelled {
					from := s.actors[o.RestaurantID]
					held = append(held, model.Leg{
						Pickup: routing.Point{Lat: from.Lat, Lng: from.Lng},
						Drop:   routing.Point{Lat: o.Lat, Lng: o.Lng},
					})
				}
			}
			area.Riders = append(area.Riders, model.Candidate{Actor: a, Active: active, Reserved: active, Held: held})
		}
	}
	slices.SortFunc(area.Riders, func(a, b model.Candidate) int { return cmp.Compare(km(a.Actor), km(b.Actor)) })
	return area, nil
}

// Reserve rechecks under the lock and creates the offer.
func (s *Store) Reserve(_ context.Context, orderID, riderID string, allowBusy bool, now time.Time, ttl time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	active, picked, pending := s.load(riderID, now)
	if !s.needsOffer(s.orders[orderID], now) || pending || picked > 0 ||
		active >= s.actors[riderID].Capacity || (active > 0 && !allowBusy) {
		return false, nil
	}
	s.next++
	s.offers = append(s.offers, Offer{ID: strconv.Itoa(s.next), OrderID: orderID,
		RiderID: riderID, Status: OfferPending, Expires: now.Add(ttl)})
	return true, nil
}

func (s *Store) Expire(_ context.Context, orderID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.offers {
		if f.OrderID == orderID && f.Status == OfferPending && !now.Before(f.Expires) {
			s.offers[i].Status = OfferExpired
		}
	}
	return nil
}

// Accept assigns the order. A repeat by the winner succeeds again.
func (s *Store) Accept(_ context.Context, offerID, riderID string, now time.Time) (Order, error) {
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
		o.Status != order.Ready {
		return Order{}, ErrOffer
	}
	// A second order is only for a rider who has collected nothing.
	if _, picked, _ := s.load(riderID, now); picked > 0 {
		return Order{}, ErrOffer
	}
	o.RiderID = riderID
	s.orders[o.ID] = o
	s.offers[i].Status = OfferAccepted
	s.changed(o.ID)
	return o, nil
}

func (s *Store) Alerts(_ context.Context) ([]Alert, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Alert{}, s.alerts...), nil
}

// Sweep expires offers, handles offline riders and applies system timeouts.
func (s *Store) Sweep(_ context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range s.offers {
		if f.Status == OfferPending && !now.Before(f.Expires) {
			s.offers[i].Status = OfferExpired
		}
	}
	alert := func(id, msg string) { s.alerts = append(s.alerts, Alert{OrderID: id, Message: msg, At: now}) }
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
		unpaid := o.Status == order.Placed && !o.Paid && now.Sub(o.PlacedAt) >= model.UnpaidFor
		if unaccepted || noRider || unpaid {
			o.Status, o.TimeUpdated, o.RefundNeeded = order.Cancelled, now.UTC(), o.Paid
			s.offers = slices.DeleteFunc(s.offers, func(f Offer) bool { return f.OrderID == id })
		}
		before := s.orders[id]
		s.orders[id] = o
		if o.Status != before.Status || o.RiderID != before.RiderID {
			s.changed(id)
		}
	}
	return nil
}
