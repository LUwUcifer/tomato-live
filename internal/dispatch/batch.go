package dispatch

import (
	"math"
	"time"

	"tomatolive/internal/model"
	"tomatolive/internal/routing"
)

// gapM is the straight-line distance between two restaurants in metres.
func gapM(a, b routing.Point) float64 { return routing.DistanceKM(a, b) * 1000 }

// delayTrips lists the journeys addedDelay needs.
func delayTrips(from routing.Point, held, next model.Leg) []routing.Trip {
	legs := [2]model.Leg{held, next}
	var out []routing.Trip
	for i, l := range legs {
		other := legs[1-i]
		out = append(out,
			routing.Trip{From: from, To: l.Pickup},
			routing.Trip{From: l.Pickup, To: l.Drop},
			routing.Trip{From: l.Pickup, To: other.Pickup},
			routing.Trip{From: l.Pickup, To: other.Drop},
			routing.Trip{From: l.Drop, To: other.Drop})
	}
	return out
}

// addedDelay is how much later the worse-off customer is served if a rider
// at from carries both orders, using the best route that collects both
// before delivering either. Each customer is compared with the rider going
// straight to their restaurant and then to them.
func addedDelay(times map[routing.Trip]time.Duration, from routing.Point, held, next model.Leg) time.Duration {
	legs := [2]model.Leg{held, next}
	t := func(a, b routing.Point) time.Duration { return times[routing.Trip{From: a, To: b}] }

	best := time.Duration(math.MaxInt64)
	for first := range 2 { // which order is collected first
		for drop := range 2 { // which is delivered first
			p, q := legs[first], legs[1-first]
			x, y := legs[drop], legs[1-drop]
			var arrive [2]time.Duration
			arrive[drop] = t(from, p.Pickup) + t(p.Pickup, q.Pickup) + t(q.Pickup, x.Drop)
			arrive[1-drop] = arrive[drop] + t(x.Drop, y.Drop)
			worst := time.Duration(math.MinInt64)
			for i, l := range legs {
				worst = max(worst, arrive[i]-t(from, l.Pickup)-t(l.Pickup, l.Drop))
			}
			best = min(best, worst)
		}
	}
	return best
}
