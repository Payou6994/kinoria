package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type Profile struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

var (
	ErrInvalid  = errors.New("valeur invalide")
	ErrConflict = errors.New("déjà existant")
)

// palette : couleurs des profils, dans le style « Avant-première » (ivoire d'abord ; pas d'orange ni de rouge, qui se
// confondraient avec le vermillon des actions et le rose des erreurs).
var palette = []string{"#f5f2e9", "#a98bff", "#5fd4ff", "#ffc857", "#8fd694", "#c9b8a0"}

func (s *Store) Profiles(ctx context.Context, userID int64) ([]Profile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name FROM profiles WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		var p Profile
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		p.Color = palette[int(p.ID-1)%len(palette)]
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CreateProfile(ctx context.Context, userID int64, name string) (*Profile, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 30 {
		return nil, ErrInvalid
	}
	r, err := s.db.ExecContext(ctx, `INSERT INTO profiles (user_id, name, created_at) VALUES (?, ?, ?) ON CONFLICT (name) DO NOTHING`, userID, name, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return nil, ErrConflict
	}
	id, err := r.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &Profile{ID: id, Name: name, Color: palette[int(id-1)%len(palette)]}, nil
}

func (s *Store) DeleteProfile(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM profiles WHERE id = ?`, id)
	return err
}

// ProfileOwner renvoie le compte propriétaire d'un profil (0 si inconnu).
func (s *Store) ProfileOwner(ctx context.Context, id int64) (int64, error) {
	var owner sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT user_id FROM profiles WHERE id = ?`, id).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return owner.Int64, err
}

func (s *Store) MyList(ctx context.Context, profile int64) ([]Title, error) {
	return s.query(ctx, `SELECT `+prefixed("t")+` FROM mylist m JOIN titles t ON t.id = m.title_id WHERE m.profile_id = ? ORDER BY m.added_at DESC`, profile)
}

func (s *Store) MyListIDs(ctx context.Context, profile int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT title_id FROM mylist WHERE profile_id = ? ORDER BY added_at DESC`, profile)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) SetInList(ctx context.Context, profile, title int64, in bool) error {
	if in {
		_, err := s.db.ExecContext(ctx, `INSERT INTO mylist (profile_id, title_id, added_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, profile, title, time.Now().Unix())
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM mylist WHERE profile_id = ? AND title_id = ?`, profile, title)
	return err
}

func prefixed(alias string) string {
	parts := strings.Split(cols, ", ")
	for i, p := range parts {
		parts[i] = alias + "." + p
	}
	return strings.Join(parts, ", ")
}
