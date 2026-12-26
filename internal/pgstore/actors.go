package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	"tomatolive/internal/model"
)

// insertActor creates the user and its rider or restaurant row, which
// share the user's ID. It returns false if the email is taken.
func insertActor(ctx context.Context, tx pgx.Tx, a *model.Actor) (bool, error) {
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash, role)
		VALUES (NULLIF($1,''), NULLIF($2,''), $3)
		ON CONFLICT (email) DO NOTHING RETURNING id`,
		a.Email, a.PasswordHash, a.Role).Scan(&id)
	if noRows(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	a.ID = str(id)
	switch {
	case a.Role == "rider":
		if a.Capacity == 0 {
			a.Capacity = 2
		}
		_, err = tx.Exec(ctx, `INSERT INTO riders (id, user_id, capacity) VALUES ($1, $1, $2)`, id, a.Capacity)
	case a.Role == "restaurant" && a.Menu != nil:
		// Registered restaurants have no location yet, so no row.
		_, err = tx.Exec(ctx, `INSERT INTO restaurants (id, owner_id, lat, lng) VALUES ($1, $1, $2, $3)`,
			id, a.Lat, a.Lng)
		for item, price := range a.Menu {
			n, ok := parseID(item)
			if err != nil || !ok {
				break
			}
			_, err = tx.Exec(ctx, `INSERT INTO menu_items (id, restaurant_id, name, price_paise)
				VALUES ($1, $2, $3, $4)`, n, id, "item "+item, price)
		}
	}
	return err == nil, err
}

func (s *Store) AddUser(ctx context.Context, a model.Actor) (out model.Actor, ok bool, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		ok, err = insertActor(ctx, tx, &a)
		return err
	})
	if err != nil || !ok {
		return model.Actor{}, false, err
	}
	return a, true, nil
}

func (s *Store) AddActor(ctx context.Context, a model.Actor) (model.Actor, error) {
	out, _, err := s.AddUser(ctx, a)
	return out, err
}

func (s *Store) UserByEmail(ctx context.Context, email string) (model.Actor, bool, error) {
	if email == "" {
		return model.Actor{}, false, nil
	}
	var (
		a  model.Actor
		id int64
	)
	err := s.db.QueryRow(ctx, `SELECT id, email, password_hash, role FROM users WHERE email = $1`, email).
		Scan(&id, &a.Email, &a.PasswordHash, &a.Role)
	if noRows(err) {
		return model.Actor{}, false, nil
	}
	if err != nil {
		return model.Actor{}, false, err
	}
	a.ID = str(id)
	return a, true, nil
}

// Actor returns a user with the restaurant's location or the rider's
// latest position.
func (s *Store) Actor(ctx context.Context, id string) (model.Actor, bool, error) {
	n, ok := parseID(id)
	if !ok {
		return model.Actor{}, false, nil
	}
	a := model.Actor{ID: id}
	err := s.db.QueryRow(ctx, `SELECT u.role, COALESCE(u.email,''), COALESCE(r.lat,0),
			COALESCE(r.lng,0), COALESCE(d.capacity,0)
		FROM users u
		LEFT JOIN restaurants r ON r.id = u.id
		LEFT JOIN riders d ON d.id = u.id
		WHERE u.id = $1`, n).Scan(&a.Role, &a.Email, &a.Lat, &a.Lng, &a.Capacity)
	if noRows(err) {
		return model.Actor{}, false, nil
	}
	if err != nil {
		return model.Actor{}, false, err
	}
	if a.Role == "rider" {
		if err := s.position(ctx, &a); err != nil {
			return model.Actor{}, false, err
		}
	}
	return a, true, nil
}
