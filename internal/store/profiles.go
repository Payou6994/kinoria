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
	Lang  string `json:"lang"` // langue de l'interface : fr, en ; vide : celle de l'appareil
	// MaxAge : profil enfant, âge maximal des contenus (6, 10, 12 ou 16) ; 0 : profil adulte.
	MaxAge int `json:"maxAge,omitempty"`
}

// KidsAges : âges proposés pour un profil enfant.
var KidsAges = []int{6, 10, 12, 16}

func validAge(a int) bool { return a == 0 || slices.Contains(KidsAges, a) }

// Langs : langues de l'interface.
var Langs = []string{"fr", "en"}

// validLang : langue connue, ou vide (celle de l'appareil).
func validLang(l string) bool {
	return l == "" || slices.Contains(Langs, l)
}

var (
	ErrInvalid  = errors.New("valeur invalide")
	ErrConflict = errors.New("déjà existant")
)

// palette : couleurs des profils, dans le style « Avant-première » (ivoire d'abord ; pas d'orange ni de rouge, qui se
// confondraient avec le vermillon des actions et le rose des erreurs).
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

// UpdateProfile renomme un profil, change sa langue et son âge maximal (profil enfant).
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

// ProfileMaxAge renvoie l'âge maximal d'un profil d'un compte (0 : adulte, ou profil inconnu de ce compte).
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
