package store

import (
	"context"
	"errors"
	"testing"
)

func TestBoardLifecycle(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	hash := []byte("hash-1")
	b := Board{
		ID: "b1", Name: "客厅", Layout: "grid",
		Lenses: []string{"cam#1", "cam#2"}, ShowEvents: true, Enabled: true,
	}
	if err := st.CreateBoard(ctx, b, hash); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := st.GetBoard(ctx, "b1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != "客厅" || !got.ShowEvents || len(got.Lenses) != 2 || got.Lenses[1] != "cam#2" {
		t.Fatalf("unexpected board: %+v", got)
	}

	byToken, err := st.FindBoardByToken(ctx, hash)
	if err != nil || byToken.ID != "b1" {
		t.Fatalf("find by token: %+v %v", byToken, err)
	}
	if _, err := st.FindBoardByToken(ctx, []byte("nope")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}

	got.Layout = "wall"
	got.Lenses = []string{"cam#2"}
	if err := st.UpdateBoard(ctx, got); err != nil {
		t.Fatalf("update: %v", err)
	}
	again, _ := st.GetBoard(ctx, "b1")
	if again.Layout != "wall" || len(again.Lenses) != 1 {
		t.Fatalf("update not applied: %+v", again)
	}

	if err := st.RotateBoardToken(ctx, "b1", []byte("hash-2")); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if _, err := st.FindBoardByToken(ctx, hash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old token still resolves: %v", err)
	}
	if _, err := st.FindBoardByToken(ctx, []byte("hash-2")); err != nil {
		t.Fatalf("new token does not resolve: %v", err)
	}

	if err := st.DeleteBoard(ctx, "b1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := st.DeleteBoard(ctx, "b1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestBoardTouchThrottle(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	if err := st.CreateBoard(ctx, Board{ID: "b1", Name: "x", Layout: "grid", Enabled: true}, []byte("h")); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := st.TouchBoard(ctx, "b1", 1_000_000); err != nil {
		t.Fatalf("touch: %v", err)
	}
	first, _ := st.GetBoard(ctx, "b1")
	if first.LastSeenMs != 1_000_000 {
		t.Fatalf("first touch not recorded: %d", first.LastSeenMs)
	}
	// Inside the one-minute window the write is skipped.
	if err := st.TouchBoard(ctx, "b1", 1_030_000); err != nil {
		t.Fatalf("touch 2: %v", err)
	}
	second, _ := st.GetBoard(ctx, "b1")
	if second.LastSeenMs != 1_000_000 {
		t.Fatalf("throttle did not hold: %d", second.LastSeenMs)
	}
	if err := st.TouchBoard(ctx, "b1", 1_070_000); err != nil {
		t.Fatalf("touch 3: %v", err)
	}
	third, _ := st.GetBoard(ctx, "b1")
	if third.LastSeenMs != 1_070_000 {
		t.Fatalf("touch after window not recorded: %d", third.LastSeenMs)
	}
}

func TestAPIKeyLifecycle(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	k := APIKey{ID: "k1", Name: "grafana", Prefix: "abcdef0123", Scopes: []string{"read"}}
	if err := st.CreateAPIKey(ctx, k, []byte("h")); err != nil {
		t.Fatalf("create: %v", err)
	}
	list, err := st.ListAPIKeys(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %v", list, err)
	}
	if len(list[0].Scopes) != 1 || list[0].Scopes[0] != "read" {
		t.Fatalf("scopes round-trip: %+v", list[0].Scopes)
	}
	found, err := st.FindAPIKeyByPrefix(ctx, "abcdef0123")
	if err != nil || found.ID != "k1" {
		t.Fatalf("find: %+v %v", found, err)
	}
	if err := st.DeleteAPIKey(ctx, "k1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := st.FindAPIKeyByPrefix(ctx, "abcdef0123"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("still there: %v", err)
	}
}
