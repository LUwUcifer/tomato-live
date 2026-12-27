package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"tomatolive/internal/payment"
	"tomatolive/internal/routing"
)

type actor struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type actors struct {
	Riders      []actor `json:"riders"`
	Restaurants []actor `json:"restaurants"`
	Customers   []actor `json:"customers"`
}

type job struct {
	restaurant   actor
	pickup, drop routing.Point
}

type sim struct {
	options
	c     client
	check *checker
	jobs  sync.Map // order ID to job
}

// near picks a point within km of p.
func near(p routing.Point, km float64) routing.Point {
	r, a := km*math.Sqrt(rand.Float64())/111, rand.Float64()*2*math.Pi
	return routing.Point{Lat: p.Lat + r*math.Sin(a), Lng: p.Lng + r*math.Cos(a)/math.Cos(p.Lat*math.Pi/180)}
}

func (s *sim) create(ctx context.Context, at routing.Point, riders, restaurants, customers int) (actors, error) {
	var out actors
	code, err := s.c.call(ctx, "POST", "/api/eval/actors", "", jsonBody(map[string]any{
		"riders": riders, "restaurants": restaurants, "customers": customers,
		"near": map[string]float64{"lat": at.Lat, "lng": at.Lng}, "rider_capacity": s.capacity,
	}), &out)
	if err == nil && code != http.StatusOK {
		err = fmt.Errorf("status %d (is ENABLE_EVAL_HOOKS=true?)", code)
	}
	return out, err
}

func run(o options) (report, error) {
	ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
	defer cancel()
	s := &sim{options: o, c: newClient(o.base), check: newChecker(o.capacity)}
	centre := routing.Point{Lat: o.lat, Lng: o.lng}

	// Few orders per customer keeps us under the order rate limit.
	people, err := s.create(ctx, centre, o.riders, 0, max(1, o.orders/5))
	if err != nil {
		return report{}, fmt.Errorf("create actors: %w", err)
	}
	// The hook puts everyone at one point, so each restaurant gets its own call.
	var shops []job
	for range o.restaurants {
		at := near(centre, 2)
		a, err := s.create(ctx, at, 0, 1, 0)
		if err != nil {
			return report{}, fmt.Errorf("create restaurant: %w", err)
		}
		shops = append(shops, job{restaurant: a.Restaurants[0], pickup: at})
	}

	riderCtx, stopRiders := context.WithCancel(ctx)
	var riders, orders, trackers sync.WaitGroup
	for _, a := range people.Riders {
		riders.Add(1)
		r := &rider{sim: s, actor: a, pos: near(centre, 2.5), seen: map[string]time.Time{}}
		go func() { defer riders.Done(); r.run(riderCtx) }()
	}
	time.Sleep(2 * time.Second) // let every rider ping once
	log.Printf("%d riders online, placing %d orders over %s", o.riders, o.orders, o.window)

	start := time.Now()
	for i := range o.orders {
		shop := shops[rand.IntN(len(shops))]
		shop.drop = near(shop.pickup, 2)
		customer := people.Customers[i%len(people.Customers)]
		orders.Add(1)
		go func() {
			defer orders.Done()
			select {
			case <-ctx.Done():
				return
			case <-time.After(o.window * time.Duration(i) / time.Duration(o.orders)):
			}
			id, total, ok := s.place(ctx, customer, shop)
			if !ok {
				return
			}
			if i < o.track {
				trackers.Add(1)
				go func() { defer trackers.Done(); s.follow(ctx, customer, id) }()
			}
			s.cook(ctx, shop.restaurant, id, total, i)
		}()
	}

	progress := time.NewTicker(10 * time.Second)
	defer progress.Stop()
	for done := false; !done; {
		select {
		case <-ctx.Done():
			done = true
		case <-progress.C:
			s.check.mu.Lock()
			n := s.check.counts["delivered"]
			s.check.mu.Unlock()
			log.Printf("delivered %d/%d", n, o.orders)
		case <-time.After(200 * time.Millisecond):
			s.check.mu.Lock()
			done = s.check.counts["delivered"] >= o.orders
			s.check.mu.Unlock()
		}
	}
	took := time.Since(start)
	// Give tracking sockets time to see the last status.
	finished := make(chan struct{})
	go func() { trackers.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(20 * time.Second):
	}
	stopRiders()
	cancel()
	orders.Wait()
	riders.Wait()
	trackers.Wait()
	return s.check.report(o, took), nil
}

