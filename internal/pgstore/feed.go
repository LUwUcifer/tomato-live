package pgstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"tomatolive/internal/model"
)

// Tracking channels. An order message has no body; a rider message
// carries the position.
const (
	orderChannel = "track:order:"
	riderChannel = "track:rider:"
)

var _ model.Source = (*Store)(nil)

type position struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Notify announces that an order changed.
func (s *Store) Notify(ctx context.Context, orderID string) error {
	return s.rdb.Publish(ctx, orderChannel+orderID, "").Err()
}

// Watch keeps one subscription for the whole process, however many
// clients are connected. It ends when the store is closed.
func (s *Store) Watch(n model.Notifier) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sub := s.rdb.PSubscribe(context.Background(), orderChannel+"*", riderChannel+"*")
	// Wait for Redis to confirm, so nothing published afterwards is lost.
	for range 2 {
		if _, err := sub.Receive(ctx); err != nil {
			_ = sub.Close()
			return fmt.Errorf("subscribe: %w", err)
		}
	}
	s.subs = append(s.subs, sub)
	in := sub.ChannelWithSubscriptions(redis.WithChannelSize(1000))
	go func() {
		for v := range in {
			switch m := v.(type) {
			case *redis.Subscription:
				n.Resync() // resubscribed after a dropped connection
			case *redis.Message:
				if id, ok := strings.CutPrefix(m.Channel, orderChannel); ok {
					n.OrderChanged(id)
					continue
				}
				var p position
				if id, ok := strings.CutPrefix(m.Channel, riderChannel); ok &&
					json.Unmarshal([]byte(m.Payload), &p) == nil {
					n.RiderMoved(id, p.Lat, p.Lng)
				}
			}
		}
	}()
	return nil
}
