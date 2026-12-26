package pgstore_test

// These tests need real servers and wipe them:
//
//	TEST_DATABASE_URL=postgres://... TEST_REDIS_ADDR=localhost:6379 go test ./internal/pgstore/

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"tomatolive/internal/api"
	"tomatolive/internal/config"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
	"tomatolive/internal/payment"
	"tomatolive/internal/pgstore"
)

var ctx = context.Background()

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func open(t *testing.T) *pgstore.Store {
	url, addr := os.Getenv("TEST_DATABASE_URL"), os.Getenv("TEST_REDIS_ADDR")
	if url == "" || addr == "" {
		t.Skip("set TEST_DATABASE_URL and TEST_REDIS_ADDR")
	}
	c := must(pgx.Connect(ctx, url))
	defer c.Close(ctx)
	must(c.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`))
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	defer rdb.Close()
	must(rdb.FlushDB(ctx).Result())
	s := must(pgstore.Open(ctx, url, addr))
	t.Cleanup(s.Close)
	must(pgstore.Open(ctx, url, addr)).Close() // migrating twice is safe
	return s
}

type world struct {
	s                    *pgstore.Store
	customer, restaurant model.Actor
}

func newWorld(t *testing.T) world {
	s := open(t)
	return world{s,
		must(s.AddActor(ctx, model.Actor{Role: "customer"})),
		must(s.AddActor(ctx, model.Actor{Role: "restaurant", Lat: 28.55, Lng: 77.55,
			Menu: map[string]int64{"1": 100}}))}
}

func (w world) rider(now time.Time) string {
	a := must(w.s.AddActor(ctx, model.Actor{Role: "rider", Capacity: 2}))
	must(w.s.Ping(ctx, a.ID, 28.551, 77.551, now))
	return a.ID
}

func (w world) create(key string) (model.Order, error) {
	now := time.Now().UTC()
	return w.s.CreateOrder(ctx, key, "h", model.Order{Status: order.Placed, CustomerID: w.customer.ID,
		RestaurantID: w.restaurant.ID, Lat: 28.56, Lng: 77.56, PlacedAt: now, TimeUpdated: now},
		[]model.Item{{MenuItemID: "1", Quantity: 2}})
}

func (w world) set(id string, status order.Status) model.Order {
	return must(w.s.UpdateOrder(ctx, id, "", func(o *model.Order) error {
		o.Status, o.TimeUpdated = status, time.Now()
		if status == order.Ready {
			o.WaitSince = time.Now()
		}
		return nil
	}))
}

// parallel counts how many of n simultaneous calls return true.
func parallel(n int, fn func(int) bool) int {
	var (
		wg    sync.WaitGroup
		wins  atomic.Int32
		start = make(chan struct{})
	)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if fn(i) {
				wins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	return int(wins.Load())
}

func TestIdempotentCreateAndPayment(t *testing.T) {
	w := newWorld(t)
	ids := make([]string, 20)
	parallel(20, func(i int) bool { ids[i] = must(w.create("k")).ID; return true })
	for _, id := range ids {
		if id != ids[0] {
			t.Fatal("duplicate orders", ids)
		}
	}
	if _, err := w.s.CreateOrder(ctx, "k", "other", model.Order{CustomerID: w.customer.ID}, nil); !errors.Is(err, model.ErrKeyReused) {
		t.Fatal(err)
	}
	if ok := parallel(20, func(int) bool { return w.s.Pay(ctx, "e1", ids[0], 200) == nil }); ok != 20 {
		t.Fatal("duplicate webhooks failed", ok)
	}
	if err := w.s.Pay(ctx, "e2", ids[0], 1); !errors.Is(err, model.ErrAmount) {
		t.Fatal(err)
	}
}

func TestOneOfferPerOrderAndRider(t *testing.T) {
	w := newWorld(t)
	now := time.Now()
	o := must(w.create("a"))
	w.set(o.ID, order.Ready)
	riders := make([]string, 10)
	for i := range riders {
		riders[i] = w.rider(now)
	}
	if n := parallel(10, func(i int) bool { return must(w.s.Reserve(ctx, o.ID, riders[i], false, now, time.Minute)) }); n != 1 {
		t.Fatal("offers for one order:", n)
	}

	orders := make([]string, 10)
	for i := range orders {
		orders[i] = must(w.create("b" + string(rune('a'+i)))).ID
		w.set(orders[i], order.Ready)
	}
	free := w.rider(now)
	if n := parallel(10, func(i int) bool { return must(w.s.Reserve(ctx, orders[i], free, false, now, time.Minute)) }); n != 1 {
		t.Fatal("offers for one rider:", n)
	}
}

func TestLateAcceptFreesTheSlot(t *testing.T) {
	w := newWorld(t)
	now := time.Now()
	o := must(w.create("a"))
	w.set(o.ID, order.Ready)
	r := w.rider(now)
	must(w.s.Reserve(ctx, o.ID, r, false, now, 30*time.Second))
	offer := must(w.s.Offers(ctx, r))[0].ID
	if _, err := w.s.Accept(ctx, offer, r, now.Add(31*time.Second)); !errors.Is(err, model.ErrOffer) {
		t.Fatal("late accept", err)
	}
	if err := w.s.Sweep(ctx, now.Add(31*time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := must(w.s.Riders(ctx, o.ID, now)).Riders; len(got) != 0 {
		t.Fatal("rider offered the same order again")
	}
	next := must(w.create("b"))
	w.set(next.ID, order.Ready)
	if !must(w.s.Reserve(ctx, next.ID, r, false, now, time.Minute)) {
		t.Fatal("slot not released")
	}
}

func TestAcceptDeliverAndOffline(t *testing.T) {
	w := newWorld(t)
	now := time.Now()
	r := w.rider(now)
	assign := func(key string) (string, string) {
		o := must(w.create(key))
		w.set(o.ID, order.Ready)
		if got := must(w.s.Riders(ctx, o.ID, now)).Riders; len(got) != 1 {
			t.Fatal("free riders", got)
		}
		must(w.s.Reserve(ctx, o.ID, r, false, now, time.Minute))
		offer := must(w.s.Offers(ctx, r))[0].ID
		if n := parallel(5, func(int) bool { _, err := w.s.Accept(ctx, offer, r, now); return err == nil }); n != 5 {
			t.Fatal("winner repeats", n)
		}
		return o.ID, offer
	}

	id, offer := assign("a")
	w.set(id, order.PickedUp)
	w.set(id, order.Delivered)
	must(w.s.Accept(ctx, offer, r, now))

	id, offer = assign("b") // the slot came back after delivery
	later := now.Add(2 * time.Minute)
	for range 2 { // the second sweep must not release or alert again
		if err := w.s.Sweep(ctx, later); err != nil {
			t.Fatal(err)
		}
	}
	o, _, _ := w.s.Order(ctx, id)
	if o.RiderID != "" || len(must(w.s.Alerts(ctx))) != 1 {
		t.Fatal(o.RiderID, must(w.s.Alerts(ctx)))
	}
	if _, err := w.s.Accept(ctx, offer, r, now); !errors.Is(err, model.ErrOffer) {
		t.Fatal("closed offer accepted", err)
	}
	if err := w.s.Sweep(ctx, now.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if o, _, _ = w.s.Order(ctx, id); o.Status != order.Cancelled {
		t.Fatal(o.Status)
	}
}

func TestTickets(t *testing.T) {
	s := open(t)
	id := s.Issue("1", time.Now())
	if s.Redeem(id, "2", time.Now()) || !s.Redeem(id, "1", time.Now()) || s.Redeem(id, "1", time.Now()) {
		t.Fatal("ticket misuse")
	}
}

func TestHTTPContract(t *testing.T) {
	s := open(t)
	const secret = "whsec_aiopen_r2_test"
	h := api.Router(config.Config{JWTSecret: "j", WebhookSecret: secret, EvalHooks: true}, s)
	call := func(method, path, body string, hdr ...string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	code, body := call("POST", "/api/eval/actors",
		`{"riders":1,"restaurants":2,"customers":1,"near":{"lat":28.55,"lng":77.55}}`)
	type actor struct{ ID, Token string }
	var a struct{ Riders, Restaurants, Customers []actor }
	if code != http.StatusOK || json.Unmarshal([]byte(body), &a) != nil {
		t.Fatal(code, body)
	}
	cus := "Bearer " + a.Customers[0].Token
	req := `{"restaurant_id":"` + a.Restaurants[1].ID + `","items":[{"menu_item_id":"1","quantity":2}],"location":{"lat":28.56,"lng":77.56}}`
	create := func() (int, string) {
		return call("POST", "/api/orders", req, "Authorization", cus, "Idempotency-Key", "k")
	}
	code, first := create()
	var o struct{ ID string }
	if code != 201 || json.Unmarshal([]byte(first), &o) != nil {
		t.Fatal(code, first)
	}
	if _, again := create(); again != first {
		t.Fatal("repeat differs", first, again)
	}
	if _, got := call("GET", "/api/orders/"+o.ID, "", "Authorization", cus); got != first {
		t.Fatal("read differs", first, got)
	}
	pay := `{"id":"e","type":"payment.succeeded","data":{"order_id":"` + o.ID + `","amount":20000}}`
	if c, b := call("POST", "/api/payments/webhook", pay, "X-Signature", payment.Header(secret, time.Now(), []byte(pay))); c != 200 {
		t.Fatal(c, b)
	}
	if c, b := call("POST", "/api/orders/"+o.ID+"/status", `{"status":"ACCEPTED"}`,
		"Authorization", "Bearer "+a.Restaurants[1].Token); c != 200 {
		t.Fatal(c, b)
	}
}
