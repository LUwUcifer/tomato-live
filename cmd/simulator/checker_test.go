package main

import "testing"

func TestChecker(t *testing.T) {
	c := newChecker(1)
	c.assigned("o1", "r1")
	c.assigned("o1", "r1") // a repeated accept is fine
	if len(c.broken) != 0 {
		t.Fatal(c.broken)
	}
	c.assigned("o1", "r2") // double assignment
	c.assigned("o2", "r1") // over capacity
	if len(c.broken) != 2 {
		t.Fatal(c.broken)
	}
}
