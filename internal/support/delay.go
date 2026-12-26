// Package support answers customer questions and classifies delays.
//
// TODO: read-only model tools, identity from the JWT only, facts returned
// with the answer, and a template fallback if the model fails.
package support

type DelayReason string

const (
	AwaitingPayment DelayReason = "awaiting_payment"
	RestaurantSlow  DelayReason = "restaurant_slow"
	KitchenSlow     DelayReason = "kitchen_slow"
	NoRider         DelayReason = "no_rider"
	RiderOffline    DelayReason = "rider_offline"
	SlowTravel      DelayReason = "slow_travel"
)
