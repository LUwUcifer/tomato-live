package routing

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTimesUsesOneTableRequest(t *testing.T) {
	a, b, c := Point{28.55, 77.55}, Point{28.56, 77.55}, Point{28.57, 77.55}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if !strings.HasPrefix(r.URL.Path, "/table/v1/driving/") ||
			r.URL.RawQuery != "sources=0;1&destinations=2&radiuses=2000;2000;2000" {
			t.Error(r.URL.String())
		}
		_, _ = io.WriteString(w, `{"code":"Ok","durations":[[60],[null]]}`)
	}))
	o := OSRM{BaseURL: srv.URL, Client: srv.Client(), TrafficFactor: 2}
	trips := []Trip{{a, c}, {b, c}, {a, c}}
	got := Times(context.Background(), o, trips)
	if calls != 1 || got[Trip{a, c}] != 2*time.Minute || got[Trip{b, c}] != Fallback(b, c) {
		t.Fatal(calls, got)
	}
	srv.Close() // OSRM down
	if got := Times(context.Background(), o, trips); got[Trip{a, c}] != Fallback(a, c) {
		t.Fatal(got)
	}
}
