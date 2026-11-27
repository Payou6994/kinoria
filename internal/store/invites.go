package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

// Invitations : l'administrateur crée un lien ; la personne invitée y choisit son identifiant et son mot de passe.
// Le lien ne sert qu'une fois et expire. Seule l'empreinte du jeton est gardée (comme pour les sessions).

const invitesSchema = `CREATE TABLE IF NOT EXISTS invites (
	id         INTEGER PRIMARY KEY,
	token_hash TEXT    NOT NULL UNIQUE,
	note       TEXT    NOT NULL DEFAULT '',          -- pour qui (aide-mémoire de l'administrateur)
	created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	used_by    INTEGER REFERENCES users(id) ON DELETE SET NULL,
	used_at    INTEGER NOT NULL DEFAULT 0
)`

// ErrInviteInvalid : lien inconnu, déjà utilisé ou expiré.
var ErrInviteInvalid = errors.New("cette invitation n'est plus valable (déjà utilisée ou expirée)")

// Invite est une invitation vue par l'administrateur.
type Invite struct {
	ID        int64  `json:"id"`
	Note      string `json:"note,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"`
	UsedAt    int64  `json:"usedAt,omitempty"`
	UsedBy    string `json:"usedBy,omitempty"` // identifiant du compte créé
}

// CreateInvite crée une invitation valable ttl et renvoie son jeton (à mettre dans le lien, jamais stocké en clair).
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

// Invites renvoie les invitations en attente et celles utilisées ou expirées depuis moins de 30 jours.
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

// DeleteInvite retire une invitation (le lien cesse aussitôt de fonctionner).
func (s *Store) DeleteInvite(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM invites WHERE id = ?`, id)
	return err
}

// InviteValid indique si un jeton d'invitation peut encore servir, et jusqu'à quand.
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

// RedeemInvite crée le compte de la personne invitée (jamais administrateur) et consomme l'invitation, d'un bloc :
// deux envois simultanés du même lien ne créent qu'un compte.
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
	// Réservation de l'invitation d'abord : la mise à jour échoue si elle a déjà servi ou a expiré.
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
