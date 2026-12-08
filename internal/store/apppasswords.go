package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"time"
)

// App passwords (ticket #230): third-party players (Xtream Codes clients) sign in with the account's username and a
// password generated for one of its profiles. They keep it and send it in every stream address, so it is not the
// account password: it can be revoked on its own and only opens what that profile may see. Only its hash is stored.

const appPasswordsSchema = `CREATE TABLE IF NOT EXISTS app_passwords (
	profile_id INTEGER PRIMARY KEY REFERENCES profiles(id) ON DELETE CASCADE,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	hash       TEXT    NOT NULL UNIQUE,
	created_at INTEGER NOT NULL
)`

// AppPassword: a profile's app password, without the password itself.
type AppPassword struct {
	ProfileID int64 `json:"profileId"`
	CreatedAt int64 `json:"createdAt"`
}

// appAlphabet: lowercase letters and digits without look-alikes (0/o, 1/l/i), easy to type with a TV remote.
const appAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// appPasswordLen: 16 characters of a 31-symbol alphabet, about 79 bits.
const appPasswordLen = 16

func newAppPassword() (string, error) {
	b := make([]byte, appPasswordLen)
	out := make([]byte, appPasswordLen)
	for i := 0; i < appPasswordLen; {
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		for _, c := range b {
			// Rejection sampling: no bias towards the first symbols.
			if int(c) >= 256/len(appAlphabet)*len(appAlphabet) {
				continue
			}
			out[i] = appAlphabet[int(c)%len(appAlphabet)]
			if i++; i == appPasswordLen {
				break
			}
		}
	}
	return string(out), nil
}

// CreateAppPassword gives a profile a new app password (replacing the previous one) and returns it; it cannot be
// read again afterwards.
func (s *Store) CreateAppPassword(ctx context.Context, userID, profileID int64) (string, error) {
	pw, err := newAppPassword()
	if err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO app_passwords (profile_id, user_id, hash, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT (profile_id) DO UPDATE SET hash = excluded.hash, created_at = excluded.created_at`,
		profileID, userID, tokenHash(pw), time.Now().Unix())
	return pw, err
}

// AppPasswords lists the profiles of an account that have an app password.
func (s *Store) AppPasswords(ctx context.Context, userID int64) ([]AppPassword, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT profile_id, created_at FROM app_passwords WHERE user_id = ? ORDER BY profile_id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AppPassword{}
	for rows.Next() {
		var p AppPassword
		if err := rows.Scan(&p.ProfileID, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteAppPassword revokes a profile's app password.
func (s *Store) DeleteAppPassword(ctx context.Context, userID, profileID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM app_passwords WHERE user_id = ? AND profile_id = ?`, userID, profileID)
	return err
}

// AppPasswordUser returns the account and its profile for a username and an app password (nil if they do not match).
func (s *Store) AppPasswordUser(ctx context.Context, username, password string) (*User, error) {
	if username == "" || password == "" {
		return nil, nil
	}
	var id, profile int64
	err := s.db.QueryRowContext(ctx, `SELECT a.user_id, a.profile_id FROM app_passwords a JOIN users u ON u.id = a.user_id
WHERE a.hash = ? AND u.username = ? COLLATE NOCASE`, tokenHash(password), username).Scan(&id, &profile)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u, err := s.User(ctx, id)
	if err != nil || u == nil {
		return nil, err
	}
	u.Profile = profile
	return u, nil
}
