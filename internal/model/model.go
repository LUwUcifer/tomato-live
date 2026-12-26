// Package model holds the types and storage contract shared by the
// Postgres store and the in-memory store used in unit tests.
package model

import (
	"context"
	"errors"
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
	ErrNotFound  = errors.New("not found")
	ErrAmount    = errors.New("amount does not match order total")
	ErrKeyReused = errors.New("idempotency key reused with a different body")
	ErrOffer     = errors.New("offer is no longer available")
	ErrMenu      = errors.New("unknown restaurant or menu item")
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

// Store is everything the API, dispatcher and tracker need.
type Store interface {
	AddActor(ctx context.Context, a Actor) (Actor, error)
	// AddUser returns false if the email is taken.
	AddUser(ctx context.Context, a Actor) (Actor, bool, error)
	UserByEmail(ctx context.Context, email string) (Actor, bool, error)
	Actor(ctx context.Context, id string) (Actor, bool, error)
	// Ping returns false if the rider is unknown.
	Ping(ctx context.Context, riderID string, lat, lng float64, now time.Time) (bool, error)

	CreateOrder(ctx context.Context, key, hash string, o Order, items []Item) (Order, error)
	Order(ctx context.Context, id string) (Order, bool, error)
	// UpdateOrder applies fn atomically and saves only if it returns nil.
	// actorID is recorded in the order's history.
	UpdateOrder(ctx context.Context, id, actorID string, fn func(*Order) error) (Order, error)
	// Pay marks the order paid. A repeated event ID changes nothing.
	Pay(ctx context.Context, eventID, orderID string, amount int64) error

	Waiting(ctx context.Context, now time.Time) ([]Order, error)
	FreeRiders(ctx context.Context, orderID string, now time.Time) ([]Actor, error)
	Reserve(ctx context.Context, orderID, riderID string, now time.Time, ttl time.Duration) (bool, error)
	Accept(ctx context.Context, offerID, riderID string, now time.Time) (Order, error)
	Offers(ctx context.Context, riderID string) ([]Offer, error)

	Sweep(ctx context.Context, now time.Time) error
	Alerts(ctx context.Context) ([]Alert, error)
}
