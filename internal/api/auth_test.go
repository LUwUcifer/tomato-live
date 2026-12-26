package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"tomatolive/internal/config"
	"tomatolive/internal/memstore"
)

func TestAuthAndStatus(t *testing.T) {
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
	cid, cus := register("c@x.in", "customer")
	rid, res := register("r@x.in", "restaurant")

	if c, _ := call(h, "POST", "/api/auth/register", `{"email":"a@x.in","password":"password1","role":"admin"}`); c != 400 {
		t.Fatal("admin self-registered", c)
	}
	if c, _ := call(h, "POST", "/api/auth/login", `{"email":"C@x.in","password":"password1"}`); c != 200 {
		t.Fatal("login", c)
	}
	if c, _ := call(h, "POST", "/api/auth/login", `{"email":"c@x.in","password":"wrong-one"}`); c != 401 {
		t.Fatal("bad password", c)
	}
	if c, _ := call(h, "POST", "/api/orders", `{}`, "Authorization", res); c != 403 {
		t.Fatal("restaurant ordered", c)
	}

	store.PutOrder(memstore.Order{ID: "o1", Status: "PLACED", Total: 1, CustomerID: cid, RestaurantID: rid})
	set := func(token, status string) (int, string) {
		return call(h, "POST", "/api/orders/o1/status", `{"status":"`+status+`"}`, "Authorization", token)
	}
	if c, _ := set(res, "ACCEPTED"); c != 409 {
		t.Fatal("unpaid order accepted", c)
	}
	if err := store.Pay(context.Background(), "e1", "o1", 1); err != nil {
		t.Fatal(err)
	}
	if c, _ := set(cus, "ACCEPTED"); c != 403 {
		t.Fatal("customer accepted", c)
	}
	if c, body := set(res, "ACCEPTED"); c != 200 || !strings.Contains(body, `"time_updated":"`) {
		t.Fatal(c, body)
	}
	if c, _ := set(res, "ACCEPTED"); c != 409 {
		t.Fatal("repeat allowed", c)
	}
	if c, _ := set(cus, "CANCELLED"); c != 200 {
		t.Fatal("cancel in window", c)
	}
	if o, _, _ := store.Order(context.Background(), "o1"); !o.RefundNeeded {
		t.Fatal("no refund flag")
	}
}
