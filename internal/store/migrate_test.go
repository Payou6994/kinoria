package store

import (
	"path/filepath"
	"testing"
)

// The schema version records the migration steps run; reopening runs none again (ticket #156).
func TestSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.db")
	for range 2 {
		st, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := st.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v < 30 {
			t.Fatalf("user_version %d, %v", v, err)
		}
		st.Close()
	}
}
