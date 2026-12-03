package store

import (
	"context"
	"testing"
)

// seedSearchFixture builds two lenses, one person and a handful of events that
// differ in every field the search box and the filter chips can touch.
func seedSearchFixture(t *testing.T, st *Store) {
	t.Helper()
	ctx := context.Background()
	st.ExecForTest(t, `INSERT INTO cameras (id, name, created_at, updated_at) VALUES ('cam1', '院子', 1, 1)`)
	st.ExecForTest(t, `INSERT INTO lenses (id, camera_id, channel, name) VALUES ('cam1#1', 'cam1', 1, '院门')`)
	st.ExecForTest(t, `INSERT INTO lenses (id, camera_id, channel, name) VALUES ('cam1#2', 'cam1', 2, '车库')`)
	p, err := st.CreatePerson(ctx, "奶奶", "")
	if err != nil {
		t.Fatalf("create person: %v", err)
	}

	mk := func(lens, typ string, start int64, score float64, clip, zones string) int64 {
		t.Helper()
		id, err := st.InsertEvent(ctx, Event{
			LensID: lens, Type: typ, StartMS: start, EndMS: start + 1000,
			Score: score, ClipPath: clip, Zones: zones, Detections: "[]",
		})
		if err != nil {
			t.Fatalf("insert event: %v", err)
		}
		return id
	}
	gate := mk("cam1#1", "person", 1000, 0.8, "/clip/a.mp4", `{"rule":"门口"}`)
	mk("cam1#1", "vehicle", 2000, 0.6, "", "")
	mk("cam1#2", "pet", 3000, 0.4, "/clip/b.mp4", "")
	if err := st.ReplaceEventFaces(ctx, gate, []EventFace{{EventID: gate, PersonID: p.ID, Name: "奶奶", Score: 0.9}}); err != nil {
		t.Fatalf("insert face: %v", err)
	}
}

func ids(evs []Event) []int64 {
	out := make([]int64, len(evs))
	for i, e := range evs {
		out[i] = e.ID
	}
	return out
}

func TestEventSearchByPersonRuleAndLens(t *testing.T) {
	st := openTemp(t)
	seedSearchFixture(t, st)
	ctx := context.Background()

	cases := []struct {
		name  string
		q     string
		wantN int
	}{
		{"face name", "奶奶", 1},
		{"rule name", "门口", 1},
		{"lens name", "车库", 1},
		{"case insensitive lens", "院门", 2},
		{"no match", "无人机", 0},
	}
	for _, c := range cases {
		evs, err := st.ListEvents(ctx, EventFilter{Query: c.q, Limit: 50})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(evs) != c.wantN {
			t.Fatalf("%s: got %d events, want %d", c.name, len(evs), c.wantN)
		}
		n, err := st.CountEvents(ctx, EventFilter{Query: c.q})
		if err != nil {
			t.Fatalf("%s count: %v", c.name, err)
		}
		if n != c.wantN {
			t.Fatalf("%s: count %d, want %d", c.name, n, c.wantN)
		}
	}
}

func TestEventFilterByClipAndPerson(t *testing.T) {
	st := openTemp(t)
	seedSearchFixture(t, st)
	ctx := context.Background()

	yes, no := true, false
	withClip, err := st.ListEvents(ctx, EventFilter{HasClip: &yes, Limit: 50})
	if err != nil {
		t.Fatalf("clip filter: %v", err)
	}
	if len(withClip) != 2 {
		t.Fatalf("clip=1: got %d, want 2", len(withClip))
	}
	without, err := st.ListEvents(ctx, EventFilter{HasClip: &no, Limit: 50})
	if err != nil {
		t.Fatalf("no clip filter: %v", err)
	}
	if len(without) != 1 || without[0].Type != "vehicle" {
		t.Fatalf("clip=0: got %v", ids(without))
	}

	persons, err := st.ListPersons(ctx)
	if err != nil || len(persons) != 1 {
		t.Fatalf("persons: %v %v", persons, err)
	}
	evs, err := st.ListEvents(ctx, EventFilter{PersonID: persons[0].ID, Limit: 50})
	if err != nil {
		t.Fatalf("person filter: %v", err)
	}
	if len(evs) != 1 || evs[0].Type != "person" {
		t.Fatalf("person filter: got %v", ids(evs))
	}
	n, err := st.CountEvents(ctx, EventFilter{PersonID: persons[0].ID})
	if err != nil || n != 1 {
		t.Fatalf("person count: %d %v", n, err)
	}
}

// The total must reflect the filter, not the page, otherwise the UI would show
// "60+" forever and never tell the operator the search is empty.
func TestCountEventsMatchesFilterNotPage(t *testing.T) {
	st := openTemp(t)
	seedSearchFixture(t, st)
	ctx := context.Background()

	page, err := st.ListEvents(ctx, EventFilter{Limit: 2})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	total, err := st.CountEvents(ctx, EventFilter{})
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if len(page) != 2 || total != 3 {
		t.Fatalf("page %d total %d, want 2 and 3", len(page), total)
	}
}
