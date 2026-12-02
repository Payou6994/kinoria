package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

// Invitations: the administrator creates a link; the invited person chooses their username and password there.
// The link works only once and expires. Only the token's hash is kept (as for sessions).

const invitesSchema = `CREATE TABLE IF NOT EXISTS invites (
	id         INTEGER PRIMARY KEY,
	token_hash TEXT    NOT NULL UNIQUE,
	note       TEXT    NOT NULL DEFAULT '',          -- for whom (administrator's reminder)
	created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	used_by    INTEGER REFERENCES users(id) ON DELETE SET NULL,
	used_at    INTEGER NOT NULL DEFAULT 0
)`

// ErrInviteInvalid: unknown, already used or expired link.
var ErrInviteInvalid = errors.New("cette invitation n'est plus valable (déjà utilisée ou expirée)")

// Invite is an invitation as seen by the administrator.
type Invite struct {
	ID        int64  `json:"id"`
	Note      string `json:"note,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	UsedAt    int64  `json:"usedAt,omitempty"`
	UsedBy    string `json:"usedBy,omitempty"` // username of the created account
}

// CreateInvite creates an invitation valid for ttl and returns its token (to put in the link, never stored in clear).
func (s *Store) CreateInvite(ctx context.Context, by int64, note string, ttl time.Duration) (string, *Invite, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	now := time.Now()
	inv := &Invite{Note: note, CreatedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix()}
	r, err := s.db.ExecContext(ctx, `INSERT INTO invites (token_hash, note, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		tokenHash(token), note, by, inv.CreatedAt, inv.ExpiresAt)
	if err != nil {
		return "", nil, err
	}
	inv.ID, _ = r.LastInsertId()
	return token, inv, nil
}

// Invites returns the pending invitations and those used or expired less than 30 days ago.
func (s *Store) Invites(ctx context.Context) ([]Invite, error) {
	since := time.Now().Add(-30 * 24 * time.Hour).Unix()
	rows, err := s.db.QueryContext(ctx, `SELECT i.id, i.note, i.created_at, i.expires_at, i.used_at, coalesce(u.username, '')
		FROM invites i LEFT JOIN users u ON u.id = i.used_by
		WHERE (i.used_at = 0 AND i.expires_at > ?) OR i.used_at > ?
		ORDER BY i.created_at DESC`, since, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		var i Invite
		if err := rows.Scan(&i.ID, &i.Note, &i.CreatedAt, &i.ExpiresAt, &i.UsedAt, &i.UsedBy); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// DeleteInvite removes an invitation (the link stops working immediately).
func (s *Store) DeleteInvite(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM invites WHERE id = ?`, id)
	return err
}

// InviteValid reports whether an invitation token can still be used, and until when.
func (s *Store) InviteValid(ctx context.Context, token string) (bool, time.Time, error) {
	var exp, used int64
	err := s.db.QueryRowContext(ctx, `SELECT expires_at, used_at FROM invites WHERE token_hash = ?`, tokenHash(token)).Scan(&exp, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return false, time.Time{}, nil
	}
	if err != nil {
		return false, time.Time{}, err
	}
	return used == 0 && exp > time.Now().Unix(), time.Unix(exp, 0), nil
}

// RedeemInvite creates the invited person's account (never administrator) and consumes the invitation, in one
// transaction: two simultaneous submissions of the same link create only one account.
func (s *Store) RedeemInvite(ctx context.Context, token, username, password string) (*User, error) {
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
	now := time.Now().Unix()
	// Reserve the invitation first: the update fails if it was already used or has expired.
	r, err := tx.ExecContext(ctx, `UPDATE invites SET used_at = ? WHERE token_hash = ? AND used_at = 0 AND expires_at > ?`,
		now, tokenHash(token), now)
	if err != nil {
		return nil, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return nil, ErrInviteInvalid
	}
	u, err := createUserTx(ctx, tx, username, hash, false)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE invites SET used_by = ? WHERE token_hash = ?`, u.ID, tokenHash(token)); err != nil {
		return nil, err
	}
	return u, tx.Commit()
}
