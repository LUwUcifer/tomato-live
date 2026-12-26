package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"tomatolive/internal/auth"
	"tomatolive/internal/httpx"
	"tomatolive/internal/realtime"
	"tomatolive/internal/routing"
)

// owns writes the error unless the order belongs to the customer.
func (s server) owns(w http.ResponseWriter, r *http.Request, customerID string) bool {
	o, ok, err := s.store.Order(r.Context(), r.PathValue("id"))
	switch {
	case err != nil:
		internal(w, err)
	case !ok:
		httpx.WriteError(w, http.StatusNotFound, "not_found", "order not found", nil)
	case o.CustomerID != customerID:
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not your order", nil)
	default:
		return true
	}
	return false
}

func (s server) trackTicket(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.owns(w, r, claims(r).Subject) {
		return
	}
	ticket := s.tickets.Issue(id, time.Now())
	if ticket == "" {
		internal(w, errors.New("ticket not saved"))
		return
	}
	writeJSON(w, map[string]string{"ticket": ticket})
}

// track accepts a ticket (browsers) or a bearer token.
func (s server) track(w http.ResponseWriter, r *http.Request) {
	if t := r.URL.Query().Get("ticket"); t != "" {
		if !s.tickets.Redeem(t, r.PathValue("id"), time.Now()) {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "invalid ticket", nil)
			return
		}
		s.stream(w, r)
		return
	}
	s.require(func(w http.ResponseWriter, r *http.Request) {
		if s.owns(w, r, claims(r).Subject) {
			s.stream(w, r)
		}
	}, auth.Customer)(w, r)
}

func (s server) stream(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.cfg.AllowedOrigins})
	if err != nil {
		return // Accept has already replied
	}
	defer c.CloseNow()
	// Clients send nothing; this also handles pongs and close frames.
	ctx := c.CloseRead(r.Context())

	id := r.PathValue("id")
	// Subscribe before the snapshot so that no change falls in between.
	sub := s.hub.Subscribe(id)
	defer sub.Close()
	tr := &realtime.Tracker{Store: s.store, OrderID: id, Follow: sub.Follow, Router: routing.OSRM{
		BaseURL: s.cfg.OSRMURL, Client: http.DefaultClient, TrafficFactor: 1,
	}}

	write := func(msgs ...realtime.Message) bool {
		for _, m := range msgs {
			b, err := json.Marshal(m)
			if err != nil {
				return false
			}
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err = c.Write(wctx, websocket.MessageText, b)
			cancel()
			if err != nil {
				return false
			}
		}
		return true
	}
	// The timer recalculates the ETA, and rereads the order in case an
	// announcement was lost.
	refresh := time.NewTimer(time.Hour)
	defer refresh.Stop()
	next := func() bool {
		msgs, done := tr.Next(ctx, time.Now())
		if !write(msgs...) {
			return false
		}
		if done {
			_ = c.Close(websocket.StatusNormalClosure, "order finished")
			return false
		}
		refresh.Reset(tr.ETAIn(time.Now()))
		return true
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()

	for ok := next(); ok; {
		select {
		case <-ctx.Done():
			return
		case <-sub.Wake():
			if sub.Changed() {
				ok = next()
			}
			if loc := sub.Location(); ok && loc != nil {
				ok = write(realtime.Message{Type: "location", Location: loc})
			}
		case <-refresh.C:
			ok = next()
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			ok = c.Ping(pctx) == nil
			cancel()
		}
	}
}
