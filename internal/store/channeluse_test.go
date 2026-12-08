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
