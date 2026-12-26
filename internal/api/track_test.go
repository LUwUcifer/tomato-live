package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"

	"tomatolive/internal/auth"
	"tomatolive/internal/config"
	"tomatolive/internal/memstore"
	"tomatolive/internal/order"
	"tomatolive/internal/realtime"
)

func token(subject, role string) string {
	return auth.Issue("j", auth.Claims{Subject: subject, Role: role,
		Expires: time.Now().Add(time.Hour).Unix()})
}

type trackWorld struct {
	t     *testing.T
	ctx   context.Context
	store *memstore.Store
	url   string
	token string // the owner's
	rider string
}

func newTrackWorld(t *testing.T) trackWorld {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	store := memstore.New()
	// A closed server stands in for OSRM being down.
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	srv := httptest.NewServer(Router(config.Config{JWTSecret: "j", OSRMURL: down.URL}, store))
	t.Cleanup(srv.Close)
	rest, _ := store.AddActor(ctx, memstore.Actor{Role: auth.Restaurant, Lat: 28.55, Lng: 77.55})
	rider, _ := store.AddActor(ctx, memstore.Actor{Role: auth.Rider})
	store.PutOrder(memstore.Order{ID: "o", Status: "READY", CustomerID: "c",
		RestaurantID: rest.ID, Lat: 28.56, Lng: 77.56})
	return trackWorld{t, ctx, store, srv.URL, token("c", auth.Customer), rider.ID}
}

func (w trackWorld) dial(query, token string) (*websocket.Conn, int) {
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	c, res, err := websocket.Dial(w.ctx, w.url+"/api/orders/o/track"+query,
		&websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		if res == nil {
			w.t.Fatal(err)
		}
		return nil, res.StatusCode
	}
	w.t.Cleanup(func() { _ = c.CloseNow() })
	return c, res.StatusCode
}

func (w trackWorld) read(c *websocket.Conn, want string) realtime.Message {
	_, b, err := c.Read(w.ctx)
	var m realtime.Message
	if err != nil || json.Unmarshal(b, &m) != nil || m.Type != want {
		w.t.Fatalf("want %s, got %s %v", want, b, err)
	}
	return m
}

func (w trackWorld) set(status string, rider string) {
	o, _, _ := w.store.Order(w.ctx, "o")
	o.Status, o.RiderID = order.Status(status), rider
	w.store.PutOrder(o)
}

func TestTrackAccess(t *testing.T) {
	w := newTrackWorld(t)
	for name, c := range map[string]struct {
		query, token string
		want         int
	}{
		"no credentials": {"", "", 401},
		"another owner":  {"", token("x", auth.Customer), 403},
		"a rider":        {"", token("c", auth.Rider), 403},
		"bad ticket":     {"?ticket=nope", "", 401},
	} {
		if _, code := w.dial(c.query, c.token); code != c.want {
			t.Error(name, code)
		}
	}
	req, _ := http.NewRequest("POST", w.url+"/api/orders/o/track-ticket", nil)
	req.Header.Set("Authorization", "Bearer "+w.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct{ Ticket string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || out.Ticket == "" {
		t.Fatal(res.Status, err)
	}
	c, _ := w.dial("?ticket="+out.Ticket, "")
	if c == nil {
		t.Fatal("ticket refused")
	}
	w.read(c, "snapshot")
	if _, code := w.dial("?ticket="+out.Ticket, ""); code != 401 {
		t.Fatal("ticket reused", code)
	}
}

// Also covers OSRM being down: the ETA comes from the fallback.
func TestTrackUpdatesReconnectAndClose(t *testing.T) {
	w := newTrackWorld(t)
	c, _ := w.dial("", w.token)
	w.read(c, "snapshot")
	if m := w.read(c, "eta"); m.ETA == nil || *m.ETA <= 0 {
		t.Fatal("no fallback ETA")
	}

	if _, err := w.store.Ping(w.ctx, w.rider, 28.551, 77.551, time.Now()); err != nil {
		t.Fatal(err)
	}
	w.set("READY", w.rider) // assigned: the current position follows at once
	if m := w.read(c, "location"); m.Location.Lat != 28.551 {
		t.Fatal(m.Location)
	}
	_, _ = w.store.Ping(w.ctx, w.rider, 28.552, 77.552, time.Now())
	if m := w.read(c, "location"); m.Location.Lat != 28.552 {
		t.Fatal(m.Location)
	}
	w.set("PICKED_UP", w.rider)
	w.read(c, "status")

	_ = c.CloseNow()
	_, _ = w.store.Ping(w.ctx, w.rider, 28.553, 77.553, time.Now())
	c, _ = w.dial("", w.token)
	if m := w.read(c, "snapshot"); m.Order.Status != "PICKED_UP" {
		t.Fatal(m.Order.Status)
	}
	if m := w.read(c, "location"); m.Location.Lat != 28.553 {
		t.Fatal(m.Location)
	}
	w.read(c, "eta")

	w.set("DELIVERED", w.rider)
	w.read(c, "status")
	_, _, err := c.Read(w.ctx)
	if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatal("not closed", err)
	}
}
