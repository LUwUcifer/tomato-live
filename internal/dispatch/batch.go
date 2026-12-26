package dispatch

import (
	"context"
	"math"
	"sync"
	"time"

	"tomatolive/internal/model"
	"tomatolive/internal/routing"
)

// gapM is the straight-line distance between two restaurants in metres.
func gapM(a, b routing.Point) float64 { return routing.DistanceKM(a, b) * 1000 }

// addedDelay is how much later the worse-off customer is served if a rider
// at from carries both orders, using the best route that collects both
// before delivering either. Each customer is compared with the rider going
// straight to their restaurant and then to them.
func (e Engine) addedDelay(ctx context.Context, from routing.Point, held, next model.Leg) time.Duration {
	type pair struct{ a, b routing.Point }
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		times = map[pair]time.Duration{}
	)
	ask := func(a, b routing.Point) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := e.Router.TravelTime(ctx, a, b)
			if err != nil {
				d = routing.Fallback(a, b)
			}
			mu.Lock()
			defer mu.Unlock()
			times[pair{a, b}] = d
		}()
	}
	legs := [2]model.Leg{held, next}
	for i, l := range legs {
		other := legs[1-i]
		ask(from, l.Pickup)
		ask(l.Pickup, l.Drop)
		ask(l.Pickup, other.Pickup)
		ask(l.Pickup, other.Drop)
		ask(l.Drop, other.Drop)
	}
	wg.Wait()
	t := func(a, b routing.Point) time.Duration { return times[pair{a, b}] }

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
