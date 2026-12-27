package memstore

import (
	"context"
	"maps"
	"slices"
	"strconv"

	"tomatolive/internal/model"
)

// A restaurant has a location once its Menu is not nil.

func (s *Store) SetLocation(_ context.Context, restaurantID string, lat, lng float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.actors[restaurantID]
	if !ok {
		return ErrNotFound
	}
	a.Lat, a.Lng = lat, lng
	if a.Menu == nil {
		a.Menu = map[string]int64{}
	}
	s.actors[restaurantID] = a
	return nil
}

func (s *Store) SetMenuItem(_ context.Context, restaurantID string, item model.MenuItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.actors[restaurantID]
	if !ok || a.Menu == nil {
		return model.ErrNoLocation
	}
	// Copy: earlier readers may still hold the old map.
	a.Menu = maps.Clone(a.Menu)
	a.Menu[item.ID] = item.Price
	s.actors[restaurantID] = a
	s.names[restaurantID+"/"+item.ID] = item.Name
	return nil
}

func (s *Store) Menu(_ context.Context, restaurantID string) ([]model.MenuItem, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.actors[restaurantID]
	if !ok || a.Menu == nil {
		return nil, false, nil
	}
	out := []model.MenuItem{}
	for _, id := range slices.SortedFunc(maps.Keys(a.Menu), byNumber) {
		name := s.names[restaurantID+"/"+id]
		if name == "" {
			name = "item " + id
		}
		out = append(out, model.MenuItem{ID: id, Name: name, Price: a.Menu[id]})
	}
	return out, true, nil
}

func byNumber(a, b string) int {
	x, _ := strconv.Atoi(a)
	y, _ := strconv.Atoi(b)
	return x - y
}
