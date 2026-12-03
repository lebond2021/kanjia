package store

import (
	"context"
	"fmt"
	"testing"
)

// TestTrimTokensKeepsNewest makes sure the session list cannot grow without
// bound: every login inserts a token, and only the newest ones survive.
func TestTrimTokensKeepsNewest(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		tok := Token{
			ID:        "sess-" + string(rune('a'+i)),
			Kind:      "session",
			Subject:   "admin",
			Hash:      []byte{byte(i)},
			CreatedAt: int64(1000 + i),
		}
		if err := st.InsertToken(ctx, tok); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	// A different subject must not be touched.
	if err := st.InsertToken(ctx, Token{ID: "share-1", Kind: "share", Subject: "admin", Hash: []byte{9}, CreatedAt: 2000}); err != nil {
		t.Fatalf("insert share: %v", err)
	}

	n, err := st.TrimTokens(ctx, "admin", "session", 2)
	if err != nil {
		t.Fatalf("trim: %v", err)
	}
	if n != 3 {
		t.Fatalf("trimmed %d tokens, want 3", n)
	}
	left, err := st.ListTokens(ctx, "admin", "session", 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(left) != 2 {
		t.Fatalf("kept %d sessions, want 2", len(left))
	}
	if left[0].ID != "sess-e" || left[1].ID != "sess-d" {
		t.Fatalf("kept %s,%s; want newest two", left[0].ID, left[1].ID)
	}
	if shares, err := st.ListTokens(ctx, "admin", "share", 10); err != nil || len(shares) != 1 {
		t.Fatalf("share tokens were touched: %d %v", len(shares), err)
	}
	if n, err := st.TrimTokens(ctx, "admin", "session", 0); err != nil || n != 0 {
		t.Fatalf("keep=0 trimmed %d, want 0", n)
	}
}

// TestTrimTokensBreaksCreatedAtTies covers the case that broke logins: several
// sessions can share one millisecond (a script logs in twice, a browser opens
// two tabs), and ORDER BY created_at alone then picks an arbitrary twenty. The
// token that was just issued could be the one dropped, which looks exactly like
// "invalid or expired token" on the very next request.
func TestTrimTokensBreaksCreatedAtTies(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	const same = int64(1700000000000)
	for i := 0; i < 25; i++ {
		tok := Token{
			ID:        fmt.Sprintf("tie-%02d", i),
			Kind:      "session",
			Subject:   "admin",
			Hash:      []byte{byte(i), 0x7f},
			CreatedAt: same,
		}
		if err := st.InsertToken(ctx, tok); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	if _, err := st.TrimTokens(ctx, "admin", "session", 20); err != nil {
		t.Fatalf("trim: %v", err)
	}
	left, err := st.ListTokens(ctx, "admin", "session", 30)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(left) != 20 {
		t.Fatalf("kept %d, want 20", len(left))
	}
	seen := map[string]bool{}
	for _, tk := range left {
		seen[tk.ID] = true
	}
	if seen["tie-04"] {
		t.Fatalf("oldest token survived the trim")
	}
	if !seen["tie-24"] {
		t.Fatalf("the token that was just issued was trimmed away")
	}
}
