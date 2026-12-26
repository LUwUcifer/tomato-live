// Package pgstore implements model.Store. Postgres is the source of
// truth; Redis holds rider positions and tracking tickets.
//
// Lock order inside a transaction: order, rider, offer.
package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"tomatolive/db/migrations"
	"tomatolive/internal/model"
)

type Store struct {
	db  *pgxpool.Pool
	rdb *redis.Client
	// subs are the tracking subscriptions, filled by Watch.
	subs []*redis.PubSub
}

var _ model.Store = (*Store)(nil)

// Open connects to both servers and applies any new migrations.
func Open(ctx context.Context, databaseURL, redisAddr string) (*Store, error) {
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	s := &Store{db: db, rdb: redis.NewClient(&redis.Options{Addr: redisAddr})}
	if err := s.migrate(ctx); err != nil {
		s.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := s.rdb.Ping(ctx).Err(); err != nil {
		s.Close()
		return nil, fmt.Errorf("redis: %w", err)
	}
	return s, nil
}

func (s *Store) Close() {
	for _, sub := range s.subs {
		_ = sub.Close()
	}
	s.db.Close()
	_ = s.rdb.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	names, err := fs.Glob(migrations.Files, "*.up.sql")
	if err != nil {
		return err
	}
	slices.Sort(names)
	return s.tx(ctx, func(tx pgx.Tx) error {
		// Only one instance migrates at a time.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7077)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY)`); err != nil {
			return err
		}
		for _, name := range names {
			tag, err := tx.Exec(ctx, `INSERT INTO schema_migrations VALUES ($1) ON CONFLICT DO NOTHING`, name)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			sql, err := migrations.Files.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		return nil
	})
}

// tx commits only if fn returns nil.
func (s *Store) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.db, fn)
}

// parseID reports false for anything that cannot be a row ID.
func parseID(id string) (int64, bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	return n, err == nil && n > 0
}

func str(n int64) string { return strconv.FormatInt(n, 10) }

// emit queues an event in the same transaction as the change.
func emit(ctx context.Context, tx pgx.Tx, kind string, payload map[string]string) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox (kind, payload) VALUES ($1, $2)`, kind, b)
	return err
}

func noRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
