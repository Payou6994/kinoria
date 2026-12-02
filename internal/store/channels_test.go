package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestChannelsAndFavorites(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.CreateUser(ctx, "moi", "motdepasse1", false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProfile(ctx, u.ID, "Salon", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	pid := p.ID
	t0 := time.Now().Add(-time.Hour)
	if err := st.UpsertChannels(ctx, []Channel{
		{Key: 2, Num: 2, Name: "France 2", Category: "FR"},
		{Key: 1, Num: 1, Name: "TF1", Category: "FR", Logo: "http://logo", Archive: true},
		{Key: 3, Name: "Sans numéro", Category: "Autres"},
	}, t0); err != nil {
		t.Fatal(err)
	}
	chs, _ := st.Channels(ctx)
	if len(chs) != 3 || chs[0].Name != "TF1" || chs[1].Name != "France 2" || chs[2].Num != 0 || !chs[0].Archive {
		t.Fatalf("ordre : %+v", chs)
	}
	if found, err := st.SetChannelFavorite(ctx, pid, 99, true); err != nil || found {
		t.Fatalf("chaîne inconnue : %v %v", found, err)
	}
	if _, err := st.SetChannelFavorite(ctx, pid, 1, true); err != nil {
		t.Fatal(err)
	}
	if counts, _ := st.ChannelCategoryCounts(ctx); counts["FR"] != 2 || counts["Autres"] != 1 {
		t.Errorf("comptes : %v", counts)
	}

	// Nouvelle synchro : TF1 change d'identifiant, France 2 disparaît.
	t1 := time.Now()
	if err := st.UpsertChannels(ctx, []Channel{{Key: 10, Num: 1, Name: "TF1", Category: "FR"}, {Key: 3, Name: "Sans numéro"}}, t1); err != nil {
		t.Fatal(err)
	}
	if total, stale, _ := st.StaleChannels(ctx, t1); total != 4 || stale != 2 {
		t.Errorf("périmées : %d/%d", stale, total)
	}
	if n, _ := st.PurgeChannels(ctx, t1); n != 2 {
		t.Errorf("purgées : %d", n)
	}
	if n, err := st.RelinkFavorites(ctx); err != nil || n != 1 {
		t.Fatalf("rattachés : %d %v", n, err)
	}
	if favs, _ := st.ChannelFavorites(ctx, pid); len(favs) != 1 || favs[0] != 10 {
		t.Errorf("favoris : %v", favs)
	}
	if _, err := st.SetChannelFavorite(ctx, pid, 10, false); err != nil {
		t.Fatal(err)
	}
	if favs, _ := st.ChannelFavorites(ctx, pid); len(favs) != 0 {
		t.Errorf("favori retiré : %v", favs)
	}
	if n, _ := st.DropChannels(ctx, []int64{3}); n != 1 {
		t.Errorf("retirées : %d", n)
	}
}
