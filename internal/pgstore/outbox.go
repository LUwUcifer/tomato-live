package pgstore

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"tomatolive/internal/model"
)

// Relay publishes waiting outbox rows and marks those that succeeded.
// SKIP LOCKED lets several relays run without sharing rows. A crash
// before commit publishes a row again, so handlers must allow that.
func (s *Store) Relay(ctx context.Context, limit int, publish func(model.Event) error) (int, error) {
	var sent []int64
	var failed error
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, kind, payload FROM outbox
			WHERE published_at IS NULL AND run_at <= now()
			ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, limit)
		if err != nil {
			return err
		}
		var (
			ids     []int64
			events  []model.Event
			id      int64
			kind    string
			payload []byte
		)
		if _, err := pgx.ForEachRow(rows, []any{&id, &kind, &payload}, func() error {
			e := model.Event{Kind: kind}
			ids = append(ids, id)
			err := json.Unmarshal(payload, &e)
			events = append(events, e)
			return err
		}); err != nil {
			return err
		}
		for i, e := range events {
			if failed = publish(e); failed != nil {
				break
			}
			sent = append(sent, ids[i])
		}
		_, err = tx.Exec(ctx, `UPDATE outbox SET published_at = now() WHERE id = ANY($1)`, sent)
		return err
	})
	if err != nil {
		return 0, err
	}
	return len(sent), errors.Join(failed)
}
