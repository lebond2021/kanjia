package store

import (
	"context"
	"path/filepath"
	"testing"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// ExecForTest runs a statement and fails the test on error.
func (s *Store) ExecForTest(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func TestOpenCreatesSchema(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	n, err := st.CountUsers(ctx)
	if err != nil {
		t.Fatalf("count users: %v", err)
	}
	if n != 0 {
		t.Fatalf("fresh db has %d users, want 0", n)
	}
}

func TestUserRoundTrip(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	if _, err := st.GetUserByName(ctx, "admin"); err != ErrNotFound {
		t.Fatalf("missing user: err = %v, want ErrNotFound", err)
	}
	u := User{ID: "u1", Username: "admin", PasswordHash: "$argon2id$x", MustChangePassword: true}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := st.GetUserByName(ctx, "admin")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ID != "u1" || !got.MustChangePassword || got.CreatedAt == 0 {
		t.Fatalf("unexpected user: %+v", got)
	}
	if err := st.UpdatePassword(ctx, "u1", "$argon2id$y"); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, _ = st.GetUserByName(ctx, "admin")
	if got.PasswordHash != "$argon2id$y" || got.MustChangePassword {
		t.Fatalf("password not updated: %+v", got)
	}
	if err := st.CreateUser(ctx, User{ID: "u2", Username: "admin", PasswordHash: "x"}); err == nil {
		t.Fatal("duplicate username must fail")
	}
}

func TestTokens(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	tok := Token{ID: "t1", Kind: "session", Subject: "admin", Hash: []byte{1, 2, 3}, ExpiresMs: 42}
	if err := st.InsertToken(ctx, tok); err != nil {
		t.Fatalf("insert: %v", err)
	}
	got, err := st.FindToken(ctx, []byte{1, 2, 3})
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got.ID != "t1" || got.ExpiresMs != 42 {
		t.Fatalf("unexpected token: %+v", got)
	}
	if _, err := st.FindToken(ctx, []byte{9, 9}); err != ErrNotFound {
		t.Fatalf("unknown hash: err = %v", err)
	}
	if err := st.TouchToken(ctx, "t1", 1234); err != nil {
		t.Fatalf("touch: %v", err)
	}
	got, _ = st.FindToken(ctx, []byte{1, 2, 3})
	if got.LastUsedMs != 1234 {
		t.Fatalf("last_used = %d, want 1234", got.LastUsedMs)
	}
	if n, err := st.DeleteExpiredTokens(ctx, 100); err != nil || n != 1 {
		t.Fatalf("purge: n=%d err=%v", n, err)
	}
	if err := st.DeleteToken(ctx, "t1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

func TestSettings(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	if _, ok, err := st.Setting(ctx, "k"); err != nil || ok {
		t.Fatalf("missing setting: ok=%v err=%v", ok, err)
	}
	if err := st.SetSetting(ctx, "k", "v1"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := st.SetSetting(ctx, "k", "v2"); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	v, ok, err := st.Setting(ctx, "k")
	if err != nil || !ok || v != "v2" {
		t.Fatalf("get = %q ok=%v err=%v", v, ok, err)
	}
}

func TestCountsAndAudit(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	st.ExecForTest(t, `INSERT INTO cameras(id, name, created_at, updated_at) VALUES ('c1','yard',1,1)`)
	st.ExecForTest(t, `INSERT INTO lenses(id, camera_id) VALUES ('c1#1','c1')`)
	st.ExecForTest(t, `INSERT INTO segments(lens_id, path, start_ms, end_ms, created_at) VALUES ('c1#1','/x.mp4',1,2,3)`)
	st.ExecForTest(t, `INSERT INTO events(lens_id, type, start_ms, end_ms, created_at) VALUES ('c1#1','person',1,2,3)`)

	got, err := st.Counts(ctx)
	if err != nil {
		t.Fatalf("counts: %v", err)
	}
	want := Stats{Cameras: 1, Lenses: 1, Segments: 1, Events: 1}
	if got != want {
		t.Fatalf("counts = %+v, want %+v", got, want)
	}
	if err := st.Audit(ctx, "admin", "test", "detail", "127.0.0.1"); err != nil {
		t.Fatalf("audit: %v", err)
	}
}

func TestForeignKeyCascade(t *testing.T) {
	st := openTemp(t)
	st.ExecForTest(t, `INSERT INTO cameras(id, name, created_at, updated_at) VALUES ('c1','yard',1,1)`)
	st.ExecForTest(t, `INSERT INTO lenses(id, camera_id) VALUES ('c1#1','c1')`)
	st.ExecForTest(t, `DELETE FROM cameras WHERE id = 'c1'`)
	var n int
	if err := st.DB().QueryRow(`SELECT COUNT(1) FROM lenses`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("lenses left after camera delete: %d", n)
	}
}
