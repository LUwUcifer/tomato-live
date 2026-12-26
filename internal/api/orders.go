package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"tomatolive/internal/httpx"
	"tomatolive/internal/model"
	"tomatolive/internal/order"
)

type point struct {
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

func (p point) valid() bool {
	return p.Lat != nil && p.Lng != nil &&
		*p.Lat >= -90 && *p.Lat <= 90 && *p.Lng >= -180 && *p.Lng <= 180
}

func (s server) createOrder(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { httpx.WriteError(w, http.StatusBadRequest, "invalid_request", msg, nil) }
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 200 {
		bad("Idempotency-Key header is required")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		bad("cannot read body")
		return
	}
	var q struct {
		RestaurantID string       `json:"restaurant_id"`
		Items        []model.Item `json:"items"`
		Location     point        `json:"location"`
	}
	if json.NewDecoder(bytes.NewReader(body)).Decode(&q) != nil || len(q.Items) == 0 ||
		len(q.Items) > 100 || !q.Location.valid() {
		bad("need restaurant_id, items and location")
		return
	}
	for _, it := range q.Items {
		if it.Quantity < 1 || it.Quantity > 100 {
			bad("quantity must be 1 to 100")
			return
		}
	}
	sum := sha256.Sum256(body)
	now := time.Now().UTC()
	o, err := s.store.CreateOrder(r.Context(), key, hex.EncodeToString(sum[:]), model.Order{
		Status: order.Placed, CustomerID: claims(r).Subject, RestaurantID: q.RestaurantID,
		Lat: *q.Location.Lat, Lng: *q.Location.Lng, PlacedAt: now, TimeUpdated: now,
	}, q.Items)
	switch {
	case errors.Is(err, model.ErrKeyReused):
		httpx.WriteError(w, http.StatusConflict, "key_reused", err.Error(), nil)
	case errors.Is(err, model.ErrMenu):
		bad(err.Error())
	case err != nil:
		internal(w, err)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(o)
	}
}
