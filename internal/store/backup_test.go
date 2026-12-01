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
	// Installation d'origine : un administrateur, un compte, un profil, une chaîne favorite, une lecture.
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
	backup := filepath.Join(dir, "sauvegarde.db")
	if err := a.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	a.Close()

	// Installation neuve : un administrateur provisoire, puis restauration.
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
		t.Fatalf("comptes restaurés : %+v", users)
	}
	if _, err := b.Authenticate(ctx, "admin", "motdepasse1"); err != nil {
		t.Fatalf("connexion avec l'ancien mot de passe : %v", err)
	}
	if _, err := b.Authenticate(ctx, "provisoire", "motdepasse1"); err == nil {
		t.Fatal("le compte provisoire doit disparaître")
	}
	ps2, _ := b.Profiles(ctx, users[1].ID)
	if favs, _ := b.ChannelFavorites(ctx, ps2[0].ID); len(favs) != 1 {
		t.Fatalf("favoris : %v", favs)
	}
	if h, _ := b.History(ctx, 0, 10); len(h) != 1 {
		t.Fatalf("historique : %+v", h)
	}
	if set, _ := b.Settings(ctx); set["xtream_url"] != "http://fournisseur" {
		t.Fatalf("réglages : %v", set)
	}
	_ = admin

	// Fichier qui n'est pas une sauvegarde : refusé, données intactes.
	junk := filepath.Join(dir, "junk.db")
	os.WriteFile(junk, []byte("pas une base"), 0o600)
	if err := b.Restore(ctx, junk); !errors.Is(err, ErrBadBackup) {
		t.Fatalf("fichier invalide : %v", err)
	}
	if users, _ := b.Users(ctx); len(users) != 2 {
		t.Fatal("données modifiées par une restauration refusée")
	}
}

// Une sauvegarde qui contient un déclencheur (ou une vue) est refusée avant d'être ouverte en écriture.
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
		t.Fatalf("sauvegarde piégée acceptée : %v", err)
	}
}
