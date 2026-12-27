package pgstore_test

import (
	"testing"
	"time"

	"tomatolive/internal/model"
	"tomatolive/internal/order"
)

func TestMenuAndUnpaidTimeout(t *testing.T) {
	w := newWorld(t)
	// A registered restaurant starts with no location.
	r, _, err := w.s.AddUser(ctx, model.Actor{Email: "r@example.com", PasswordHash: "x", Role: "restaurant"})
	if err != nil {
		t.Fatal(err)
	}
	item := model.MenuItem{ID: "1", Name: "Dosa", Price: 12000}
	if err := w.s.SetMenuItem(ctx, r.ID, item); err != model.ErrNoLocation {
		t.Fatal(err)
	}
	must(0, w.s.SetLocation(ctx, r.ID, 28.55, 77.55))
	must(0, w.s.SetMenuItem(ctx, r.ID, item))
	item.Price = 13000
	must(0, w.s.SetMenuItem(ctx, r.ID, item))
	got, ok, err := w.s.Menu(ctx, r.ID)
	if err != nil || !ok || len(got) != 1 || got[0] != item {
		t.Fatal(got, ok, err)
	}

	unpaid, paid := must(w.create("a")), must(w.create("b"))
	must(0, w.s.Pay(ctx, "e1", paid.ID, paid.Total))
	status := func(id string) order.Status {
		o, _, err := w.s.Order(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return o.Status
	}
	must(0, w.s.Sweep(ctx, time.Now().Add(model.UnpaidFor-time.Minute)))
	if status(unpaid.ID) != order.Placed {
		t.Fatal("cancelled early")
	}
	must(0, w.s.Sweep(ctx, time.Now().Add(model.UnpaidFor+time.Minute)))
	if status(unpaid.ID) != order.Cancelled {
		t.Fatal("not cancelled")
	}
	// A payment that arrives too late is kept and flagged for refund.
	must(0, w.s.Pay(ctx, "e2", unpaid.ID, unpaid.Total))
	if o, _, _ := w.s.Order(ctx, unpaid.ID); !o.RefundNeeded {
		t.Fatal("no refund flag")
	}
}
