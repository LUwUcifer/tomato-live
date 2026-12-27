package main

import (
	"context"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"

	"tomatolive/internal/routing"
)

type carried struct {
	id     string
	picked bool
}

// rider is one goroutine, so its view of what it holds is exact.
type rider struct {
	*sim
	actor
	pos     routing.Point
	roam    routing.Point // where an idle rider is heading
	bag     []carried
	seen    map[string]time.Time // ignored offers
	pinged  time.Time
	stepped time.Time
}

func (r *rider) run(ctx context.Context) {
	select { // spread the pings out
	case <-ctx.Done():
		return
	case <-time.After(rand.N(time.Second)):
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	r.stepped = time.Now()
	for {
		r.move(ctx)
		// The first ping is immediate, then every 5 s as in the brief.
		if time.Since(r.pinged) >= 4900*time.Millisecond {
			r.ping(ctx)
		}
		r.offers(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *rider) ping(ctx context.Context) {
	code, err := r.c.call(ctx, "POST", "/api/riders/"+r.ID+"/location", r.Token,
		jsonBody(map[string]float64{"lat": r.pos.Lat, "lng": r.pos.Lng}), nil)
	switch {
	case ctx.Err() != nil:
	case err != nil || code != http.StatusNoContent:
		r.check.count("failed pings")
	default:
		r.pinged = time.Now()
		r.check.count("location pings")
	}
}

// head moves towards target by up to step km and reports arrival.
func (r *rider) head(target routing.Point, step float64) bool {
	if d := routing.DistanceKM(r.pos, target); d > step {
		r.pos.Lat += (target.Lat - r.pos.Lat) * step / d
		r.pos.Lng += (target.Lng - r.pos.Lng) * step / d
		return false
	}
	r.pos = target
	return true
}

// move heads for the next pickup, then the drop-offs. An idle rider
// cruises between random points, slowly enough to stay a fair candidate.
func (r *rider) move(ctx context.Context) {
	step := r.speed * time.Since(r.stepped).Seconds() / 1000 // km
	r.stepped = time.Now()
	if len(r.bag) == 0 {
		if r.roam == (routing.Point{}) || r.head(r.roam, step/5) {
			r.roam = near(routing.Point{Lat: r.lat, Lng: r.lng}, 2.5)
		}
		return
	}
	i := slices.IndexFunc(r.bag, func(c carried) bool { return !c.picked })
	next := max(i, 0)
	v, ok := r.jobs.Load(r.bag[next].id)
	if !ok {
		return
	}
	target, to := v.(job).drop, "DELIVERED"
	if !r.bag[next].picked {
		target, to = v.(job).pickup, "PICKED_UP"
	}
	if !r.head(target, step) {
		return
	}
	id := r.bag[next].id
	code, err := r.c.call(ctx, "POST", "/api/orders/"+id+"/status", r.Token,
		jsonBody(map[string]string{"status": to}), nil)
	switch {
	case err != nil || ctx.Err() != nil: // try again next tick
	case code == http.StatusOK && to == "PICKED_UP":
		r.bag[next].picked = true
	case code == http.StatusOK:
		r.bag = slices.Delete(r.bag, next, next+1)
		r.check.released(id, r.ID, true)
	case code == http.StatusForbidden || code == http.StatusConflict:
		// The server took the order back, for example after silence.
		r.bag = slices.Delete(r.bag, next, next+1)
		r.check.released(id, r.ID, false)
	}
}

func (r *rider) offers(ctx context.Context) {
	var out struct {
		Offers []struct {
			OfferID string `json:"offer_id"`
			OrderID string `json:"order_id"`
		} `json:"offers"`
	}
	code, err := r.c.call(ctx, "GET", "/api/riders/"+r.ID+"/offers", r.Token, nil, &out)
	if err != nil || code != http.StatusOK {
		if ctx.Err() == nil {
			r.check.count("failed offer polls")
		}
		return
	}
	accept := func(offer string) (int, error) {
		return r.c.call(ctx, "POST", "/api/riders/"+r.ID+"/offers/"+offer+"/accept", r.Token, nil, nil)
	}
	// Offers we ignored must be refused once their 30 s are over.
	for offer, at := range r.seen {
		if !at.IsZero() && time.Since(at) > 31*time.Second {
			if code, err := accept(offer); err == nil {
				if code == http.StatusConflict {
					r.check.count("late accepts rejected")
				} else {
					r.check.fail("late accept of offer %s returned %d", offer, code)
				}
				r.seen[offer] = time.Time{} // checked
			}
		}
	}
	for _, f := range out.Offers {
		if _, ignored := r.seen[f.OfferID]; ignored {
			continue
		}
		if rand.Float64() < r.ignore {
			r.seen[f.OfferID] = time.Now()
			r.check.count("offers ignored")
			continue
		}
		// Some riders tap twice: both calls must succeed or both fail.
		codes := make([]int, 1)
		if rand.IntN(10) == 0 {
			codes = make([]int, 2)
		}
		var wg sync.WaitGroup
		for i := range codes {
			wg.Add(1)
			go func() { defer wg.Done(); codes[i], _ = accept(f.OfferID) }()
		}
		wg.Wait()
		switch {
		case slices.Contains(codes, http.StatusOK):
			r.check.assigned(f.OrderID, r.ID)
			if !slices.ContainsFunc(r.bag, func(c carried) bool { return c.id == f.OrderID }) {
				r.bag = append(r.bag, carried{id: f.OrderID})
			}
			if len(codes) == 2 {
				if codes[0] != codes[1] {
					r.check.fail("repeated accept of offer %s: %v", f.OfferID, codes)
				} else {
					r.check.count("repeated accepts succeeded")
				}
			}
		case codes[0] == http.StatusConflict:
			r.check.count("accepts refused (409)")
		}
	}
}
