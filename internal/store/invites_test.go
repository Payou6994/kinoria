package store

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestInvites(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	admin, err := st.Setup(ctx, "admin", "motdepasse1")
	if err != nil {
		t.Fatal(err)
	}
	token, inv, err := st.CreateInvite(ctx, admin.ID, "Maman", 48*time.Hour)
	if err != nil || len(token) < 30 || inv.ID == 0 {
		t.Fatalf("création : %q %+v %v", token, inv, err)
	}
	if ok, _, _ := st.InviteValid(ctx, token); !ok {
		t.Fatal("invitation neuve refusée")
	}
	if ok, _, _ := st.InviteValid(ctx, "inconnu"); ok {
		t.Fatal("jeton inconnu accepté")
	}
	if _, err := st.RedeemInvite(ctx, token, "maman", "court"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("mot de passe trop court : %v", err)
	}
	// Deux envois simultanés : un seul compte.
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for _, name := range []string{"maman", "maman2"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if u, err := st.RedeemInvite(ctx, token, name, "motdepasse1"); err == nil {
				mu.Lock()
				created++
				mu.Unlock()
				if u.IsAdmin {
					t.Error("un invité ne doit pas être administrateur")
				}
			}
		}(name)
	}
	wg.Wait()
	if created != 1 {
		t.Fatalf("%d comptes créés avec une seule invitation", created)
	}
	if ok, _, _ := st.InviteValid(ctx, token); ok {
		t.Fatal("invitation utilisée encore valable")
	}
	list, _ := st.Invites(ctx)
	if len(list) != 1 || list[0].UsedAt == 0 || list[0].UsedBy == "" || list[0].Note != "Maman" {
		t.Fatalf("liste : %+v", list)
	}
	// Invitation expirée.
	old, _, _ := st.CreateInvite(ctx, admin.ID, "", -time.Minute)
	if _, err := st.RedeemInvite(ctx, old, "tard", "motdepasse1"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("invitation expirée : %v", err)
	}
	// Invitation retirée.
	tok3, inv3, _ := st.CreateInvite(ctx, admin.ID, "", time.Hour)
	st.DeleteInvite(ctx, inv3.ID)
	if ok, _, _ := st.InviteValid(ctx, tok3); ok {
		t.Fatal("invitation retirée encore valable")
	}
}
