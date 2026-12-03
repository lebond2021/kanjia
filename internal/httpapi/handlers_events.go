package httpapi

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"kanjia/internal/evsearch"
	"kanjia/internal/store"
)

// handleListEvents returns events newest first.
func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.EventFilter{
		LensID: q.Get("lens"),
		Type:   q.Get("type"),
		Types:  parseTypesCSV(q.Get("types")),
	}
	if v := q.Get("min_score"); v != "" {
		if fv, err := strconv.ParseFloat(v, 64); err == nil && fv > 0 {
			f.MinScore = fv
		}
	}
	f.FromMS = queryInt64(q.Get("from"))
	f.ToMS = queryInt64(q.Get("to"))
	f.Limit = int(queryInt64(q.Get("limit")))
	f.Offset = int(queryInt64(q.Get("offset")))
	if v := q.Get("handled"); v != "" {
		b := v == "1" || strings.EqualFold(v, "true")
		f.Handled = &b
	}
	if v := q.Get("clip"); v != "" {
		b := v == "1" || strings.EqualFold(v, "true")
		f.HasClip = &b
	}
	if v := q.Get("person"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil && id > 0 {
			f.PersonID = id
		}
	}
	// The `q` box takes a short phrase, not just a substring: word-like pieces
	// ("车", "昨天", "有切片") become filters, and whatever is left is matched
	// against lens, person and rule names. Explicit query parameters always win
	// over what the phrase implies.
	phrase := strings.TrimSpace(q.Get("q"))
	parsed := evsearch.Parse(phrase, time.Now())
	if f.Type == "" && len(f.Types) == 0 && len(parsed.Types) > 0 {
		f.Types = parsed.Types
	}
	if f.FromMS == 0 && parsed.FromMS > 0 {
		f.FromMS = parsed.FromMS
	}
	if f.ToMS == 0 && parsed.ToMS > 0 {
		f.ToMS = parsed.ToMS
	}
	if f.HasClip == nil && parsed.HasClip != nil {
		f.HasClip = parsed.HasClip
	}
	f.Query = parsed.Text
	if f.Query == "" && len(parsed.Types) == 0 && parsed.HasClip == nil && parsed.FromMS == 0 {
		// Nothing recognisable and no leftover text: this is not a search, so
		// do not let an empty Query drop into the name-matching SQL.
		f.Query = ""
	}
	events, err := s.d.Store.ListEvents(r.Context(), f)
	if err != nil {
		writeErr(w, err)
		return
	}
	total, err := s.d.Store.CountEvents(r.Context(), f)
	if err != nil {
		writeErr(w, err)
		return
	}
	if events == nil {
		events = []store.Event{}
	}
	// Attach recognised faces in one query instead of per row.
	if len(events) > 0 {
		ids := make([]int64, len(events))
		for i, ev := range events {
			ids[i] = ev.ID
		}
		if fm, err := s.d.Store.EventFacesFor(r.Context(), ids); err == nil {
			for i := range events {
				events[i].Faces = fm[events[i].ID]
			}
		}
	}
	// Echo back how the phrase was understood so the UI can show the chips and
	// nobody has to guess why a word narrowed the list.
	types := parsed.Types
	if types == nil {
		types = []string{}
	}
	chips := parsed.Chips
	if chips == nil {
		chips = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events": events,
		"count":  len(events),
		"total":  total,
		"parsed": map[string]any{
			"types": types,
			"from":  parsed.FromMS,
			"to":    parsed.ToMS,
			"clip":  parsed.HasClip,
			"text":  parsed.Text,
			"chips": chips,
		},
	})
}

// handleEventStats aggregates the events table.
func (s *Server) handleEventStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.Store.EventUsage(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleEventHandled flips the handled flag.
func (s *Server) handleEventHandled(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt64(r, "id")
	if err != nil {
		writeErr(w, errBadRequest("bad event id"))
		return
	}
	var body struct {
		Handled *bool `json:"handled"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	handled := true
	if body.Handled != nil {
		handled = *body.Handled
	}
	if err := s.d.Store.SetEventHandled(r.Context(), id, handled); err != nil {
		writeErr(w, err)
		return
	}
	ev, err := s.d.Store.GetEvent(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ev)
}

// handleDeleteEvent removes one event and its thumbnail.
func (s *Server) handleDeleteEvent(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt64(r, "id")
	if err != nil {
		writeErr(w, errBadRequest("bad event id"))
		return
	}
	ev, err := s.d.Store.DeleteEvent(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if ev.ThumbPath != "" {
		if err := os.Remove(ev.ThumbPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.d.Log.Warn("event thumbnail removal failed", "path", ev.ThumbPath, "err", err)
		}
	}
	if ev.ClipPath != "" {
		if err := os.Remove(ev.ClipPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.d.Log.Warn("event clip removal failed", "path", ev.ClipPath, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// handleEventClip serves the extracted clip.
func (s *Server) handleEventClip(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt64(r, "id")
	if err != nil {
		writeErr(w, errBadRequest("bad event id"))
		return
	}
	ev, err := s.d.Store.GetEvent(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if ev.ClipPath == "" {
		writeErr(w, errNotFound("event has no clip"))
		return
	}
	f, err := os.Open(ev.ClipPath)
	if err != nil {
		writeErr(w, errNotFound("clip is gone"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "clip.mp4", st.ModTime(), f)
}

// handleEventThumb serves the stored JPEG.
func (s *Server) handleEventThumb(w http.ResponseWriter, r *http.Request) {
	id, err := pathInt64(r, "id")
	if err != nil {
		writeErr(w, errBadRequest("bad event id"))
		return
	}
	ev, err := s.d.Store.GetEvent(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if ev.ThumbPath == "" {
		writeErr(w, errNotFound("event has no thumbnail"))
		return
	}
	f, err := os.Open(ev.ThumbPath)
	if err != nil {
		writeErr(w, errNotFound("thumbnail is gone"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "thumb.jpg", st.ModTime(), f)
}

func queryInt64(v string) int64 {
	if v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func pathInt64(r *http.Request, name string) (int64, error) {
	return strconv.ParseInt(r.PathValue(name), 10, 64)
}
