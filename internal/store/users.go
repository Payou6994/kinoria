package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

type User struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	IsAdmin   bool   `json:"isAdmin"`
	CreatedAt int64  `json:"createdAt"`
	Profiles  int    `json:"profiles"`
}

var (
	ErrWeakPassword  = errors.New("mot de passe trop court (8 caractères minimum)")
	ErrBadUsername   = errors.New("identifiant invalide (1 à 40 caractères)")
	ErrAlreadySetup  = errors.New("un administrateur existe déjà")
	ErrLastAdmin     = errors.New("impossible : c'est le dernier administrateur")
	ErrBadCredential = errors.New("identifiant ou mot de passe incorrect")
)

const usersSchema = `
CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY,
	username      TEXT    NOT NULL UNIQUE COLLATE NOCASE,
	password_hash TEXT    NOT NULL,
	is_admin      INTEGER NOT NULL DEFAULT 0,
	created_at    INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT    PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

func validUser(username, password string) (string, error) {
	username = strings.TrimSpace(username)
	if username == "" || utf8.RuneCountInString(username) > 40 {
		return "", ErrBadUsername
	}
	if utf8.RuneCountInString(password) < 8 {
		return "", ErrWeakPassword
	}
	return username, nil
}

func hashPassword(p string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(p), 12)
	return string(h), err
}

func (s *Store) UserCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

// Setup crée le premier administrateur et lui rattache les profils existants ; refusé s'il existe déjà un compte.
func (s *Store) Setup(ctx context.Context, username, password string) (*User, error) {
	username, err := validUser(username, password)
	if err != nil {
		return nil, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrAlreadySetup
	}
	now := time.Now().Unix()
	r, err := tx.ExecContext(ctx, `INSERT INTO users (username, password_hash, is_admin, created_at) VALUES (?, ?, 1, ?)`, username, hash, now)
	if err != nil {
		return nil, err
	}
	id, _ := r.LastInsertId()
	if _, err := tx.ExecContext(ctx, `UPDATE profiles SET user_id = ? WHERE user_id IS NULL`, id); err != nil {
		return nil, err
	}
	if err := defaultProfile(ctx, tx, id, username, now); err != nil {
		return nil, err
	}
	return &User{ID: id, Username: username, IsAdmin: true, CreatedAt: now}, tx.Commit()
}

func (s *Store) CreateUser(ctx context.Context, username, password string, admin bool) (*User, error) {
	username, err := validUser(username, password)
	if err != nil {
		return nil, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	u, err := createUserTx(ctx, tx, username, hash, admin)
	if err != nil {
		return nil, err
	}
	return u, tx.Commit()
}

// createUserTx crée un compte (identifiant validé, mot de passe déjà haché) et son premier profil.
func createUserTx(ctx context.Context, tx *sql.Tx, username, hash string, admin bool) (*User, error) {
	now := time.Now().Unix()
	r, err := tx.ExecContext(ctx, `INSERT INTO users (username, password_hash, is_admin, created_at) VALUES (?, ?, ?, ?) ON CONFLICT (username) DO NOTHING`,
		username, hash, admin, now)
	if err != nil {
		return nil, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return nil, ErrConflict
	}
	id, _ := r.LastInsertId()
	if err := defaultProfile(ctx, tx, id, username, now); err != nil {
		return nil, err
	}
	return &User{ID: id, Username: username, IsAdmin: admin, CreatedAt: now}, nil
}

// defaultProfile donne au compte un premier profil à son nom s'il n'en a aucun (« Nom 2 », « Nom 3 »… si le nom est pris).
func defaultProfile(ctx context.Context, tx *sql.Tx, userID int64, username string, now int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM profiles WHERE user_id = ?`, userID).Scan(&n); err != nil || n > 0 {
		return err
	}
	base := []rune(username)
	if len(base) > 27 {
		base = base[:27]
	}
	for i := 1; i <= 9; i++ {
		name := string(base)
		if i > 1 {
			name = fmt.Sprintf("%s %d", name, i)
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO profiles (user_id, name, created_at) VALUES (?, ?, ?) ON CONFLICT (name) DO NOTHING`, userID, name, now)
		if err != nil {
			return err
		}
		if k, _ := r.RowsAffected(); k == 1 {
			return nil
		}
	}
	return nil
}

func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.username, u.is_admin, u.created_at, (SELECT count(*) FROM profiles p WHERE p.user_id = u.id)
FROM users u ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.IsAdmin, &u.CreatedAt, &u.Profiles); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) User(ctx context.Context, id int64) (*User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT id, username, is_admin, created_at FROM users WHERE id = ?`, id).Scan(&u.ID, &u.Username, &u.IsAdmin, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &u, err
}

// otherAdmins compte les administrateurs autres que id.
func (s *Store) otherAdmins(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE is_admin = 1 AND id <> ?`, id).Scan(&n)
	return n, err
}

func (s *Store) SetAdmin(ctx context.Context, id int64, admin bool) error {
	if !admin {
		n, err := s.otherAdmins(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrLastAdmin
		}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE users SET is_admin = ? WHERE id = ?`, admin, id)
	return err
}

// SetPassword change le mot de passe et ferme toutes les sessions du compte.
func (s *Store) SetPassword(ctx context.Context, id int64, password string) error {
	if utf8.RuneCountInString(password) < 8 {
		return ErrWeakPassword
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, id); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	n, err := s.otherAdmins(ctx, id)
	if err != nil {
		return err
	}
	u, err := s.User(ctx, id)
	if err != nil || u == nil {
		return err
	}
	if u.IsAdmin && n == 0 {
		return ErrLastAdmin
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	return err
}

// dummyHash sert à comparer en temps constant quand l'identifiant n'existe pas.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("kinoria-dummy-password"), 12)

func (s *Store) Authenticate(ctx context.Context, username, password string) (*User, error) {
	var u User
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT id, username, is_admin, created_at, password_hash FROM users WHERE username = ?`, strings.TrimSpace(username)).
		Scan(&u.ID, &u.Username, &u.IsAdmin, &u.CreatedAt, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return nil, ErrBadCredential
	}
	if err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return nil, ErrBadCredential
	}
	return &u, nil
}

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// CreateSession renvoie un jeton aléatoire ; seule son empreinte est stockée.
func (s *Store) CreateSession(ctx context.Context, userID int64, ttl time.Duration) (string, time.Time, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	exp := time.Now().Add(ttl)
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`, tokenHash(token), userID, exp.Unix())
	if err != nil {
		return "", time.Time{}, err
	}
	_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, time.Now().Unix())
	return token, exp, nil
}

func (s *Store) SessionUser(ctx context.Context, token string) (*User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT u.id, u.username, u.is_admin, u.created_at FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash(token), time.Now().Unix()).Scan(&u.ID, &u.Username, &u.IsAdmin, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &u, err
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash(token))
	return err
}

func (s *Store) Settings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) SaveSettings(ctx context.Context, kv map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range kv {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}
