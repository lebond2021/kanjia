package store

import (
	"context"
	"testing"
)

// seedAudit writes a small trail with two actors and three actions so the
// filters have something to disagree about.
func seedAudit(t *testing.T, st *Store) {
	t.Helper()
	ctx := context.Background()
	rows := []struct {
		actor, action, detail string
	}{
		{"admin", "camera.create", "cam1 院子"},
		{"admin", "camera.update", "cam1"},
		{"admin", "board.create", "大屏"},
		{"viewer", "logout", ""},
		{"admin", "camera.delete", "cam9"},
	}
	for _, r := range rows {
		if err := st.Audit(ctx, r.actor, r.action, r.detail, "10.0.0.1"); err != nil {
			t.Fatalf("audit: %v", err)
		}
	}
}

func TestListAuditFilteredByActorAndAction(t *testing.T) {
	st := openTemp(t)
	defer st.Close()
	seedAudit(t, st)
	ctx := context.Background()

	all, err := st.ListAuditFiltered(ctx, AuditFilter{Limit: 50})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 5 {
		t.Fatalf("all = %d rows, want 5", len(all))
	}
	if all[0].Action != "camera.delete" {
		t.Fatalf("newest first, got %q", all[0].Action)
	}

	admin, err := st.ListAuditFiltered(ctx, AuditFilter{Actor: "admin", Limit: 50})
	if err != nil {
		t.Fatalf("by actor: %v", err)
	}
	if len(admin) != 4 {
		t.Fatalf("admin rows = %d, want 4", len(admin))
	}

	cams, err := st.ListAuditFiltered(ctx, AuditFilter{Action: "camera.update", Limit: 50})
	if err != nil {
		t.Fatalf("by action: %v", err)
	}
	if len(cams) != 1 || cams[0].Detail != "cam1" {
		t.Fatalf("camera.update rows = %+v", cams)
	}
}

func TestListAuditFilteredByQueryAndPaging(t *testing.T) {
	st := openTemp(t)
	defer st.Close()
	seedAudit(t, st)
	ctx := context.Background()

	// The query has to reach the detail column, not just the action name.
	hit, err := st.ListAuditFiltered(ctx, AuditFilter{Query: "院子", Limit: 50})
	if err != nil {
		t.Fatalf("by query: %v", err)
	}
	if len(hit) != 1 || hit[0].Action != "camera.create" {
		t.Fatalf("query rows = %+v", hit)
	}

	first, err := st.ListAuditFiltered(ctx, AuditFilter{Limit: 2})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if len(first) != 2 {
		t.Fatalf("page 1 = %d rows", len(first))
	}
	second, err := st.ListAuditFiltered(ctx, AuditFilter{Limit: 2, BeforeID: first[len(first)-1].ID})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if len(second) != 2 {
		t.Fatalf("page 2 = %d rows", len(second))
	}
	if second[0].ID >= first[len(first)-1].ID {
		t.Fatalf("page 2 starts at %d, which is not below the cursor %d", second[0].ID, first[len(first)-1].ID)
	}
	for _, a := range first {
		for _, b := range second {
			if a.ID == b.ID {
				t.Fatalf("row %d appeared on both pages", a.ID)
			}
		}
	}
}

func TestListAuditFilteredRespectsTimeWindow(t *testing.T) {
	st := openTemp(t)
	defer st.Close()
	ctx := context.Background()
	seedAudit(t, st)

	rows, err := st.ListAuditFiltered(ctx, AuditFilter{Limit: 50})
	if err != nil || len(rows) == 0 {
		t.Fatalf("seed: %v", err)
	}
	newest := rows[0].TSMS
	// A window that starts after everything was written returns nothing.
	empty, err := st.ListAuditFiltered(ctx, AuditFilter{SinceMS: newest + 1000, Limit: 50})
	if err != nil {
		t.Fatalf("since: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("since future = %d rows, want 0", len(empty))
	}
	some, err := st.ListAuditFiltered(ctx, AuditFilter{UntilMS: rows[len(rows)-1].TSMS, Limit: 50})
	if err != nil {
		t.Fatalf("until: %v", err)
	}
	if len(some) == 0 {
		t.Fatalf("until oldest returned nothing")
	}
}

func TestAuditFacetsCountsWhatIsThere(t *testing.T) {
	st := openTemp(t)
	defer st.Close()
	seedAudit(t, st)

	actions, actors, err := st.AuditFacets(context.Background())
	if err != nil {
		t.Fatalf("facets: %v", err)
	}
	if len(actors) != 2 {
		t.Fatalf("actors = %v", actors)
	}
	found := false
	for _, a := range actions {
		if a.Action == "camera.update" && a.Count == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("camera.update missing from %+v", actions)
	}
}
