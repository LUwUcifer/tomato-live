package realtime

import (
	"sync"

	"tomatolive/internal/model"
)

var _ model.Notifier = (*Hub)(nil)

// Hub passes change announcements to the connections that care. It never
// blocks: a slow subscriber keeps only the newest position, and any number
// of order changes collapse into one.
type Hub struct {
	mu     sync.Mutex
	orders map[string]map[*Sub]struct{}
	riders map[string]map[*Sub]struct{}
}

// Sub is one connection's mailbox. All fields but wake and orderID are
// guarded by hub.mu.
type Sub struct {
	hub     *Hub
	wake    chan struct{}
	orderID string
	riderID string
	changed bool
	loc     *Location
}

// Subscribe follows one order. Call Close when done.
func (h *Hub) Subscribe(orderID string) *Sub {
	s := &Sub{hub: h, wake: make(chan struct{}, 1), orderID: orderID}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.orders == nil {
		h.orders, h.riders = map[string]map[*Sub]struct{}{}, map[string]map[*Sub]struct{}{}
	}
	add(h.orders, orderID, s)
	return s
}

func add(m map[string]map[*Sub]struct{}, key string, s *Sub) {
	if m[key] == nil {
		m[key] = map[*Sub]struct{}{}
	}
	m[key][s] = struct{}{}
}

func drop(m map[string]map[*Sub]struct{}, key string, s *Sub) {
	delete(m[key], s)
	if len(m[key]) == 0 {
		delete(m, key)
	}
}

// signal wakes the reader without blocking.
func (s *Sub) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Wake receives when there is something to take.
func (s *Sub) Wake() <-chan struct{} { return s.wake }

// Follow switches to another rider's positions; "" follows none.
func (s *Sub) Follow(riderID string) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	if riderID == s.riderID {
		return
	}
	drop(s.hub.riders, s.riderID, s)
	s.riderID, s.loc = riderID, nil
	if riderID != "" {
		add(s.hub.riders, riderID, s)
	}
}

// Changed reports, once, that the order may have changed.
func (s *Sub) Changed() bool {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	v := s.changed
	s.changed = false
	return v
}

// Location takes the newest unread position, or nil.
func (s *Sub) Location() *Location {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	v := s.loc
	s.loc = nil
	return v
}

func (s *Sub) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	drop(s.hub.orders, s.orderID, s)
	drop(s.hub.riders, s.riderID, s)
}

func (h *Hub) OrderChanged(orderID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.orders[orderID] {
		s.changed = true
		s.signal()
	}
}

func (h *Hub) RiderMoved(riderID string, lat, lng float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.riders[riderID] {
		s.loc = &Location{lat, lng}
		s.signal()
	}
}

// Resync makes every subscriber reread its order, for use after
// announcements may have been lost.
func (h *Hub) Resync() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, subs := range h.orders {
		for s := range subs {
			s.changed = true
			s.signal()
		}
	}
}
