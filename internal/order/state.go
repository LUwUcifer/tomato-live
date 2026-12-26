// Package order holds the order state machine and cancellation rules.
package order

import "time"

type Status string

const (
	Placed    Status = "PLACED"
	Accepted  Status = "ACCEPTED"
	Ready     Status = "READY"
	PickedUp  Status = "PICKED_UP"
	Delivered Status = "DELIVERED"
	Cancelled Status = "CANCELLED"
)

var forward = map[Status]Status{
	Placed: Accepted, Accepted: Ready, Ready: PickedUp, PickedUp: Delivered,
}

// CanAdvance covers forward moves only; cancellation uses CanCancel.
// Callers must also require payment before Accepted.
func CanAdvance(from, to Status) bool {
	next, ok := forward[from]
	return ok && next == to
}

type Actor string

const (
	Customer   Actor = "customer"
	Restaurant Actor = "restaurant"
	Admin      Actor = "admin"
	Rider      Actor = "rider" // cannot cancel
)

// CanCancel applies to people. System timeouts live in package jobs.
func CanCancel(a Actor, s Status, acceptedAt, now time.Time) bool {
	switch a {
	case Customer:
		return s == Placed || (s == Accepted && now.Sub(acceptedAt) <= 15*time.Second)
	case Restaurant:
		return s == Placed || (s == Accepted && now.Sub(acceptedAt) <= time.Minute)
	case Admin:
		return s == Placed || s == Accepted || s == Ready
	}
	return false
}
