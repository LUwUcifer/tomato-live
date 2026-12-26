package api

import (
	"encoding/json"
	"net/http"
	"time"

	"tomatolive/internal/auth"
	"tomatolive/internal/httpx"
	"tomatolive/internal/model"
)

const maxActors = 1000

type actorsRequest struct {
	Riders      int `json:"riders"`
	Restaurants int `json:"restaurants"`
	Customers   int `json:"customers"`
	Near        *struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	} `json:"near"`
	RiderCapacity *int `json:"rider_capacity"`
}

type actor struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type rider struct {
	actor
	Capacity int `json:"capacity"`
}

func (s server) createActors(w http.ResponseWriter, r *http.Request) {
	var q actorsRequest
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&q)
	capacity := 2
	if q.RiderCapacity != nil {
		capacity = *q.RiderCapacity
	}
	bad := func(n int) bool { return n < 0 || n > maxActors }
	if err != nil || bad(q.Riders) || bad(q.Restaurants) || bad(q.Customers) ||
		capacity < 1 || q.Near == nil ||
		q.Near.Lat < -90 || q.Near.Lat > 90 || q.Near.Lng < -180 || q.Near.Lng > 180 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "invalid actors request", nil)
		return
	}
	var failed error
	make1 := func(role string, c int) actor {
		if failed != nil {
			return actor{}
		}
		m := model.Actor{Role: role, Lat: q.Near.Lat, Lng: q.Near.Lng, Capacity: c}
		if role == "restaurant" {
			m.Menu = map[string]int64{"1": 10000}
		}
		a, err := s.store.AddActor(r.Context(), m)
		if err != nil {
			failed = err
			return actor{}
		}
		return actor{a.ID, auth.Issue(s.cfg.JWTSecret, auth.Claims{
			Subject: a.ID, Role: role, Expires: time.Now().Add(24 * time.Hour).Unix(),
		})}
	}
	out := struct {
		Riders      []rider `json:"riders"`
		Restaurants []actor `json:"restaurants"`
		Customers   []actor `json:"customers"`
	}{[]rider{}, []actor{}, []actor{}}
	for range q.Riders {
		out.Riders = append(out.Riders, rider{make1("rider", capacity), capacity})
	}
	for range q.Restaurants {
		out.Restaurants = append(out.Restaurants, make1("restaurant", 0))
	}
	for range q.Customers {
		out.Customers = append(out.Customers, make1("customer", 0))
	}
	if failed != nil {
		internal(w, failed)
		return
	}
	writeJSON(w, out)
}
