package dispatch

import (
	"testing"
	"time"
)

func TestChoose(t *testing.T) {
	cs := []Candidate{
		{ID: "busy", Active: 1, Reserved: 1, Capacity: 2, ETA: time.Minute, Compatible: true},
		{ID: "idle", Capacity: 2, ETA: 5 * time.Minute},
		{ID: "full", Reserved: 2, Capacity: 2},
	}
	if c, _ := Choose(cs, false); c.ID != "idle" {
		t.Fatalf("normal: got %s", c.ID)
	}
	if c, _ := Choose(cs, true); c.ID != "busy" {
		t.Fatalf("rush: got %s", c.ID)
	}
}

func TestRushHourBoundary(t *testing.T) {
	if RushHour(100, 85) || !RushHour(100, 86) || RushHour(0, 0) {
		t.Fatal("wrong rush-hour result")
	}
}
