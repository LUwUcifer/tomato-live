package pgstore_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"tomatolive/internal/dispatch"
	"tomatolive/internal/jobs"
	"tomatolive/internal/order"
	"tomatolive/internal/routing"
)

type line struct{}

func (line) TravelTime(_ context.Context, a, b routing.Point) (time.Duration, error) {
	return routing.Fallback(a, b), nil
}

func TestRushHourGivesASecondOrder(t *testing.T) {
	w := newWorld(t)
	e := dispatch.Engine{Store: w.s, Router: line{}}
	now := time.Now()
	r := w.rider(now)
	for i, key := range []string{"a", "b", "c"} {
		o := must(w.create(key))
		w.set(o.ID, order.Ready)
		if err := e.Dispatch(ctx, o.ID, now); err != nil {
			t.Fatal(err)
		}
		offers := must(w.s.Offers(ctx, r))
		if i == 2 { // capacity is 2
			if len(offers) != 0 {
				t.Fatal("over capacity")
			}
			return
		}
		// The only rider is busy after the first order: 100% means rush.
		must(w.s.Accept(ctx, offers[0].ID, r, now))
	}
}

// The evaluator's load: 100 riders and 300 orders, through the real queue.
func TestLoadThroughQueue(t *testing.T) {
	w := newWorld(t)
	now := time.Now()
	riders := make([]string, 100)
	for i := range riders {
		riders[i] = w.rider(now)
	}
	stop, err := jobs.Start(os.Getenv("TEST_REDIS_ADDR"), w.s, dispatch.Engine{Store: w.s, Router: line{}, Surge: &dispatch.Surge{}})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	parallel(300, func(i int) bool {
		o := must(w.create("k" + strconv.Itoa(i)))
		w.set(o.ID, order.Ready)
		return true
	})

	delivered := 0
	start := time.Now()
	for delivered < 300 {
		if time.Since(start) > 90*time.Second {
			t.Fatal("only delivered", delivered)
		}
		assigned := map[string][]string{}
		for _, r := range riders {
			must(w.s.Ping(ctx, r, 28.551, 77.551, time.Now()))
		}
		parallel(len(riders), func(i int) bool {
			for _, f := range must(w.s.Offers(ctx, riders[i])) {
				if _, err := w.s.Accept(ctx, f.ID, riders[i], time.Now()); err != nil {
					t.Error(err)
				}
			}
			return true
		})
		c := must(pgx.Connect(ctx, os.Getenv("TEST_DATABASE_URL")))
		var over int
		if err := c.QueryRow(ctx, `SELECT count(*) FROM (SELECT rider_id FROM orders
			WHERE status = 'READY' AND rider_id IS NOT NULL
			GROUP BY rider_id HAVING count(*) > 2) x`).Scan(&over); err != nil || over != 0 {
			t.Fatal("over capacity", over, err)
		}
		rows := must(c.Query(ctx, `SELECT id::text, rider_id::text FROM orders
			WHERE status = 'READY' AND rider_id IS NOT NULL`))
		var id, rider string
		must(pgx.ForEachRow(rows, []any{&id, &rider}, func() error {
			assigned[rider] = append(assigned[rider], id)
			return nil
		}))
		c.Close(ctx)
		// Let riders collect work for a moment, then deliver it.
		for _, ids := range assigned {
			for _, id := range ids {
				w.set(id, order.PickedUp)
				w.set(id, order.Delivered)
				delivered++
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	c := must(pgx.Connect(ctx, os.Getenv("TEST_DATABASE_URL")))
	defer c.Close(ctx)
	var double, held int
	if err := c.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM (SELECT order_id FROM offers WHERE status = 'ACCEPTED'
			GROUP BY order_id HAVING count(*) > 1) x),
		(SELECT COALESCE(sum(reserved_slots), 0) FROM riders)`).Scan(&double, &held); err != nil {
		t.Fatal(err)
	}
	if double != 0 || held != 0 {
		t.Fatal("double assignments", double, "slots still held", held)
	}
	t.Logf("300 orders in %s", time.Since(start).Round(time.Second))
}

// Three of twenty riders ignore offers, so busy riders never pass 85% and
// rush hour never starts. The others must still get a second order.
func TestSecondSlotsOpenWithoutRushHour(t *testing.T) {
	w := newWorld(t)
	e := dispatch.Engine{Store: w.s, Router: line{}}
	now := time.Now()
	riders := make([]string, 20)
	for i := range riders {
		riders[i] = w.rider(now)
	}
	var orders []string
	for i := range 40 {
		o := must(w.create("k" + strconv.Itoa(i)))
		w.set(o.ID, order.Ready)
		orders = append(orders, o.ID)
	}
	assigned := 0
	for range 2 {
		for _, id := range orders {
			if err := e.Dispatch(ctx, id, now); err != nil {
				t.Fatal(err)
			}
			for _, r := range riders[3:] {
				for _, f := range must(w.s.Offers(ctx, r)) {
					must(w.s.Accept(ctx, f.ID, r, now))
					assigned++
				}
			}
		}
	}
	if assigned != 34 {
		t.Fatal("assigned", assigned, "want 34")
	}
}
