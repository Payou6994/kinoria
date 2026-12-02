package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestUsersAndSessions(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Profil créé avant tout compte : rattaché au premier administrateur.
	if _, err := st.db.ExecContext(ctx, `INSERT INTO profiles (name, created_at) VALUES ('Ancien', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Setup(ctx, "admin", "court"); err != ErrWeakPassword {
		t.Fatalf("mot de passe court accepté : %v", err)
	}
	admin, err := st.Setup(ctx, "Admin", "motdepasse1")
	if err != nil || !admin.IsAdmin {
		t.Fatalf("Setup = %+v, %v", admin, err)
	}
	if _, err := st.Setup(ctx, "autre", "motdepasse2"); err != ErrAlreadySetup {
		t.Fatalf("second setup : %v", err)
	}
	if ps, _ := st.Profiles(ctx, admin.ID); len(ps) != 1 || ps[0].Name != "Ancien" {
		t.Fatalf("profil existant non rattaché : %v", ps)
	}

	if _, err := st.Authenticate(ctx, "admin", "mauvais-mdp"); err != ErrBadCredential {
		t.Fatalf("mauvais mot de passe : %v", err)
	}
	if _, err := st.Authenticate(ctx, "inconnu", "motdepasse1"); err != ErrBadCredential {
		t.Fatalf("compte inconnu : %v", err)
	}
	u, err := st.Authenticate(ctx, "ADMIN", "motdepasse1")
	if err != nil || u.ID != admin.ID {
		t.Fatalf("identifiant insensible à la casse : %+v, %v", u, err)
	}

	tok, _, err := st.CreateSession(ctx, admin.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if su, _ := st.SessionUser(ctx, tok); su == nil || su.ID != admin.ID {
		t.Fatalf("session = %+v", su)
	}
	if su, _ := st.SessionUser(ctx, tok+"x"); su != nil {
		t.Fatal("jeton altéré accepté")
	}

	if err := st.SetAdmin(ctx, admin.ID, false); err != ErrLastAdmin {
		t.Fatalf("retrait du dernier admin : %v", err)
	}
	if err := st.DeleteUser(ctx, admin.ID); err != ErrLastAdmin {
		t.Fatalf("suppression du dernier admin : %v", err)
	}
	bob, err := st.CreateUser(ctx, "bob", "motdepasse3", false)
	if err != nil {
		t.Fatal(err)
	}
	if ps, _ := st.Profiles(ctx, bob.ID); len(ps) != 1 || ps[0].Name != "bob" {
		t.Fatalf("profil par défaut du nouveau compte : %v", ps)
	}
	if _, err := st.CreateProfile(ctx, admin.ID, "carla", "", 0); err != nil {
		t.Fatal(err)
	}
	carla, err := st.CreateUser(ctx, "carla", "motdepasse4", false)
	if err != nil {
		t.Fatal(err)
	}
	if ps, _ := st.Profiles(ctx, carla.ID); len(ps) != 1 || ps[0].Name != "carla 2" {
		t.Fatalf("nom de profil déjà pris : %v", ps)
	}
	if _, err := st.CreateUser(ctx, "BOB", "motdepasse3", false); err != ErrConflict {
		t.Fatalf("doublon : %v", err)
	}

	if err := st.SetPassword(ctx, admin.ID, "nouveaumdp"); err != nil {
		t.Fatal(err)
	}
	if su, _ := st.SessionUser(ctx, tok); su != nil {
		t.Fatal("les sessions doivent être fermées après changement de mot de passe")
	}
	if err := st.DeleteUser(ctx, bob.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteUser(ctx, carla.ID); err != nil {
		t.Fatal(err)
	}
	if us, _ := st.Users(ctx); len(us) != 1 || us[0].Profiles != 2 {
		t.Fatalf("Users = %+v", us)
	}

	if err := st.SaveSettings(ctx, map[string]string{"a": "1", "b": "2"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSettings(ctx, map[string]string{"a": "3"}); err != nil {
		t.Fatal(err)
	}
	if s, _ := st.Settings(ctx); s["a"] != "3" || s["b"] != "2" {
		t.Fatalf("settings = %v", s)
	}
}

func TestSetupCreatesProfile(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	admin, err := st.Setup(ctx, "Jérémy", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	if ps, _ := st.Profiles(ctx, admin.ID); len(ps) != 1 || ps[0].Name != "Jérémy" {
		t.Fatalf("profil du compte principal : %v", ps)
	}
}
