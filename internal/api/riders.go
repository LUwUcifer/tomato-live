package api

import (
	"errors"
	"net/http"
	"time"

	"tomatolive/internal/httpx"
	"tomatolive/internal/model"
)

// self rejects riders acting as another rider.
func self(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := claims(r).Subject
	if id != r.PathValue("id") {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not your rider account", nil)
		return "", false
	}
	return id, true
}

func (s server) location(w http.ResponseWriter, r *http.Request) {
	id, ok := self(w, r)
	if !ok {
		return
	}
	var p point
	if !decode(w, r, &p) {
		return
	}
	if !p.valid() {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "need valid lat and lng", nil)
		return
	}
	found, err := s.store.Ping(r.Context(), id, *p.Lat, *p.Lng, time.Now())
	if err != nil {
		internal(w, err)
		return
	}
	if !found {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "rider not found", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s server) accept(w http.ResponseWriter, r *http.Request) {
	id, ok := self(w, r)
	if !ok {
		return
	}
	o, err := s.store.Accept(r.Context(), r.PathValue("offerId"), id, time.Now())
	switch {
	case errors.Is(err, model.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "offer not found", nil)
	case errors.Is(err, model.ErrOffer):
		httpx.WriteError(w, http.StatusConflict, "offer_unavailable", err.Error(), nil)
	case err != nil:
		internal(w, err)
	default:
		writeJSON(w, o)
	}
}

func (s server) alerts(w http.ResponseWriter, r *http.Request) {
	alerts, err := s.store.Alerts(r.Context())
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, map[string]any{"alerts": alerts})
}
