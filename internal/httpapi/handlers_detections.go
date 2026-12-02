package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"kanjia/internal/store"
)

// detectionTypes is the allowlist accepted by the detection index. It mirrors
// config.eventTypes; unknown values are dropped instead of failing the request
// so a newer UI against an older server still works.
var detectionTypes = map[string]bool{
	"person": true, "vehicle": true, "pet": true, "motion": true, "object": true,
}

func parseTypesCSV(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, 4)
	for _, part := range strings.Split(v, ",") {
		t := strings.ToLower(strings.TrimSpace(part))
		if t == "" || !detectionTypes[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseBucket accepts a millisecond count or one of 1m/5m/15m/30m/1h/6h.
func parseBucket(v string) (int64, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return 300_000, true
	case "1m":
		return 60_000, true
	case "5m":
		return 300_000, true
	case "15m":
		return 900_000, true
	case "30m":
		return 1_800_000, true
	case "1h":
		return 3_600_000, true
	case "6h":
		return 21_600_000, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, false
	}
	if n < 10_000 || n > 21_600_000 {
		return 0, false
	}
	return n, true
}

// handleDetections backs the playback detection index: one histogram query for
// the ribbon plus a capped event list for the thumbnails.
func (s *Server) handleDetections(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from := queryInt64(q.Get("from"))
	to := queryInt64(q.Get("to"))
	if from <= 0 || to <= from {
		writeErr(w, errBadRequest("from 与 to 必须是毫秒时间戳，且 to > from"))
		return
	}
	bucket, ok := parseBucket(q.Get("bucket"))
	if !ok {
		writeErr(w, errBadRequest("bucket 必须是毫秒数或 1m/5m/15m/30m/1h/6h"))
		return
	}
	types := parseTypesCSV(q.Get("types"))
	lens := q.Get("lens")
	points, err := s.d.Store.DetectionBuckets(r.Context(), lens, from, to, bucket, types)
	if err != nil {
		writeErr(w, err)
		return
	}
	total := 0
	for _, p := range points {
		total += p.Count
	}

	limit := int(queryInt64(q.Get("limit")))
	if limit <= 0 {
		limit = 300
	}
	if limit > 500 {
		limit = 500
	}
	minScore := 0.0
	if v := q.Get("min_score"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			minScore = f
		}
	}
	events, err := s.d.Store.ListEvents(r.Context(), store.EventFilter{
		LensID:   lens,
		Types:    types,
		MinScore: minScore,
		FromMS:   from,
		ToMS:     to,
		Limit:    limit,
		Offset:   int(queryInt64(q.Get("offset"))),
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	if events == nil {
		events = []store.Event{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from_ms": from,
		"to_ms":   to,
		"bucket":  bucket,
		"types":   types,
		"total":   total,
		"points":  points,
		"items":   events,
	})
}
