package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"tomatolive/internal/config"
	"tomatolive/internal/memstore"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
)

func TestRestaurantSetupAndUnpaidTimeout(t *testing.T) {
	store := memstore.New()
	h := Router(config.Config{JWTSecret: "j"}, store)
	register := func(email, role string) (string, string) {
		code, body := call(h, "POST", "/api/auth/register",
			`{"email":"`+email+`","password":"password1","role":"`+role+`"}`)
		var out struct {
			Token string
			User  struct{ ID string }
		}
		if code != 201 || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatal(code, body)
		}
		return out.User.ID, "Bearer " + out.Token
	}
	rid, rest := register("r@example.com", "restaurant")
	_, other := register("o@example.com", "restaurant")
	_, customer := register("c@example.com", "customer")
	base := "/api/restaurants/" + rid
	want := func(code int, method, path, body, token string) string {
		got, out := call(h, method, path, body, "Authorization", token)
		if got != code {
			t.Fatal(method, path, got, out)
		}
		return out
	}
	item := `{"name":"Dosa","price":12000}`
	want(404, "GET", base+"/menu", "", customer)
	want(409, "PUT", base+"/menu/1", item, rest) // no location yet
	want(403, "PUT", base+"/location", `{"lat":28.55,"lng":77.55}`, other)
	want(403, "PUT", base+"/location", `{"lat":28.55,"lng":77.55}`, customer)
	want(400, "PUT", base+"/location", `{"lat":99,"lng":77.55}`, rest)
	want(204, "PUT", base+"/location", `{"lat":28.55,"lng":77.55}`, rest)
	want(400, "PUT", base+"/menu/01", item, rest)
	want(400, "PUT", base+"/menu/1", `{"name":"Dosa","price":0}`, rest)
	want(200, "PUT", base+"/menu/1", item, rest)
	if out := want(200, "GET", base+"/menu", "", customer); out != `{"items":[{"menu_item_id":"1","name":"Dosa","price":12000}]}` {
		t.Fatal(out)
	}

	code, body := call(h, "POST", "/api/orders",
		`{"restaurant_id":"`+rid+`","items":[{"menu_item_id":"1","quantity":2}],"location":{"lat":28.56,"lng":77.56}}`,
		"Authorization", customer, "Idempotency-Key", "k")
	var o struct {
		ID    string
		Total int64
	}
	if code != 201 || json.Unmarshal([]byte(body), &o) != nil || o.Total != 24000 {
		t.Fatal(code, body)
	}
	status := func(after time.Duration) order.Status {
		if err := store.Sweep(context.Background(), time.Now().Add(after)); err != nil {
			t.Fatal(err)
		}
		got, _, _ := store.Order(context.Background(), o.ID)
		return got.Status
	}
	if s := status(model.UnpaidFor - time.Minute); s != order.Placed {
		t.Fatal("cancelled early", s)
	}
	if s := status(model.UnpaidFor + time.Minute); s != order.Cancelled {
		t.Fatal("not cancelled", s)
	}
}
