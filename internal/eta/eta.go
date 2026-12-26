// Package eta estimates delivery time for each order stage.
package eta

import "time"

const DefaultPrep = 15 * time.Minute

func Cooking(prepLeft, typicalTravel time.Duration) time.Duration {
	return max(prepLeft, 0) + typicalTravel
}

func Assigned(prepLeft, riderArrival, delivery time.Duration) time.Duration {
	return max(prepLeft, riderArrival, 0) + delivery
}

func ReadyNoRider(estimatedWait, travel time.Duration) time.Duration {
	return estimatedWait + travel
}

// Late is true when the ETA passes the promised time by over 5 minutes.
func Late(eta, promised time.Time) bool { return eta.Sub(promised) > 5*time.Minute }
