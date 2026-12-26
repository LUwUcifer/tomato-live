package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"tomatolive/internal/httpx"
	"tomatolive/internal/model"
	"tomatolive/internal/payment"
)

const maxBody = 64 << 10

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// internal logs the cause and hides it from the caller.
func internal(w http.ResponseWriter, err error) {
	log.Printf("api: %v", err)
	httpx.WriteError(w, http.StatusInternalServerError, "internal", "something went wrong", nil)
}

func (s server) getOrder(w http.ResponseWriter, r *http.Request) {
	o, found, err := s.store.Order(r.Context(), r.PathValue("id"))
	if err != nil {
		internal(w, err)
		return
	}
	if !found {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "order not found", nil)
		return
	}
	if !party(claims(r), o) {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not a party to this order", nil)
		return
	}
	writeJSON(w, o)
}

func (s server) listOffers(w http.ResponseWriter, r *http.Request) {
	c := claims(r)
	if c.Subject != r.PathValue("id") {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not your offers", nil)
		return
	}
	offers, err := s.store.Offers(r.Context(), c.Subject)
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, map[string]any{"offers": offers})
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
	switch err := s.store.Pay(r.Context(), e.ID, e.Data.OrderID, e.Data.Amount); {
	case errors.Is(err, model.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "order not found", nil)
	case errors.Is(err, model.ErrAmount):
		httpx.WriteError(w, http.StatusBadRequest, "wrong_amount", err.Error(), nil)
	case err != nil:
		internal(w, err) // the provider should retry
	default:
		w.WriteHeader(http.StatusOK)
	}
}
