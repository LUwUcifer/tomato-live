package pgstore

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"

	"tomatolive/internal/ratelimit"
)

var _ ratelimit.Limiter = (*Store)(nil)

var count = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
return {n, redis.call('PTTL', KEYS[1])}`)

func (s *Store) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	v, err := count.Run(ctx, s.rdb, []string{"rate:" + key}, window.Milliseconds()).Int64Slice()
	if err != nil {
		return false, 0, err
	}
	return v[0] <= int64(limit), time.Duration(v[1]) * time.Millisecond, nil
}
