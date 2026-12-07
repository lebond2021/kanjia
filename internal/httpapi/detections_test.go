package httpapi

import "testing"

func TestParseBucket(t *testing.T) {
	cases := map[string]int64{
		"":        300_000,
		"1m":      60_000,
		"5m":      300_000,
		"15m":     900_000,
		"1h":      3_600_000,
		"6h":      21_600_000,
		"60000":   60_000,
		"3600000": 3_600_000,
	}
	for in, want := range cases {
		got, ok := parseBucket(in)
		if !ok || got != want {
			t.Fatalf("parseBucket(%q) = %d,%v want %d,true", in, got, ok, want)
		}
	}
	for _, bad := range []string{"2s", "0", "1000", "99h", "abc", "-60000"} {
		if _, ok := parseBucket(bad); ok {
			t.Fatalf("parseBucket(%q) should fail", bad)
		}
	}
}

func TestParseTypesCSV(t *testing.T) {
	got := parseTypesCSV("person, VEHICLE ,person,,bogus,motion")
	want := []string{"person", "vehicle", "motion"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	if parseTypesCSV("") != nil {
		t.Fatal("empty input should mean no filter")
	}
	if parseTypesCSV("bogus") != nil {
		t.Fatal("unknown types must be dropped, not passed through")
	}
}
