package routing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every request must cap snapping, and OSRM's refusal must give the fallback.
func TestPointOutsideMapUsesFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// r.URL.Query drops values containing semicolons, so match the raw query.
		if !strings.Contains(r.URL.RawQuery, "radiuses=2000;2000") {
			t.Error("no snap limit:", r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"NoSegment"}`))
	}))
	defer srv.Close()
	o := OSRM{BaseURL: srv.URL, Client: srv.Client(), TrafficFactor: 1}
	a, b := Point{Lat: 12.97, Lng: 77.59}, Point{Lat: 12.98, Lng: 77.6}
	if d, _ := o.TravelTime(context.Background(), a, b); d != Fallback(a, b) {
		t.Fatal(d)
	}
	trip := Trip{From: a, To: b}
	if d := Times(context.Background(), o, []Trip{trip})[trip]; d != Fallback(a, b) {
		t.Fatal(d)
	}
}
