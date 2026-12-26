package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"tomatolive/internal/config"
	"tomatolive/internal/dispatch"
	"tomatolive/internal/memstore"
	"tomatolive/internal/payment"
	"tomatolive/internal/routing"
)

type straightLine struct{}

func (straightLine) TravelTime(_ context.Context, a, b routing.Point) (time.Duration, error) {
	return routing.Fallback(a, b), nil
}

func TestOrderFlow(t *testing.T) {
	store := memstore.New()
	h := Router(config.Config{JWTSecret: "j", WebhookSecret: secret, EvalHooks: true}, store)
	engine := dispatch.Engine{Store: store, Router: straightLine{}}

	_, body := call(h, "POST", "/api/eval/actors",
		`{"riders":2,"restaurants":1,"customers":1,"near":{"lat":28.55,"lng":77.55}}`)
	type act struct{ ID, Token string }
	var a struct{ Riders, Restaurants, Customers []act }
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	cus, res := "Bearer "+a.Customers[0].Token, "Bearer "+a.Restaurants[0].Token

	req := `{"restaurant_id":"` + a.Restaurants[0].ID + `","items":[{"menu_item_id":"1","quantity":2}],"location":{"lat":28.56,"lng":77.56}}`
	create := func(b string) (int, string) {
		return call(h, "POST", "/api/orders", b, "Authorization", cus, "Idempotency-Key", "k1")
	}
	code, first := create(req)
	var o struct {
		ID    string
		Total int
	}
	if code != 201 || json.Unmarshal([]byte(first), &o) != nil || o.Total != 20000 {
		t.Fatal(code, first)
	}
	if _, again := create(req); again != first {
		t.Fatal("repeat differs", again)
	}
	if c, _ := create(req + " "); c != 409 {
		t.Fatal("key reuse", c)
	}

	pay := `{"id":"e1","type":"payment.succeeded","data":{"order_id":"` + o.ID + `","amount":20000}}`
	if c, b := call(h, "POST", "/api/payments/webhook", pay, "X-Signature", payment.Header(secret, time.Now(), []byte(pay))); c != 200 {
		t.Fatal(c, b)
	}
	status := func(token, s string) {
		if c, b := call(h, "POST", "/api/orders/"+o.ID+"/status", `{"status":"`+s+`"}`, "Authorization", token); c != 200 {
			t.Fatal(s, c, b)
		}
	}
	status(res, "ACCEPTED")
	status(res, "READY")

	for _, r := range a.Riders {
		if c, b := call(h, "POST", "/api/riders/"+r.ID+"/location", `{"lat":28.55,"lng":77.55}`, "Authorization", "Bearer "+r.Token); c != 204 {
			t.Fatal(c, b)
		}
	}
	engine.Tick(context.Background(), time.Now())

	var winner, offer string
	for _, r := range a.Riders {
		if got, _ := store.Offers(context.Background(), r.ID); len(got) == 1 {
			if winner != "" {
				t.Fatal("two pending offers")
			}
			winner, offer = r.ID, got[0].ID
		}
	}
	if winner == "" {
		t.Fatal("no offer")
	}
	var token string
	for _, r := range a.Riders {
		if r.ID == winner {
			token = "Bearer " + r.Token
		}
	}
	accept := func() (int, string) {
		return call(h, "POST", "/api/riders/"+winner+"/offers/"+offer+"/accept", "", "Authorization", token)
	}
	for range 2 {
		if c, b := accept(); c != 200 {
			t.Fatal(c, b)
		}
	}
	status(token, "PICKED_UP")
	status(token, "DELIVERED")
	if _, b := call(h, "GET", "/api/orders/"+o.ID, "", "Authorization", cus); !strings.Contains(b, "DELIVERED") {
		t.Fatal(b)
	}
}

func TestLateAcceptAndTimeout(t *testing.T) {
	store := memstore.New()
	rider, _ := store.AddActor(context.Background(), memstore.Actor{Role: "rider", Capacity: 2})
	now := time.Now()
	store.PutOrder(memstore.Order{ID: "o1", Status: "READY", WaitSince: now})
	store.Ping(context.Background(), rider.ID, 0, 0, now)
	store.Reserve(context.Background(), "o1", rider.ID, false, now, 30*time.Second)
	offers, _ := store.Offers(context.Background(), rider.ID)
	id := offers[0].ID
	if _, err := store.Accept(context.Background(), id, rider.ID, now.Add(31*time.Second)); err != memstore.ErrOffer {
		t.Fatal("late accept", err)
	}
	store.Sweep(context.Background(), now.Add(10*time.Minute))
	if o, _, _ := store.Order(context.Background(), "o1"); o.Status != "CANCELLED" {
		t.Fatal(o.Status)
	}
}
