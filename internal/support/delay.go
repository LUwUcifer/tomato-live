// Package support answers customer questions and classifies delays.
package support

import (
	"time"

	"tomatolive/internal/eta"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
)

type DelayReason string

const (
	AwaitingPayment DelayReason = "awaiting_payment"
	RestaurantSlow  DelayReason = "restaurant_slow"
	KitchenSlow     DelayReason = "kitchen_slow"
	NoRider         DelayReason = "no_rider"
	RiderOffline    DelayReason = "rider_offline"
	SlowTravel      DelayReason = "slow_travel"
)

// Classify names the reason for a late order from its current stage.
func Classify(o model.Order, riderOnline bool, now time.Time) DelayReason {
	switch {
	case o.Status == order.Placed && !o.Paid:
		return AwaitingPayment
	case o.Status == order.Placed:
		return RestaurantSlow
	case o.RiderID != "" && !riderOnline:
		return RiderOffline
	case o.Status == order.Accepted && now.Sub(o.AcceptedAt) > eta.DefaultPrep:
		return KitchenSlow
	case o.Status == order.Accepted && o.AcceptedAt.Sub(o.PlacedAt) > 5*time.Minute:
		return RestaurantSlow
	case o.Status == order.Ready && o.RiderID == "":
		return NoRider
	}
	return SlowTravel
}
