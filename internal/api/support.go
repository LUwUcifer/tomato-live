package api

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"tomatolive/internal/httpx"
	"tomatolive/internal/routing"
	"tomatolive/internal/support"
)

func (s server) desk() support.Desk {
	return support.Desk{Store: s.store, APIKey: s.cfg.AnthropicAPIKey, Model: s.cfg.AnthropicModel, BaseURL: s.cfg.AnthropicURL,
		Router: routing.OSRM{BaseURL: s.cfg.OSRMURL, Client: http.DefaultClient, TrafficFactor: 1}}
}

func (s server) ask(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Question string `json:"question"`
		OrderID  string `json:"order_id"`
	}
	if !decode(w, r, &q) {
		return
	}
	if q.Question = strings.TrimSpace(q.Question); q.Question == "" || len(q.Question) > 1000 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "need a question of up to 1000 characters", nil)
		return
	}
	customer := claims(r).Subject // never from the request or the model
	id := q.OrderID
	if id == "" {
		latest, err := s.store.LatestOrder(r.Context(), customer)
		if err != nil {
			internal(w, err)
			return
		}
		id = latest
	}
	o, ok, err := s.store.Order(r.Context(), id)
	if err != nil {
		internal(w, err)
		return
	}
	// Another customer's order looks the same as a missing one.
	if !ok || o.CustomerID != customer {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "order not found", nil)
		return
	}
	desk := s.desk()
	facts, err := desk.Gather(r.Context(), o, time.Now())
	if err != nil {
		internal(w, err)
		return
	}
	answer, source := desk.Answer(r.Context(), q.Question, facts)
	writeJSON(w, map[string]any{"order_id": o.ID, "answer": answer, "source": source, "facts": facts})
}

// delays lists late orders with their reasons, oldest first, for ops.
func (s server) delays(w http.ResponseWriter, r *http.Request) {
	live, err := s.store.Live(r.Context())
	if err != nil {
		internal(w, err)
		return
	}
	desk, now := s.desk(), time.Now()
	all := make([]support.Facts, len(live))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, o := range live {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			f, err := desk.Gather(r.Context(), o, now)
			if err == nil {
				f.Timeline = nil
				all[i] = f
			}
		}()
	}
	wg.Wait()
	late := slices.DeleteFunc(all, func(f support.Facts) bool { return !f.Late })
	writeJSON(w, map[string]any{"delays": late})
}
