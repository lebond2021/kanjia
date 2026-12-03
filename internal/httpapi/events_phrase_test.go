package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"kanjia/internal/store"
)

// The `q` box is a phrase, not a substring: words turn into filters and the
// rest stays a name lookup.
func TestEventsPhraseBecomesFilters(t *testing.T) {
	h := newHarness(t)
	seedLens(t, h)
	token := h.login(t)
	ctx := context.Background()

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	yesterday := today.AddDate(0, 0, -1)

	mk := func(typ string, start time.Time) int64 {
		t.Helper()
		id, err := h.st.InsertEvent(ctx, store.Event{
			LensID: "cam1#1", Type: typ,
			StartMS: start.UnixMilli(), EndMS: start.Add(time.Second).UnixMilli(),
			Detections: "[]",
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	mk("vehicle", today.Add(9*time.Hour))
	mk("person", today.Add(10*time.Hour))
	mk("vehicle", yesterday.Add(9*time.Hour))

	// "车" narrows to vehicles: two of the three events.
	res, body := h.do(t, http.MethodGet, "/api/events?q="+escape("车"), token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("phrase: status=%d body=%v", res.StatusCode, body)
	}
	if n, _ := body["total"].(float64); n != 2 {
		t.Fatalf("車 should match 2 events, got %v", body["total"])
	}
	parsed, _ := body["parsed"].(map[string]any)
	if parsed == nil {
		t.Fatalf("response should echo the parse, got %v", body)
	}
	if chips, _ := parsed["chips"].([]any); len(chips) != 1 || chips[0] != "车" {
		t.Fatalf("chips = %v", parsed["chips"])
	}

	// "昨天" restricts to the previous day: one vehicle.
	res, body = h.do(t, http.MethodGet, "/api/events?q="+escape("车 昨天"), token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("yesterday: status=%d body=%v", res.StatusCode, body)
	}
	if n, _ := body["total"].(float64); n != 1 {
		t.Fatalf("car yesterday should match 1 event, got %v", body["total"])
	}

	// An explicit type parameter wins over the phrase.
	res, body = h.do(t, http.MethodGet, "/api/events?q="+escape("车")+"&type=person", token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("explicit type: status=%d body=%v", res.StatusCode, body)
	}
	if n, _ := body["total"].(float64); n != 1 {
		t.Fatalf("explicit type should win, got %v", body["total"])
	}
	for _, ev := range body["events"].([]any) {
		if typ := ev.(map[string]any)["type"]; typ != "person" {
			t.Fatalf("explicit type leaked a %v event", typ)
		}
	}

	// Unrecognised words still search names: no match keeps the list empty
	// instead of returning everything.
	res, body = h.do(t, http.MethodGet, "/api/events?q="+escape("zzzz"), token, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("unknown word: status=%d body=%v", res.StatusCode, body)
	}
	if n, _ := body["total"].(float64); n != 0 {
		t.Fatalf("unknown word should match nothing, got %v", body["total"])
	}
}

func escape(s string) string {
	out := ""
	for _, r := range []byte(s) {
		out += fmt.Sprintf("%%%02X", r)
	}
	return out
}
