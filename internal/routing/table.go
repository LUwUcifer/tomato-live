package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxTablePoints is osrm-routed's default --max-table-size.
const maxTablePoints = 100

// Trip is one journey to be timed.
type Trip struct{ From, To Point }

// Matrix is a Router that can time many journeys in one request.
type Matrix interface {
	// Table returns a row for each from and a column for each to.
	Table(ctx context.Context, from, to []Point) ([][]time.Duration, error)
}

// Times returns a travel time for every trip, falling back to the
// straight-line estimate for any the router cannot answer.
func Times(ctx context.Context, r Router, trips []Trip) map[Trip]time.Duration {
	out := make(map[Trip]time.Duration, len(trips))
	row, col := map[Point]int{}, map[Point]int{}
	var from, to []Point
	for _, t := range trips {
		out[t] = Fallback(t.From, t.To)
		if _, ok := row[t.From]; !ok {
			row[t.From] = len(from)
			from = append(from, t.From)
		}
		if _, ok := col[t.To]; !ok {
			col[t.To] = len(to)
			to = append(to, t.To)
		}
	}
	if len(out) == 0 {
		return out
	}
	if m, ok := r.(Matrix); ok && len(from)+len(to) <= maxTablePoints {
		// A failed table is not retried trip by trip: that would add
		// a second timeout.
		if d, err := m.Table(ctx, from, to); err == nil {
			for t := range out {
				out[t] = d[row[t.From]][col[t.To]]
			}
		}
		return out
	}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	ask := make([]Trip, 0, len(out))
	for t := range out {
		ask = append(ask, t)
	}
	for _, t := range ask {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := r.TravelTime(ctx, t.From, t.To)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			out[t] = d
		}()
	}
	wg.Wait()
	return out
}

// snapMetres limits how far OSRM may move a point to reach a road. Without
// it, a point outside the map snaps to the map's edge and gets a nonsense
// time instead of the fallback.
const snapMetres = "2000"

func radiuses(n int) string {
	return strings.TrimSuffix(strings.Repeat(snapMetres+";", n), ";")
}

// Table calls the table service. A pair with no road route gets the
// fallback time.
func (o OSRM) Table(ctx context.Context, from, to []Point) ([][]time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var coords, sources, destinations []string
	for i, p := range append(append([]Point{}, from...), to...) {
		coords = append(coords, fmt.Sprintf("%f,%f", p.Lng, p.Lat))
		if i < len(from) {
			sources = append(sources, strconv.Itoa(i))
		} else {
			destinations = append(destinations, strconv.Itoa(i))
		}
	}
	url := fmt.Sprintf("%s/table/v1/driving/%s?sources=%s&destinations=%s&radiuses=%s", o.BaseURL,
		strings.Join(coords, ";"), strings.Join(sources, ";"), strings.Join(destinations, ";"), radiuses(len(coords)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := o.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		Code      string
		Durations [][]*float64 // null means no route
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Code != "Ok" || len(out.Durations) != len(from) {
		return nil, errors.New("osrm table: " + out.Code)
	}
	table := make([][]time.Duration, len(from))
	for i, line := range out.Durations {
		if len(line) != len(to) {
			return nil, errors.New("osrm table: wrong size")
		}
		for j, s := range line {
			d := Fallback(from[i], to[j])
			if s != nil {
				d = time.Duration(*s * o.TrafficFactor * float64(time.Second))
			}
			table[i] = append(table[i], d)
		}
	}
	return table, nil
}
