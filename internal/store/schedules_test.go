package store

import (
	"context"
	"testing"
)

func TestScheduleLifecycle(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()

	sc, err := st.CreateSchedule(ctx, Schedule{
		Name: "夜间看守", Enabled: true, Days: 1<<0 | 1<<6, StartMin: 22 * 60, EndMin: 6 * 60,
		LensID: "cam#1", Motion: true, AI: true, Notify: false,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if sc.ID == 0 || sc.CreatedAt == 0 {
		t.Fatalf("create returned an incomplete row: %+v", sc)
	}

	list, err := st.ListSchedules(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v len=%d", err, len(list))
	}
	if !list[0].Enabled || list[0].Notify || list[0].Days != 65 {
		t.Fatalf("round trip lost fields: %+v", list[0])
	}

	sc.Motion = false
	sc.Notify = true
	sc.Name = "夜间看守 2"
	upd, err := st.UpdateSchedule(ctx, sc)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if upd.Motion || !upd.Notify || upd.Name != "夜间看守 2" {
		t.Fatalf("update did not stick: %+v", upd)
	}

	if err := st.DeleteSchedule(ctx, sc.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := st.GetSchedule(ctx, sc.ID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := st.DeleteSchedule(ctx, sc.ID); err != ErrNotFound {
		t.Fatalf("second delete: expected ErrNotFound, got %v", err)
	}
}

func TestScheduleRequiresName(t *testing.T) {
	st := openTemp(t)
	if _, err := st.CreateSchedule(context.Background(), Schedule{Name: "  "}); err == nil {
		t.Fatal("expected an error for an empty name")
	}
}

func TestEventsBeforeTypes(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	for _, typ := range []string{"person", "person", "vehicle"} {
		if _, err := st.InsertEvent(ctx, Event{LensID: "cam1#1", Type: typ, StartMS: 1000, EndMS: 2000}); err != nil {
			t.Fatalf("insert %s: %v", typ, err)
		}
	}
	got, err := st.EventsBeforeTypes(ctx, []string{"person"}, 5000, 10)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 person events, got %d", len(got))
	}
	for _, ev := range got {
		if ev.Type != "person" {
			t.Fatalf("filter leaked %q", ev.Type)
		}
	}
	all, err := st.EventsBeforeTypes(ctx, nil, 5000, 10)
	if err != nil || len(all) != 3 {
		t.Fatalf("empty type list should match everything: %v len=%d", err, len(all))
	}
}
