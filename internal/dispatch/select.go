// Package dispatch chooses riders. Postgres, not this package,
// guarantees there is no double assignment.
package dispatch

import (
	"slices"
	"time"
)

// SearchRadiiKM are tried in order until a rider is found.
var SearchRadiiKM = []float64{3, 5, 8}

const (
	MaxCandidates = 10
	OfferTTL      = 30 * time.Second

	// Batching limits.
	MaxRestaurantGapM = 500
	MaxAddedDelay     = 10 * time.Minute
)

type Candidate struct {
	ID         string
	Active     int // accepted, undelivered orders
	Reserved   int // reserved slots
	Capacity   int
	ETA        time.Duration // road time to restaurant
	Compatible bool          // passes CanBatch
}

// RushHour is true when more than 85% of online riders are busy.
func RushHour(online, busy int) bool {
	return online > 0 && busy*100 > online*85
}

// Choose expects online riders who have not let this offer expire.
// In rush hour any rider with a free slot qualifies, batchable first.
func Choose(cs []Candidate, rush bool) (Candidate, bool) {
	var free []Candidate
	for _, c := range cs {
		// Outside rush hour a busy rider needs a batchable order.
		if c.Reserved < c.Capacity && (rush || c.Active == 0 || c.Compatible) {
			free = append(free, c)
		}
	}
	if len(free) == 0 {
		return Candidate{}, false
	}
	// Rush: compatible batch first. Otherwise: idle first. Then quickest.
	preferred := func(c Candidate) bool {
		if rush {
			return c.Active > 0 && c.Compatible
		}
		return c.Active == 0
	}
	return slices.MinFunc(free, func(a, b Candidate) int {
		if preferred(a) != preferred(b) {
			if preferred(a) {
				return -1
			}
			return 1
		}
		return int(a.ETA - b.ETA)
	}), true
}

// CanBatch applies the batching limits.
func CanBatch(anyPickedUp bool, restaurantGapM float64, maxAddedDelay time.Duration) bool {
	return !anyPickedUp && restaurantGapM <= MaxRestaurantGapM && maxAddedDelay <= MaxAddedDelay
}
