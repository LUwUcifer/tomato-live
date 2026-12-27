package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tomatolive/internal/auth"
	"tomatolive/internal/config"
	"tomatolive/internal/memstore"
)

func supportWorld(t *testing.T, cfg config.Config) (http.Handler, string) {
	store := memstore.New()
	rest, _ := store.AddActor(context.Background(), memstore.Actor{Role: auth.Restaurant, Lat: 28.55, Lng: 77.55})
	long := time.Now().Add(-2 * time.Hour)
	store.PutOrder(memstore.Order{ID: "o", Status: "READY", Paid: true, CustomerID: "c", RestaurantID: rest.ID,
		Lat: 28.56, Lng: 77.56, PlacedAt: long, AcceptedAt: long, PromisedAt: long.Add(30 * time.Minute)})
	cfg.JWTSecret, cfg.OSRMURL = "j", "http://127.0.0.1:1"
	return Router(cfg, store), "Bearer " + token("c", auth.Customer)
}

type reply struct {
	Answer, Source string
	Facts          struct {
		Status      string
		Late        bool
		DelayReason string `json:"delay_reason"`
	}
}

func ask(t *testing.T, h http.Handler, tok, body string) (int, reply) {
	code, out := call(h, "POST", "/api/support/ask", body, "Authorization", tok)
	var r reply
	if code == 200 && json.Unmarshal([]byte(out), &r) != nil {
		t.Fatal(out)
	}
	return code, r
}

func TestSupportTemplateOwnershipAndDelays(t *testing.T) {
	h, tok := supportWorld(t, config.Config{})
	code, r := ask(t, h, tok, `{"question":"why is it late?"}`)
	if code != 200 || r.Source != "template" || r.Facts.Status != "READY" || !r.Facts.Late ||
		r.Facts.DelayReason != "no_rider" || !strings.Contains(r.Answer, "looking for a rider") {
		t.Fatal(code, r)
	}
	other := "Bearer " + token("x", auth.Customer)
	if code, _ := ask(t, h, other, `{"question":"?","order_id":"o"}`); code != 404 {
		t.Fatal("read another customer's order", code)
	}
	code, body := call(h, "GET", "/api/admin/delays", "", "Authorization", "Bearer "+token("a", auth.Admin))
	if code != 200 || !strings.Contains(body, `"delay_reason":"no_rider"`) {
		t.Fatal(code, body)
	}
}

// A stand-in for the model. It calls a tool, then answers.
func TestSupportUsesToolCallsAndFallsBack(t *testing.T) {
	for name, c := range map[string]struct {
		first, source string
	}{
		"tool then answer":    {`{"stop_reason":"tool_use","content":[{"type":"thinking","thinking":"","signature":"s"},{"type":"tool_use","id":"t1","name":"get_order_status","input":{}}]}`, "model"},
		"answer with no tool": {`{"stop_reason":"end_turn","content":[{"type":"text","text":"It is delivered."}]}`, "template"},
		"refusal":             {`{"stop_reason":"refusal","content":[]}`, "template"},
	} {
		calls := 0
		model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			calls++
			if calls == 1 {
				_, _ = io.WriteString(w, c.first)
				return
			}
			if !strings.Contains(string(body), `"signature":"s"`) || !strings.Contains(string(body), "READY") {
				w.WriteHeader(400)
				return
			}
			_, _ = io.WriteString(w, `{"stop_reason":"end_turn","content":[{"type":"text","text":"Your food is ready."}]}`)
		}))
		h, tok := supportWorld(t, config.Config{AnthropicAPIKey: "k", AnthropicURL: model.URL})
		if _, r := ask(t, h, tok, `{"question":"where is it?"}`); r.Source != c.source {
			t.Error(name, r)
		}
		model.Close()
	}
}

func TestRateLimits(t *testing.T) {
	h, tok := supportWorld(t, config.Config{SupportPerMinute: 2, LoginPerMinute: 1})
	var last int
	for range 3 {
		last, _ = ask(t, h, tok, `{"question":"?"}`)
	}
	if last != 429 {
		t.Fatal("support", last)
	}
	login := func(ip string) int {
		r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{}`))
		r.RemoteAddr = "172.18.0.5:1000" // the proxy
		r.Header.Set("X-Forwarded-For", ip)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if login("1.1.1.1") == 429 || login("1.1.1.1") != 429 || login("2.2.2.2") == 429 {
		t.Fatal("limit is not per client")
	}
	for range 5 {
		if code, _ := call(h, "POST", "/api/payments/webhook", `{}`); code == 429 {
			t.Fatal("webhook limited")
		}
	}
}
