package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"kanjia/internal/store"
)

// handleAudit returns a page of the audit trail. The trail is the record of
// who changed what, so it is admin-only — a viewer account has no business
// reading other people's logins.
func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AuditFilter{
		Actor:  strings.TrimSpace(q.Get("actor")),
		Action: strings.TrimSpace(q.Get("action")),
		Query:  strings.TrimSpace(q.Get("q")),
		Limit:  100,
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > 500 {
			writeErr(w, errBadRequest("limit must be between 1 and 500"))
			return
		}
		f.Limit = n
	}
	for _, p := range []struct {
		name string
		dst  *int64
	}{{"since", &f.SinceMS}, {"until", &f.UntilMS}, {"before", &f.BeforeID}} {
		v := q.Get(p.name)
		if v == "" {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeErr(w, errBadRequest(p.name+" must be a non-negative integer"))
			return
		}
		*p.dst = n
	}

	entries, err := s.d.Store.ListAuditFiltered(r.Context(), f)
	if err != nil {
		writeErr(w, err)
		return
	}
	if entries == nil {
		entries = []store.AuditEntry{}
	}
	// The cursor is only offered when the page came back full: a short page is
	// the end of the trail, and a "load more" button that does nothing is worse
	// than no button.
	var next int64
	if len(entries) == f.Limit {
		next = entries[len(entries)-1].ID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"entries":     entries,
		"next_before": next,
		"limit":       f.Limit,
	})
}

// handleAuditFacets lists the actions and actors the trail actually contains.
func (s *Server) handleAuditFacets(w http.ResponseWriter, r *http.Request) {
	actions, actors, err := s.d.Store.AuditFacets(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if actions == nil {
		actions = []store.AuditActionCount{}
	}
	if actors == nil {
		actors = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "actions": actions, "actors": actors})
}
