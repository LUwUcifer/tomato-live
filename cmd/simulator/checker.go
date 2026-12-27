package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// checker records what riders were told and finds broken promises.
type checker struct {
	mu       sync.Mutex
	capacity int
	owner    map[string]string          // order to rider
	held     map[string]map[string]bool // rider to orders
	readyAt  map[string]time.Time
	waits    []time.Duration
	broken   []string
	counts   map[string]int
	peak     int
}

func newChecker(capacity int) *checker {
	return &checker{capacity: capacity, owner: map[string]string{}, held: map[string]map[string]bool{},
		readyAt: map[string]time.Time{}, counts: map[string]int{}}
}

func (c *checker) count(what string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[what]++
}

func (c *checker) fail(format string, args ...any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.broken = append(c.broken, fmt.Sprintf(format, args...))
}

func (c *checker) ready(order string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readyAt[order] = time.Now()
}

// assigned records a successful accept. A repeat by the same rider is
// not a new assignment.
func (c *checker) assigned(order, rider string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.owner[order]; ok {
		if prev != rider {
			c.broken = append(c.broken, fmt.Sprintf("double assignment: order %s to riders %s and %s", order, prev, rider))
		}
		return
	}
	c.owner[order] = rider
	if c.held[rider] == nil {
		c.held[rider] = map[string]bool{}
	}
	c.held[rider][order] = true
	n := len(c.held[rider])
	c.peak = max(c.peak, n)
	if n > c.capacity {
		c.broken = append(c.broken, fmt.Sprintf("over capacity: rider %s holds %d orders", rider, n))
	}
	if t, ok := c.readyAt[order]; ok {
		c.waits = append(c.waits, time.Since(t))
	}
}

// released is called when the rider delivers or loses an order.
func (c *checker) released(order, rider string, delivered bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.held[rider], order)
	if delivered {
		c.counts["delivered"]++
	} else {
		delete(c.owner, order)
		c.counts["taken away from a rider"]++
	}
}

type report struct {
	orders, delivered, peak, capacity int
	took                              time.Duration
	waits                             []time.Duration
	counts                            map[string]int
	broken                            []string
}

func (c *checker) report(o options, took time.Duration) report {
	c.mu.Lock()
	defer c.mu.Unlock()
	slices.Sort(c.waits)
	return report{o.orders, c.counts["delivered"], c.peak, c.capacity, took,
		slices.Clone(c.waits), c.counts, slices.Clone(c.broken)}
}

func (r report) ok() bool { return len(r.broken) == 0 && r.delivered == r.orders }

func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[(len(sorted)-1)*p/100].Round(10 * time.Millisecond)
}

func (r report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "\ndelivered %d of %d orders in %s\n", r.delivered, r.orders, r.took.Round(time.Second))
	fmt.Fprintf(&b, "most orders held by one rider: %d (capacity %d)\n", r.peak, r.capacity)
	fmt.Fprintf(&b, "ready to rider assigned: p50 %s, p95 %s, max %s\n",
		percentile(r.waits, 50), percentile(r.waits, 95), percentile(r.waits, 100))
	keys := make([]string, 0, len(r.counts))
	for k := range r.counts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "  %-34s %d\n", k, r.counts[k])
	}
	for _, v := range r.broken {
		fmt.Fprintf(&b, "VIOLATION: %s\n", v)
	}
	if r.ok() {
		b.WriteString("PASS\n")
	} else {
		b.WriteString("FAIL\n")
	}
	return b.String()
}
