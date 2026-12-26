package pgstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"tomatolive/internal/model"
	"tomatolive/internal/realtime"
)

const (
	geoKey  = "riders:geo"  // rider positions
	seenKey = "riders:seen" // last ping, unix milliseconds
)

var _ realtime.TicketStore = (*Store)(nil)

// Ping writes and announces only through Redis. The caller's token already proves the
// rider, so Postgres is not asked.
func (s *Store) Ping(ctx context.Context, riderID string, lat, lng float64, now time.Time) (bool, error) {
	at, err := json.Marshal(position{lat, lng})
	if err != nil {
		return false, err
	}
	// Redis GEO cannot index the polar caps.
	lat = max(-85.05112878, min(85.05112878, lat))
	_, err = s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.GeoAdd(ctx, geoKey, &redis.GeoLocation{Name: riderID, Latitude: lat, Longitude: lng})
		p.ZAdd(ctx, seenKey, redis.Z{Score: float64(now.UnixMilli()), Member: riderID})
		// Nobody listens unless a tracked order has this rider.
		p.Publish(ctx, riderChannel+riderID, at)
		return nil
	})
	return err == nil, err
}

// position fills the rider's location; a silent rider has none.
func (s *Store) position(ctx context.Context, a *model.Actor) error {
	seen, err := s.rdb.ZScore(ctx, seenKey, a.ID).Result()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	if err != nil {
		return err
	}
	pos, err := s.rdb.GeoPos(ctx, geoKey, a.ID).Result()
	if err != nil {
		return err
	}
	if len(pos) == 1 && pos[0] != nil {
		a.Lat, a.Lng = pos[0].Latitude, pos[0].Longitude
		a.LastPing = time.UnixMilli(int64(seen))
	}
	return nil
}

// dropSilent removes stale riders atomically, so a ping cannot be lost
// between reading and removing.
var dropSilent = redis.NewScript(`
local old = redis.call('ZRANGEBYSCORE', KEYS[1], '-inf', '(' .. ARGV[1])
for _, id in ipairs(old) do
  redis.call('ZREM', KEYS[1], id)
  redis.call('ZREM', KEYS[2], id)
end
return #old`)

func (s *Store) dropSilent(ctx context.Context, now time.Time) error {
	before := strconv.FormatInt(now.Add(-model.OnlineFor).UnixMilli(), 10)
	return dropSilent.Run(ctx, s.rdb, []string{seenKey, geoKey}, before).Err()
}

// Issue returns "" if Redis cannot save the ticket.
func (s *Store) Issue(orderID string, _ time.Time) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.rdb.Set(ctx, "ticket:"+id, orderID, realtime.TicketTTL).Err(); err != nil {
		log.Printf("ticket: %v", err)
		return ""
	}
	return id
}

// A ticket is used up only when presented for its own order.
var redeem = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0`)

// Redeem relies on Redis expiry rather than the caller's clock.
func (s *Store) Redeem(id, orderID string, _ time.Time) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	n, err := redeem.Run(ctx, s.rdb, []string{"ticket:" + id}, orderID).Int()
	if err != nil {
		log.Printf("ticket: %v", err)
	}
	return n == 1
}
