package realtime

import "testing"

func TestHubKeepsOnlyTheNewestPosition(t *testing.T) {
	var h Hub
	s := h.Subscribe("o")
	s.Follow("r1")
	h.RiderMoved("r1", 1, 1)
	h.RiderMoved("r1", 2, 2)
	h.RiderMoved("other", 3, 3)
	if l := s.Location(); l == nil || l.Lat != 2 || s.Location() != nil {
		t.Fatal(l)
	}
	h.RiderMoved("r1", 4, 4)
	s.Follow("r2") // the old rider's unread position must not leak through
	h.RiderMoved("r1", 5, 5)
	if l := s.Location(); l != nil {
		t.Fatal("old rider", l)
	}
	h.OrderChanged("o")
	h.OrderChanged("o")
	if !s.Changed() || s.Changed() {
		t.Fatal("order change")
	}
	s.Close()
	if len(h.orders) != 0 || len(h.riders) != 0 {
		t.Fatal("subscription left behind")
	}
}
