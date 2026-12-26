package order

import (
	"testing"
	"time"
)

func TestAdvance(t *testing.T) {
	if !CanAdvance(Placed, Accepted) || CanAdvance(Placed, Ready) ||
		CanAdvance(Accepted, Accepted) || CanAdvance(Cancelled, Accepted) {
		t.Fatal("wrong transition result")
	}
}

func TestCancelWindows(t *testing.T) {
	at := time.Now()
	cases := []struct {
		actor Actor
		s     Status
		after time.Duration
		want  bool
	}{
		{Customer, Accepted, 15 * time.Second, true},
		{Customer, Accepted, 16 * time.Second, false},
		{Restaurant, Accepted, time.Minute, true},
		{Restaurant, Ready, time.Second, false},
		{Admin, Ready, time.Hour, true},
		{Admin, PickedUp, 0, false},
	}
	for _, c := range cases {
		if got := CanCancel(c.actor, c.s, at, at.Add(c.after)); got != c.want {
			t.Errorf("%s %s %s: got %v", c.actor, c.s, c.after, got)
		}
	}
}
