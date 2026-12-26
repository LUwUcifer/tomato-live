package pgstore_test

import (
	"os"
	"testing"
	"time"

	"tomatolive/internal/dispatch"
	"tomatolive/internal/jobs"
	"tomatolive/internal/order"
)

type heard chan string

func (h heard) OrderChanged(id string)             { h <- "order " + id }
func (h heard) RiderMoved(id string, _, _ float64) { h <- "rider " + id }
func (h heard) Resync()                            {}

// Changes must travel through Redis: pings directly, orders via the outbox.
func TestTrackingAnnouncements(t *testing.T) {
	w := newWorld(t)
	got := make(heard, 100)
	if err := w.s.Watch(got); err != nil {
		t.Fatal(err)
	}
	await := func(want string) {
		timeout := time.After(5 * time.Second)
		for {
			select {
			case v := <-got:
				if v == want {
					return
				}
			case <-timeout:
				t.Fatal("never heard", want)
			}
		}
	}
	r := w.rider(time.Now())
	await("rider " + r)

	stop, err := jobs.Start(os.Getenv("TEST_REDIS_ADDR"), w.s, dispatch.Engine{Store: w.s, Router: line{}})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	o := must(w.create("a"))
	await("order " + o.ID)
	w.set(o.ID, order.Ready)
	await("order " + o.ID)
}
