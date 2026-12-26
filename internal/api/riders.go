package api

import (
	"errors"
	"net/http"
	"time"

	"tomatolive/internal/httpx"
	"tomatolive/internal/memstore"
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
	if !s.store.Ping(id, *p.Lat, *p.Lng, time.Now()) {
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
	o, err := s.store.Accept(r.PathValue("offerId"), id, time.Now())
	switch {
	case errors.Is(err, memstore.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "offer not found", nil)
	case err != nil:
		httpx.WriteError(w, http.StatusConflict, "offer_unavailable", err.Error(), nil)
	default:
		writeJSON(w, o)
	}
}

func (s server) alerts(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"alerts": s.store.Alerts()})
}
