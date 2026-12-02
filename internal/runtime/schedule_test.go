package runtime

import (
	"testing"
	"time"

	"kanjia/internal/store"
)

func at(t *testing.T, s string) time.Time {
	t.Helper()
	tm, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return tm
}

func TestScheduleActiveWeekdayWindow(t *testing.T) {
	// Monday 09:00–12:00.
	sc := store.Schedule{Enabled: true, Days: 1 << 0, StartMin: 9 * 60, EndMin: 12 * 60}
	cases := []struct {
		when string
		want bool
	}{
		{"2026-12-01 08:59", false}, // Monday before the window (2026-11-30 is Monday)
		{"2026-11-30 09:00", true},
		{"2026-11-30 11:59", true},
		{"2026-11-30 12:00", false},
		{"2026-12-01 10:00", false}, // Tuesday
	}
	for _, c := range cases {
		if got := scheduleActive(sc, at(t, c.when)); got != c.want {
			t.Errorf("%s: got %v want %v", c.when, got, c.want)
		}
	}
}

func TestScheduleActiveWrapsMidnight(t *testing.T) {
	// Monday 22:00 → 06:00 (belongs to Monday night + Tuesday early morning).
	sc := store.Schedule{Enabled: true, Days: 1 << 0, StartMin: 22 * 60, EndMin: 6 * 60}
	cases := []struct {
		when string
		want bool
	}{
		{"2026-11-30 21:59", false},
		{"2026-11-30 22:00", true},
		{"2026-11-30 23:59", true},
		{"2026-12-01 00:00", true}, // Tuesday 00:00 still Monday's window
		{"2026-12-01 05:59", true},
		{"2026-12-01 06:00", false},
		{"2026-12-01 22:00", false}, // Tuesday night is not scheduled
	}
	for _, c := range cases {
		if got := scheduleActive(sc, at(t, c.when)); got != c.want {
			t.Errorf("%s: got %v want %v", c.when, got, c.want)
		}
	}
}

func TestScheduleActiveIgnoresDisabledAndEmpty(t *testing.T) {
	base := store.Schedule{Days: 127, StartMin: 0, EndMin: 1439}
	if scheduleActive(store.Schedule{Enabled: false, Days: 127, StartMin: 0, EndMin: 1439}, at(t, "2026-11-30 10:00")) {
		t.Fatal("disabled schedule must never be active")
	}
	if scheduleActive(store.Schedule{Enabled: true, Days: 127, StartMin: 600, EndMin: 600}, at(t, "2026-11-30 10:00")) {
		t.Fatal("zero-length window must never be active")
	}
	if !scheduleActive(store.Schedule{Enabled: true, Days: base.Days, StartMin: 0, EndMin: 1439}, at(t, "2026-11-30 00:00")) {
		t.Fatal("full-day window should cover midnight")
	}
}

func TestPlanAllowsTriState(t *testing.T) {
	if !planAllows(-1) {
		t.Error("no plan must pass")
	}
	if planAllows(0) {
		t.Error("plan outside window must block")
	}
	if !planAllows(1) {
		t.Error("plan inside window must pass")
	}
}

func TestDayLabels(t *testing.T) {
	if got := DayLabels(1<<0 | 1<<5); got != "一六" {
		t.Errorf("got %q", got)
	}
	if got := DayLabels(0); got != "无" {
		t.Errorf("got %q", got)
	}
}
