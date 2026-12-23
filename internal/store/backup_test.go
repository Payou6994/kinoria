package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// Original install: an administrator, an account, a profile, a favorite channel, a playback.
	a, err := Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	admin, _ := a.Setup(ctx, "admin", "motdepasse1")
	u, _ := a.CreateUser(ctx, "maman", "motdepasse1", false)
	a.SetRights(ctx, u.ID, Rights{NoLive: true})
	a.UpsertChannels(ctx, []Channel{{Key: 1, Name: "TF1"}}, time.Now())
	ps, _ := a.Profiles(ctx, u.ID)
	a.SetChannelFavorite(ctx, ps[0].ID, 1, true)
	a.AddHistory(ctx, HistoryEntry{Key: "k", UserID: u.ID, Username: "maman", Kind: "live", Name: "TF1", StartedAt: 1, EndedAt: 100})
	a.SaveSettings(ctx, map[string]string{"xtream_url": "http://fournisseur"})
	session, _, err := a.CreateSession(ctx, admin.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	invite, _, err := a.CreateInvite(ctx, admin.ID, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "sauvegarde.db")
	if err := a.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	a.Close()

	// Fresh install: a temporary administrator, then restore.
	b, err := Open(filepath.Join(dir, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.Setup(ctx, "provisoire", "motdepasse1")
	if err := b.Restore(ctx, backup); err != nil {
		t.Fatal(err)
	}
	users, _ := b.Users(ctx)
	if len(users) != 2 || users[0].Username != "admin" || users[1].Username != "maman" || !users[1].Rights.NoLive {
		t.Fatalf("restored accounts: %+v", users)
	}
	if _, err := b.Authenticate(ctx, "admin", "motdepasse1"); err != nil {
		t.Fatalf("login with the old password: %v", err)
	}
	if _, err := b.Authenticate(ctx, "provisoire", "motdepasse1"); err == nil {
		t.Fatal("the temporary account must disappear")
	}
	ps2, _ := b.Profiles(ctx, users[1].ID)
	if favs, _ := b.ChannelFavorites(ctx, ps2[0].ID); len(favs) != 1 {
		t.Fatalf("favorites: %v", favs)
	}
	if h, _ := b.History(ctx, 0, 10); len(h) != 1 {
		t.Fatalf("history: %+v", h)
	}
	if set, _ := b.Settings(ctx); set["xtream_url"] != "http://fournisseur" {
		t.Fatalf("settings: %v", set)
	}
	// Sign-ins and invitations of the time are not brought back: they may have been revoked or used since.
	if u, _ := b.SessionUser(ctx, session); u != nil {
		t.Fatal("a session of the backup is open again")
	}
	if ok, _, _ := b.InviteValid(ctx, invite); ok {
		t.Fatal("an invitation of the backup is valid again")
	}

	// File that is not a backup: rejected, data intact.
	junk := filepath.Join(dir, "junk.db")
	os.WriteFile(junk, []byte("pas une base"), 0o600)
	if err := b.Restore(ctx, junk); !errors.Is(err, ErrBadBackup) {
		t.Fatalf("invalid file: %v", err)
	}
	if users, _ := b.Users(ctx); len(users) != 2 {
		t.Fatal("data modified by a rejected restore")
	}
}

// A backup containing a trigger (or a view) is rejected before being opened in write mode.
func TestRestoreRefusesTriggers(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a, err := Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if _, err := a.Setup(ctx, "admin", "motdepasse1"); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "piege.db")
	if err := a.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	b, err := Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.ExecContext(ctx, `CREATE TRIGGER piege AFTER UPDATE ON titles BEGIN DELETE FROM users; END`); err != nil {
		t.Fatal(err)
	}
	b.Close()
	if err := a.Restore(ctx, backup); !errors.Is(err, ErrBadBackup) {
		t.Fatalf("booby-trapped backup accepted: %v", err)
	}
}
