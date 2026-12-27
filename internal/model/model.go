// Package model holds the types and storage contract shared by the
// Postgres store and the in-memory store used in unit tests.
package model

import (
	"context"
	"errors"
	"time"

	"tomatolive/internal/order"
	"tomatolive/internal/routing"
)

const (
	OfferPending  = "PENDING"
	OfferAccepted = "ACCEPTED"
	OfferExpired  = "EXPIRED"

	OnlineFor = 60 * time.Second
	// UnpaidFor is how long an order may wait for payment.
	UnpaidFor = 15 * time.Minute
)

var (
	ErrNotFound   = errors.New("not found")
	ErrAmount     = errors.New("amount does not match order total")
	ErrKeyReused  = errors.New("idempotency key reused with a different body")
	ErrOffer      = errors.New("offer is no longer available")
	ErrMenu       = errors.New("unknown restaurant or menu item")
	ErrNoLocation = errors.New("set the restaurant location first")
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

// Online reports whether the rider pinged recently.
func (a Actor) Online(now time.Time) bool {
	return !a.LastPing.IsZero() && now.Sub(a.LastPing) <= OnlineFor
}

type Item struct {
	MenuItemID string `json:"menu_item_id"`
	Quantity   int64  `json:"quantity"`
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
	PromisedAt                  time.Time `json:"-"`
}

type Offer struct {
	ID      string    `json:"offer_id"`
	OrderID string    `json:"order_id"`
	RiderID string    `json:"-"`
	Status  string    `json:"-"`
	Expires time.Time `json:"-"`
}

type MenuItem struct {
	ID    string `json:"menu_item_id"`
	Name  string `json:"name"`
	Price int64  `json:"price"`
}

type Alert struct {
	OrderID string    `json:"order_id"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

// Step is one entry in an order's history.
type Step struct {
	Event string    `json:"event"`
	At    time.Time `json:"at"`
}

// Event is an outbox row.
type Event struct {
	Kind      string
	OrderID   string    `json:"order_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Candidate is an online rider who may be offered an order.
type Candidate struct {
	Actor
	Active   int   // accepted, undelivered orders
	Reserved int   // reserved slots
	Held     []Leg // the active orders
}

// Leg is where an order is collected and delivered.
type Leg struct{ Pickup, Drop routing.Point }

// Area describes the riders around a restaurant.
type Area struct {
	// Riders have a free slot, no pending offer, nothing picked up and
	// have not let this order's offer expire. Nearest first.
	Riders []Candidate
	// Online and Busy count all riders within RushRadiusKM.
	Online, Busy int
}

const (
	SearchKM     = 8  // widest dispatch radius
	RushRadiusKM = 10 // rush hour is measured over this radius
)

// Notifier hears about changes for live tracking. Calls must not block.
type Notifier interface {
	OrderChanged(orderID string)
	RiderMoved(riderID string, lat, lng float64)
	// Resync means announcements may have been lost.
	Resync()
}

// Source is a store that announces its changes.
type Source interface {
	Watch(n Notifier) error
}

// Store is everything the API, dispatcher and tracker need.
type Store interface {
	AddActor(ctx context.Context, a Actor) (Actor, error)
	// AddUser returns false if the email is taken.
	AddUser(ctx context.Context, a Actor) (Actor, bool, error)
	UserByEmail(ctx context.Context, email string) (Actor, bool, error)
	Actor(ctx context.Context, id string) (Actor, bool, error)
	// Ping returns false if the rider is unknown.
	Ping(ctx context.Context, riderID string, lat, lng float64, now time.Time) (bool, error)

	// SetLocation creates or moves a restaurant.
	SetLocation(ctx context.Context, restaurantID string, lat, lng float64) error
	// SetMenuItem adds or replaces an item. The location must be set.
	SetMenuItem(ctx context.Context, restaurantID string, item MenuItem) error
	// Menu returns false if the restaurant has no location yet.
	Menu(ctx context.Context, restaurantID string) ([]MenuItem, bool, error)

	CreateOrder(ctx context.Context, key, hash string, o Order, items []Item) (Order, error)
	Order(ctx context.Context, id string) (Order, bool, error)
	// UpdateOrder applies fn atomically and saves only if it returns nil.
	// actorID is recorded in the order's history.
	UpdateOrder(ctx context.Context, id, actorID string, fn func(*Order) error) (Order, error)
	// Pay marks the order paid. A repeated event ID changes nothing.
	Pay(ctx context.Context, eventID, orderID string, amount int64) error

	// Waiting returns READY orders that need an offer, oldest first.
	Waiting(ctx context.Context, now time.Time) ([]Order, error)
	// Riders surveys the area around the order's restaurant.
	Riders(ctx context.Context, orderID string, now time.Time) (Area, error)
	// Reserve takes a slot and creates an offer. A rider who already
	// has an order qualifies only if allowBusy is true.
	Reserve(ctx context.Context, orderID, riderID string, allowBusy bool, now time.Time, ttl time.Duration) (bool, error)
	// Expire ends the order's overdue offer, if any.
	Expire(ctx context.Context, orderID string, now time.Time) error
	Accept(ctx context.Context, offerID, riderID string, now time.Time) (Order, error)
	Offers(ctx context.Context, riderID string) ([]Offer, error)

	// RiderOrders returns the rider's accepted, undelivered orders.
	RiderOrders(ctx context.Context, riderID string) ([]Order, error)
	// Live returns every unfinished order, oldest first.
	Live(ctx context.Context) ([]Order, error)
	// LatestOrder is the customer's newest unfinished order, or else
	// newest order; "" if there is none.
	LatestOrder(ctx context.Context, customerID string) (string, error)
	History(ctx context.Context, orderID string) ([]Step, error)

	Sweep(ctx context.Context, now time.Time) error
	Alerts(ctx context.Context) ([]Alert, error)
}
