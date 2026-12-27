package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	"tomatolive/internal/model"
)

func (s *Store) SetLocation(ctx context.Context, restaurantID string, lat, lng float64) error {
	id, ok := parseID(restaurantID)
	if !ok {
		return model.ErrNotFound
	}
	_, err := s.db.Exec(ctx, `INSERT INTO restaurants (id, owner_id, lat, lng) VALUES ($1, $1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET lat = EXCLUDED.lat, lng = EXCLUDED.lng`, id, lat, lng)
	return err
}

func (s *Store) hasLocation(ctx context.Context, id int64) (found bool, err error) {
	err = s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM restaurants WHERE id = $1)`, id).Scan(&found)
	return found, err
}

func (s *Store) SetMenuItem(ctx context.Context, restaurantID string, item model.MenuItem) error {
	rid, ok1 := parseID(restaurantID)
	iid, ok2 := parseID(item.ID)
	if !ok1 || !ok2 {
		return model.ErrNotFound
	}
	found, err := s.hasLocation(ctx, rid)
	if err != nil {
		return err
	}
	if !found {
		return model.ErrNoLocation
	}
	_, err = s.db.Exec(ctx, `INSERT INTO menu_items (id, restaurant_id, name, price_paise)
		VALUES ($1, $2, $3, $4) ON CONFLICT (restaurant_id, id)
		DO UPDATE SET name = EXCLUDED.name, price_paise = EXCLUDED.price_paise`,
		iid, rid, item.Name, item.Price)
	return err
}

func (s *Store) Menu(ctx context.Context, restaurantID string) ([]model.MenuItem, bool, error) {
	rid, ok := parseID(restaurantID)
	if !ok {
		return nil, false, nil
	}
	found, err := s.hasLocation(ctx, rid)
	if err != nil || !found {
		return nil, false, err
	}
	rows, err := s.db.Query(ctx, `SELECT id, name, price_paise FROM menu_items
		WHERE restaurant_id = $1 ORDER BY id`, rid)
	if err != nil {
		return nil, false, err
	}
	out := []model.MenuItem{} // encodes as [], not null
	var (
		id   int64
		item model.MenuItem
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &item.Name, &item.Price}, func() error {
		item.ID = str(id)
		out = append(out, item)
		return nil
	})
	return out, err == nil, err
}
