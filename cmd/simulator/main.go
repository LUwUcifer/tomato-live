// Command simulator drives a deployment through its public API: it places
// and pays for orders, moves riders, and fails if it sees a double
// assignment, a rider over capacity or a late accept that succeeds.
//
// The target needs ENABLE_EVAL_HOOKS=true.
//
//	go run ./cmd/simulator                             200 orders, 100 riders
//	go run ./cmd/simulator -orders 300 -window 2m      the evaluation load
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"
)

type options struct {
	base, secret                string
	orders, riders, restaurants int
	capacity, track             int
	window, prep, timeout       time.Duration
	speed, ignore, lat, lng     float64
}

func main() {
	var o options
	flag.StringVar(&o.base, "base", "http://localhost:8080", "API base URL")
	flag.StringVar(&o.secret, "secret", "whsec_aiopen_r2_test", "webhook secret")
	flag.IntVar(&o.orders, "orders", 200, "number of orders")
	flag.IntVar(&o.riders, "riders", 100, "number of riders")
	flag.IntVar(&o.restaurants, "restaurants", 20, "number of restaurants")
	flag.IntVar(&o.capacity, "capacity", 2, "orders a rider can carry")
	flag.IntVar(&o.track, "track", 10, "orders to follow over WebSocket")
	flag.DurationVar(&o.window, "window", time.Minute, "time over which orders arrive")
	flag.DurationVar(&o.prep, "prep", 5*time.Second, "kitchen time")
	flag.DurationVar(&o.timeout, "timeout", 15*time.Minute, "give up after")
	flag.Float64Var(&o.speed, "speed", 100, "rider speed in metres per second (sped up)")
	flag.Float64Var(&o.ignore, "ignore", 0.05, "share of offers left to expire")
	flag.Float64Var(&o.lat, "lat", 28.55, "city centre latitude")
	flag.Float64Var(&o.lng, "lng", 77.55, "city centre longitude")
	flag.Parse()
	if o.orders < 1 || o.riders < 1 || o.restaurants < 1 || o.capacity < 1 || o.speed <= 0 {
		log.Fatal("orders, riders, restaurants, capacity and speed must be positive")
	}

	report, err := run(o)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Print(report)
	if !report.ok() {
		os.Exit(1)
	}
}
