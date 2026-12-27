package pgstore_test

import (
	"testing"
	"time"

	"tomatolive/internal/order"
)

func TestSupportReadsAndRateCounter(t *testing.T) {
	w := newWorld(t)
	first := must(w.create("a"))
	second := must(w.create("b"))
	got, _, _ := w.s.Order(ctx, first.ID)
	if got.PromisedAt.Before(got.PlacedAt.Add(15 * time.Minute)) {
		t.Fatal("promised", got.PromisedAt)
	}
	if id := must(w.s.LatestOrder(ctx, w.customer.ID)); id != second.ID {
		t.Fatal("latest", id)
	}
	w.set(second.ID, order.Cancelled)
	if id := must(w.s.LatestOrder(ctx, w.customer.ID)); id != first.ID {
		t.Fatal("unfinished first", id)
	}
	if live := must(w.s.Live(ctx)); len(live) != 1 {
		t.Fatal(live)
	}
	if h := must(w.s.History(ctx, second.ID)); len(h) != 2 || h[1].Event != "CANCELLED" {
		t.Fatal(h)
	}
	if must(w.s.LatestOrder(ctx, "999999")) != "" || len(must(w.s.RiderOrders(ctx, ""))) != 0 {
		t.Fatal("unknown ids")
	}
	for i := range 3 {
		ok, retry, err := w.s.Allow(ctx, "k", 2, time.Minute)
		if err != nil || ok != (i < 2) || retry <= 0 {
			t.Fatal(i, ok, retry, err)
		}
	}
}
