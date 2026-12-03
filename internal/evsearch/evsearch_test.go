package evsearch

import (
	"testing"
	"time"
)

func at(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.Local)
}

func TestParseTypesAndLeftoverText(t *testing.T) {
	now := at(2026, 12, 4, 19, 30)
	q := Parse("车 indoor", now)
	if len(q.Types) != 1 || q.Types[0] != "vehicle" {
		t.Fatalf("types = %v", q.Types)
	}
	if q.Text != "indoor" {
		t.Fatalf("text = %q, want indoor", q.Text)
	}
	if q.FromMS != 0 || q.ToMS != 0 {
		t.Fatalf("no time word should leave the window open: %d..%d", q.FromMS, q.ToMS)
	}
}

func TestParseYesterday(t *testing.T) {
	now := at(2026, 12, 4, 19, 30)
	q := Parse("人 昨天", now)
	wantFrom := at(2026, 12, 3, 0, 0).UnixMilli()
	wantTo := at(2026, 12, 4, 0, 0).UnixMilli()
	if q.FromMS != wantFrom || q.ToMS != wantTo {
		t.Fatalf("window = %d..%d, want %d..%d", q.FromMS, q.ToMS, wantFrom, wantTo)
	}
	if len(q.Types) != 1 || q.Types[0] != "person" {
		t.Fatalf("types = %v", q.Types)
	}
	// "人" must be gone from the leftover text, otherwise it would be searched
	// as a person name.
	if q.Text != "" {
		t.Fatalf("text = %q, want empty", q.Text)
	}
}

func TestParseClockNarrowsTodayToNow(t *testing.T) {
	now := at(2026, 12, 4, 9, 15)
	q := Parse("今天上午", now)
	if q.FromMS != at(2026, 12, 4, 6, 0).UnixMilli() {
		t.Fatalf("from = %d", q.FromMS)
	}
	// The window cannot claim the future.
	if q.ToMS != now.UnixMilli() {
		t.Fatalf("to = %d, want now (%d)", q.ToMS, now.UnixMilli())
	}
}

func TestParseFaceBeatsPerson(t *testing.T) {
	q := Parse("人脸", at(2026, 12, 4, 12, 0))
	if len(q.Types) != 1 || q.Types[0] != "face" {
		t.Fatalf("types = %v, want face only", q.Types)
	}
	if q.Text != "" {
		t.Fatalf("text = %q, want empty", q.Text)
	}
}

func TestParseClipWords(t *testing.T) {
	yes := Parse("有切片", at(2026, 12, 4, 12, 0))
	if yes.HasClip == nil || !*yes.HasClip {
		t.Fatalf("want clip=true, got %v", yes.HasClip)
	}
	no := Parse("没有切片", at(2026, 12, 4, 12, 0))
	if no.HasClip == nil || *no.HasClip {
		t.Fatalf("want clip=false, got %v", no.HasClip)
	}
}

func TestParseEmpty(t *testing.T) {
	q := Parse("   ", at(2026, 12, 4, 12, 0))
	if len(q.Types) != 0 || q.Text != "" || q.HasClip != nil || q.FromMS != 0 {
		t.Fatalf("empty phrase produced %+v", q)
	}
}

func TestParseChipsAreReadable(t *testing.T) {
	q := Parse("车 昨天 有切片", at(2026, 12, 4, 12, 0))
	joined := ""
	for _, c := range q.Chips {
		joined += c + "|"
	}
	if joined != "车|昨天|有切片|" {
		t.Fatalf("chips = %q", joined)
	}
}
