package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tomatolive/internal/config"
	"tomatolive/internal/memstore"
	"tomatolive/internal/payment"
)

const secret = "whsec_aiopen_r2_test"

func call(h http.Handler, method, path, body string, hdr ...string) (int, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, strings.TrimSpace(w.Body.String())
}

func TestContract(t *testing.T) {
	store := memstore.New()
	h := Router(config.Config{JWTSecret: "j", WebhookSecret: secret, EvalHooks: true}, store)

	code, body := call(h, "POST", "/api/eval/actors",
		`{"riders":1,"restaurants":1,"customers":1,"near":{"lat":28.5,"lng":77.5},"rider_capacity":2}`)
	var a struct {
		Riders, Restaurants, Customers []struct {
			ID, Token string
			Capacity  int
		}
	}
	if code != 200 || json.Unmarshal([]byte(body), &a) != nil ||
		len(a.Riders) != 1 || a.Riders[0].Capacity != 2 || len(a.Customers) != 1 {
		t.Fatal(code, body)
	}

	rid, cus := a.Riders[0], a.Customers[0]
	path := "/api/riders/" + rid.ID + "/offers"
	if _, body = call(h, "GET", path, "", "Authorization", "Bearer "+rid.Token); body != `{"offers":[]}` {
		t.Fatal(body)
	}
	store.AddOffer(memstore.Offer{ID: "f1", OrderID: "o1", RiderID: rid.ID,
		Status: memstore.OfferPending, Expires: time.Now().Add(time.Minute)})
	if _, body = call(h, "GET", path, "", "Authorization", "Bearer "+rid.Token); body != `{"offers":[{"offer_id":"f1","order_id":"o1"}]}` {
		t.Fatal(body)
	}
	if code, _ = call(h, "GET", path, "", "Authorization", "Bearer "+cus.Token); code != 403 {
		t.Fatal("customer read offers", code)
	}

	store.PutOrder(memstore.Order{ID: "o1", Status: "PLACED", Total: 500, CustomerID: cus.ID})
	if _, body = call(h, "GET", "/api/orders/o1", "", "Authorization", "Bearer "+cus.Token); body != `{"id":"o1","status":"PLACED","total":500}` {
		t.Fatal(body)
	}

	pay := func(event string, amount string) int {
		b := `{"id":"` + event + `","type":"payment.succeeded","data":{"order_id":"o1","amount":` + amount + `}}`
		c, _ := call(h, "POST", "/api/payments/webhook", b, "X-Signature", payment.Header(secret, time.Now(), []byte(b)))
		return c
	}
	if c := pay("e1", "1"); c != 400 {
		t.Fatal("wrong amount", c)
	}
	if pay("e2", "500") != 200 || pay("e2", "500") != 200 {
		t.Fatal("payment or duplicate failed")
	}
	if o, _, _ := store.Order(context.Background(), "o1"); !o.Paid {
		t.Fatal("not paid")
	}
	if c, _ := call(h, "POST", "/api/payments/webhook", `{}`, "X-Signature", "t=1,v1=00"); c != 401 {
		t.Fatal("forged accepted", c)
	}
}

func TestEvalHooksOffByDefault(t *testing.T) {
	h := Router(config.Config{JWTSecret: "j"}, memstore.New())
	if c, _ := call(h, "POST", "/api/eval/actors", `{}`); c != 404 {
		t.Fatal(c)
	}
}
