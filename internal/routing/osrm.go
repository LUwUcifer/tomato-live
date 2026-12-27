package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// OSRM calls the self-hosted route service and falls back on any failure.
type OSRM struct {
	BaseURL       string
	Client        *http.Client
	TrafficFactor float64
}

func (o OSRM) TravelTime(ctx context.Context, a, b Point) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	url := fmt.Sprintf("%s/route/v1/driving/%f,%f;%f,%f?overview=false&radiuses=%s",
		o.BaseURL, a.Lng, a.Lat, b.Lng, b.Lat, radiuses(2))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Fallback(a, b), nil
	}
	res, err := o.Client.Do(req)
	if err != nil {
		return Fallback(a, b), nil
	}
	defer res.Body.Close()
	var out struct {
		Code   string
		Routes []struct{ Duration float64 }
	}
	if json.NewDecoder(res.Body).Decode(&out) != nil || out.Code != "Ok" || len(out.Routes) == 0 {
		return Fallback(a, b), nil
	}
	return time.Duration(out.Routes[0].Duration * o.TrafficFactor * float64(time.Second)), nil
}