// place creates an order, then repeats the request to check idempotency.
func (s *sim) place(ctx context.Context, customer actor, j job) (string, int64, bool) {
	body := jsonBody(map[string]any{
		"restaurant_id": j.restaurant.ID,
		"items":         []map[string]any{{"menu_item_id": "1", "quantity": 1}},
		"location":      map[string]float64{"lat": j.drop.Lat, "lng": j.drop.Lng},
	})
	key := fmt.Sprintf("sim-%d-%d", rand.Uint64(), rand.Uint64())
	var first, again struct {
		ID    string `json:"id"`
		Total int64  `json:"total"`
	}
	code, err := s.c.call(ctx, "POST", "/api/orders", customer.Token, body, &first, "Idempotency-Key", key)
	if err != nil || code != http.StatusCreated {
		s.check.fail("create order: status %d, %v", code, err)
		return "", 0, false
	}
	s.jobs.Store(first.ID, j)
	code, err = s.c.call(ctx, "POST", "/api/orders", customer.Token, body, &again, "Idempotency-Key", key)
	if err != nil || code >= 300 || again.ID != first.ID {
		s.check.fail("repeated create of order %s: status %d, id %q, %v", first.ID, code, again.ID, err)
	}
	return first.ID, first.Total, true
}

// cook pays for the order and plays the restaurant.
func (s *sim) cook(ctx context.Context, restaurant actor, id string, total int64, i int) {
	body := jsonBody(map[string]any{"id": fmt.Sprintf("evt-%s-%d", id, rand.Uint64()),
		"type": payment.Succeeded, "data": map[string]any{"order_id": id, "amount": total}})
	webhook := func(secret string, want int) bool {
		code, err := s.c.call(ctx, "POST", "/api/payments/webhook", "", body, nil,
			"X-Signature", payment.Header(secret, time.Now(), body))
		if err != nil || code != want {
			s.check.fail("webhook for order %s: status %d, want %d, %v", id, code, want, err)
			return false
		}
		return true
	}
	if i%20 == 0 && webhook("wrong-secret", http.StatusUnauthorized) {
		s.check.count("forged webhooks rejected")
	}
	if !webhook(s.secret, http.StatusOK) {
		return
	}
	if i%10 == 0 && webhook(s.secret, http.StatusOK) {
		s.check.count("replayed webhooks ignored")
	}
	status := func(to string) bool {
		code, err := s.c.call(ctx, "POST", "/api/orders/"+id+"/status", restaurant.Token,
			jsonBody(map[string]string{"status": to}), nil)
		if err != nil || code != http.StatusOK {
			s.check.fail("order %s to %s: status %d, %v", id, to, code, err)
			return false
		}
		return true
	}
	if !status("ACCEPTED") {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(s.prep):
	}
	s.check.ready(id) // before the call: dispatch can beat the response
	status("READY")
}

// follow reads one tracking socket until the server closes it.
func (s *sim) follow(ctx context.Context, customer actor, id string) {
	c, _, err := websocket.Dial(ctx, s.c.base+"/api/orders/"+id+"/track", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + customer.Token}},
	})
	if err != nil {
		if ctx.Err() == nil {
			s.check.fail("track order %s: %v", id, err)
		}
		return
	}
	defer c.CloseNow()
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				s.check.count("tracking sockets closed normally")
			} else if ctx.Err() == nil {
				s.check.fail("tracking order %s: %v", id, err)
			}
			return
		}
		var m struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(b, &m) == nil {
			s.check.count("tracking " + m.Type + " messages")
		}
	}
}
