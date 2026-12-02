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
		t.Fatalf("creation: %q %+v %v", token, inv, err)
	}
	if ok, _, _ := st.InviteValid(ctx, token); !ok {
		t.Fatal("new invitation rejected")
	}
	if ok, _, _ := st.InviteValid(ctx, "inconnu"); ok {
		t.Fatal("unknown token accepted")
	}
	if _, err := st.RedeemInvite(ctx, token, "maman", "court"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("password too short: %v", err)
	}
	// Two simultaneous submissions: a single account.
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
					t.Error("an invited user must not be administrator")
				}
			}
		}(name)
	}
	wg.Wait()
	if created != 1 {
		t.Fatalf("%d accounts created with a single invitation", created)
	}
	if ok, _, _ := st.InviteValid(ctx, token); ok {
		t.Fatal("used invitation still valid")
	}
	list, _ := st.Invites(ctx)
	if len(list) != 1 || list[0].UsedAt == 0 || list[0].UsedBy == "" || list[0].Note != "Maman" {
		t.Fatalf("list: %+v", list)
	}
	// Expired invitation.
	old, _, _ := st.CreateInvite(ctx, admin.ID, "", -time.Minute)
	if _, err := st.RedeemInvite(ctx, old, "tard", "motdepasse1"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("expired invitation: %v", err)
	}
	// Removed invitation.
	tok3, inv3, _ := st.CreateInvite(ctx, admin.ID, "", time.Hour)
	st.DeleteInvite(ctx, inv3.ID)
	if ok, _, _ := st.InviteValid(ctx, tok3); ok {
		t.Fatal("removed invitation still valid")
	}
}
