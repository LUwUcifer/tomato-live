package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"tomatolive/internal/httpx"
	"tomatolive/internal/model"
)

// maxPrice keeps the largest possible order total far from overflow.
const maxPrice = 100_000_000

// ownRestaurant rejects restaurants acting as another restaurant.
func ownRestaurant(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := claims(r).Subject
	if id != r.PathValue("id") {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not your restaurant", nil)
		return "", false
	}
	return id, true
}

func (s server) setLocation(w http.ResponseWriter, r *http.Request) {
	id, ok := ownRestaurant(w, r)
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
	if err := s.store.SetLocation(r.Context(), id, *p.Lat, *p.Lng); err != nil {
		internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s server) setMenuItem(w http.ResponseWriter, r *http.Request) {
	id, ok := ownRestaurant(w, r)
	if !ok {
		return
	}
	var q struct {
		Name  string `json:"name"`
		Price *int64 `json:"price"`
	}
	if !decode(w, r, &q) {
		return
	}
	q.Name = strings.TrimSpace(q.Name)
	// The canonical form stops "01" and "1" meaning different items.
	n, err := strconv.ParseInt(r.PathValue("itemId"), 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != r.PathValue("itemId") ||
		q.Name == "" || len(q.Name) > 100 || q.Price == nil || *q.Price < 1 || *q.Price > maxPrice {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request",
			"need a positive item ID, a name of up to 100 characters and a price from 1 to 100000000", nil)
		return
	}
	item := model.MenuItem{ID: r.PathValue("itemId"), Name: q.Name, Price: *q.Price}
	switch err := s.store.SetMenuItem(r.Context(), id, item); {
	case errors.Is(err, model.ErrNoLocation):
		httpx.WriteError(w, http.StatusConflict, "conflict", err.Error(), nil)
	case err != nil:
		internal(w, err)
	default:
		writeJSON(w, item)
	}
}

func (s server) menu(w http.ResponseWriter, r *http.Request) {
	items, found, err := s.store.Menu(r.Context(), r.PathValue("id"))
	switch {
	case err != nil:
		internal(w, err)
	case !found:
		httpx.WriteError(w, http.StatusNotFound, "not_found", "restaurant not found", nil)
	default:
		writeJSON(w, map[string]any{"items": items})
	}
}
