package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

type Profile struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Lang  string `json:"lang"` // interface language: fr, en; empty: the device's
	// MaxAge: kids profile, maximum content age (6, 10, 12 or 16); 0: adult profile.
	MaxAge int `json:"maxAge,omitempty"`
}

// KidsAges: ages offered for a kids profile.
var KidsAges = []int{6, 10, 12, 16}

func validAge(a int) bool { return a == 0 || slices.Contains(KidsAges, a) }

// Langs: interface languages.
var Langs = []string{"fr", "en"}

// validLang: known language, or empty (the device's).
func validLang(l string) bool {
	return l == "" || slices.Contains(Langs, l)
}

var (
	ErrInvalid  = errors.New("valeur invalide")
	ErrConflict = errors.New("déjà existant")
)

// palette: profile colors, in the "Avant-première" style (ivory first; no orange or red, which would be
// confused with the vermilion of actions and the pink of errors).
var palette = []string{"#f5f2e9", "#a98bff", "#5fd4ff", "#ffc857", "#8fd694", "#c9b8a0"}

func (s *Store) Profiles(ctx context.Context, userID int64) ([]Profile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, lang, max_age FROM profiles WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		var p Profile
		if err := rows.Scan(&p.ID, &p.Name, &p.Lang, &p.MaxAge); err != nil {
			return nil, err
		}
		p.Color = palette[int(p.ID-1)%len(palette)]
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CreateProfile(ctx context.Context, userID int64, name, lang string, maxAge int) (*Profile, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 30 || !validLang(lang) || !validAge(maxAge) {
		return nil, ErrInvalid
	}
	r, err := s.db.ExecContext(ctx, `INSERT INTO profiles (user_id, name, lang, max_age, created_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT (name) DO NOTHING`, userID, name, lang, maxAge, time.Now().Unix())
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
	return &Profile{ID: id, Name: name, Color: palette[int(id-1)%len(palette)], Lang: lang, MaxAge: maxAge}, nil
}

// UpdateProfile renames a profile, changes its language and its maximum age (kids profile).
func (s *Store) UpdateProfile(ctx context.Context, id int64, name, lang string, maxAge int) (*Profile, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 30 || !validLang(lang) || !validAge(maxAge) {
		return nil, ErrInvalid
	}
	var taken int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM profiles WHERE name = ? AND id <> ?`, name, id).Scan(&taken); err != nil {
		return nil, err
	}
	if taken > 0 {
		return nil, ErrConflict
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE profiles SET name = ?, lang = ?, max_age = ? WHERE id = ?`, name, lang, maxAge, id); err != nil {
		return nil, err
	}
	return &Profile{ID: id, Name: name, Color: palette[int(id-1)%len(palette)], Lang: lang, MaxAge: maxAge}, nil
}

// ProfileMaxAge returns the maximum age of an account's profile (0: adult, or profile unknown to this account).
func (s *Store) ProfileMaxAge(ctx context.Context, userID, id int64) (int, error) {
	var age int
	err := s.db.QueryRowContext(ctx, `SELECT max_age FROM profiles WHERE id = ? AND user_id = ?`, id, userID).Scan(&age)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return age, err
}

func (s *Store) DeleteProfile(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM profiles WHERE id = ?`, id)
	return err
}

// ProfileOwner returns the account owning a profile (0 if unknown).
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
