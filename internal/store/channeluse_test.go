package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Ticket #232: the channels a profile watches rise in its list; another profile's viewing does not count, rows from
// before profiles were recorded count for the account, a brief zap does not.
func TestChannelUse(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().Unix()
	add := func(user, profile, channel, secs int64, key string) {
		t.Helper()
		e := HistoryEntry{Key: key, UserID: user, ProfileID: profile, Username: "u", Kind: "live", TitleID: channel, Name: "c", StartedAt: now - secs, EndedAt: now}
		if err := st.AddHistory(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	add(1, 10, 100, 3600, "a")
	add(1, 11, 200, 7200, "b") // another profile of the account
	add(1, 0, 300, 600, "c")   // before profiles were recorded
	add(1, 10, 400, 20, "d")   // a zap
	use, err := st.ChannelUse(ctx, 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if use[100] != 3600 || use[300] != 600 || use[200] != 0 || use[400] != 0 {
		t.Fatalf("ChannelUse = %v", use)
	}
}

// Ticket #231: the last channel a profile watched live, not a replay nor another profile's, within the window.
func TestLastLive(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().Unix()
	for _, e := range []HistoryEntry{
		{Key: "a", UserID: 1, ProfileID: 10, Username: "u", Kind: "live", TitleID: 100, Name: "c", StartedAt: now - 900, EndedAt: now - 600},
		{Key: "b", UserID: 1, ProfileID: 10, Username: "u", Kind: "live", TitleID: 200, Name: "c", Detail: "replay", StartedAt: now - 300, EndedAt: now - 120},
		{Key: "c", UserID: 1, ProfileID: 11, Username: "u", Kind: "live", TitleID: 300, Name: "c", StartedAt: now - 200, EndedAt: now - 60},
	} {
		if err := st.AddHistory(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	ch, ended, ok, err := st.LastLive(ctx, 1, 10, time.Now().Add(-time.Hour))
	if err != nil || !ok || ch != 100 || ended.Unix() != now-600 {
		t.Fatalf("LastLive = %d %v %v %v", ch, ended, ok, err)
	}
	if _, _, ok, _ := st.LastLive(ctx, 1, 10, time.Now().Add(-time.Minute)); ok {
		t.Fatal("a channel stopped before the window must not be offered")
	}
}
