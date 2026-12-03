package store

import (
	"context"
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
