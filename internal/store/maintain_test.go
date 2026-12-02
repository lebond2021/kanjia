package store

import (
	"context"
	"testing"
)

// Maintain must be safe to call on a live database (it runs hourly in the
// retention loop) and must leave the store usable afterwards.
func TestMaintainKeepsStoreUsable(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	if err := st.Maintain(ctx); err != nil {
		t.Fatalf("maintain: %v", err)
	}
	if _, err := st.Counts(ctx); err != nil {
		t.Fatalf("counts after maintain: %v", err)
	}
	if err := st.SetSetting(ctx, "k", "v"); err != nil {
		t.Fatalf("set after maintain: %v", err)
	}
	got, _, err := st.Setting(ctx, "k")
	if err != nil {
		t.Fatalf("get after maintain: %v", err)
	}
	if got != "v" {
		t.Fatalf("setting after maintain = %q", got)
	}
}

// Footprint reports the real files; a checkpointed WAL is normally small, but
// the numbers must never be negative or bogus.
func TestFootprint(t *testing.T) {
	st := openTemp(t)
	if err := st.SetSetting(context.Background(), "k", "v"); err != nil {
		t.Fatal(err)
	}
	db, wal := st.Footprint()
	if db <= 0 {
		t.Fatalf("db size = %d, want > 0", db)
	}
	if wal < 0 {
		t.Fatalf("wal size = %d, want >= 0", wal)
	}
}
