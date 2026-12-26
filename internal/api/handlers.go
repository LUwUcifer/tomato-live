package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"tomatolive/internal/httpx"
	"tomatolive/internal/memstore"
	"tomatolive/internal/payment"
)

const maxBody = 64 << 10

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s server) getOrder(w http.ResponseWriter, r *http.Request) {
	c, ok := s.claims(w, r)
	if !ok {
		return
	}
	o, found := s.store.Order(r.PathValue("id"))
	if !found {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "order not found", nil)
		return
	}
	party := c.Role == "admin" ||
		(c.Role == "customer" && c.Subject == o.CustomerID) ||
		(c.Role == "restaurant" && c.Subject == o.RestaurantID) ||
		(c.Role == "rider" && c.Subject == o.RiderID)
	if !party {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not a party to this order", nil)
		return
	}
	writeJSON(w, o)
}

func (s server) listOffers(w http.ResponseWriter, r *http.Request) {
	c, ok := s.claims(w, r)
	if !ok {
		return
	}
	if c.Role != "rider" || c.Subject != r.PathValue("id") {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not your offers", nil)
		return
	}
	writeJSON(w, map[string]any{"offers": s.store.Offers(c.Subject)})
}

func (s server) webhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_body", "cannot read body", nil)
		return
	}
	if err := payment.Verify(s.cfg.WebhookSecret, r.Header.Get("X-Signature"), body, time.Now()); err != nil {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid_signature", err.Error(), nil)
		return
	}
	var e payment.Event
	if json.Unmarshal(body, &e) != nil || e.ID == "" || e.Type != payment.Succeeded || e.Data.OrderID == "" {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_event", "invalid event", nil)
		return
	}
	switch err := s.store.Pay(e.ID, e.Data.OrderID, e.Data.Amount); {
	case errors.Is(err, memstore.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "order not found", nil)
	case errors.Is(err, memstore.ErrAmount):
		httpx.WriteError(w, http.StatusBadRequest, "wrong_amount", err.Error(), nil)
	default:
		w.WriteHeader(http.StatusOK)
	}
}
