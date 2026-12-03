package httpapi

import (
	"context"
	"net/http"
	"testing"

	"kanjia/internal/store"
)

func TestEventsSearchReturnsFilteredTotal(t *testing.T) {
	h := newHarness(t)
	seedLens(t, h)
	token := h.login(t)
	ctx := context.Background()

	mk := func(typ, clip string, start int64) int64 {
		t.Helper()
		id, err := h.st.InsertEvent(ctx, store.Event{
			LensID: "cam1#1", Type: typ, StartMS: start, EndMS: start + 1000,
			ClipPath: clip, Detections: "[]",
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	mk("person", "/clip/a.mp4", 1000)
	mk("vehicle", "", 2000)
	mk("vehicle", "/clip/b.mp4", 3000)

	res, body := h.do(t, http.MethodGet, "/api/events?type=vehicle&limit=1", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list: status=%d body=%v", res.StatusCode, body)
	}
	if n, _ := body["count"].(float64); n != 1 {
		t.Fatalf("page should carry one event, got %v", body["count"])
	}
	// The page is limited but the total is not: that is the whole point.
	if n, _ := body["total"].(float64); n != 2 {
		t.Fatalf("total should be 2, got %v", body["total"])
	}

	res, body = h.do(t, http.MethodGet, "/api/events?clip=1", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("clip filter: status=%d", res.StatusCode)
	}
	if n, _ := body["total"].(float64); n != 2 {
		t.Fatalf("clip=1 total should be 2, got %v", body["total"])
	}

	res, body = h.do(t, http.MethodGet, "/api/events?q=lens", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("query filter: status=%d", res.StatusCode)
	}
	if n, _ := body["total"].(float64); n != 3 {
		t.Fatalf("lens name search should match all 3, got %v", body["total"])
	}

	res, body = h.do(t, http.MethodGet, "/api/events?q=nothing-matches", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("empty query: status=%d", res.StatusCode)
	}
	if n, _ := body["total"].(float64); n != 0 {
		t.Fatalf("unknown query should match nothing, got %v", body["total"])
	}
	if list, ok := body["events"].([]any); !ok || len(list) != 0 {
		t.Fatalf("empty result should be an empty array, got %v", body["events"])
	}
}
