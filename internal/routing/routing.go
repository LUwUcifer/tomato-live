// Package routing provides travel times, with a fallback.
package routing

import (
	"context"
	"math"
	"time"
)

type Point struct{ Lat, Lng float64 }

type Router interface {
	TravelTime(ctx context.Context, from, to Point) (time.Duration, error)
}

// DistanceKM is the straight-line distance.
func DistanceKM(a, b Point) float64 {
	const earthKM = 6371.0
	rad := func(d float64) float64 { return d * math.Pi / 180 }
	dLat, dLng := rad(b.Lat-a.Lat), rad(b.Lng-a.Lng)
	h := math.Pow(math.Sin(dLat/2), 2) +
		math.Cos(rad(a.Lat))*math.Cos(rad(b.Lat))*math.Pow(math.Sin(dLng/2), 2)
	return 2 * earthKM * math.Asin(math.Sqrt(h))
}

// Fallback: straight-line distance x 1.3 at 20 km/h.
func Fallback(a, b Point) time.Duration {
	return time.Duration(DistanceKM(a, b) * 1.3 / 20 * float64(time.Hour))
}
