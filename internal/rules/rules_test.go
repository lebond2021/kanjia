package rules

import (
	"testing"
	"time"
)

func TestParseReadsRulesAndNames(t *testing.T) {
	raw := `{"rules":[
		{"id":"a","kind":"include","rect":[0.1,0.1,0.5,0.5]},
		{"id":"b","kind":"line","name":"门口","line":[0,0.5,1,0.5],"direction":"in","classes":["person"]},
		{"id":"c","kind":"dwell","rect":[0.2,0.2,0.3,0.3],"sec":10}
	]}`
	rs, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 3 {
		t.Fatalf("got %d rules", len(rs))
	}
	if rs[0].Name != "兴趣区" || rs[2].Name != "停留" {
		t.Fatalf("default names missing: %q %q", rs[0].Name, rs[2].Name)
	}
	if rs[1].Name != "门口" {
		t.Fatalf("explicit name lost: %q", rs[1].Name)
	}
}

func TestParseRejectsBrokenRules(t *testing.T) {
	cases := []string{
		`{"rules":[{"id":"a","kind":"include","rect":[0,0,0,0.5]}]}`,
		`{"rules":[{"id":"a","kind":"include","rect":[0.8,0,0.5,0.5]}]}`,
		`{"rules":[{"id":"a","kind":"nonsense"}]}`,
		`{"rules":[{"id":"a","kind":"line","line":[0.5,0.5,0.5,0.5]}]}`,
		`{"rules":[{"id":"a","kind":"line","line":[0,0.5,1,0.5],"direction":"sideways"}]}`,
	}
	for _, c := range cases {
		if _, err := Parse(c); err == nil {
			t.Fatalf("accepted a broken rule: %s", c)
		}
	}
	if rs, err := Parse(""); err != nil || rs != nil {
		t.Fatalf("empty settings should be no rules, got %v %v", rs, err)
	}
}

func TestIncludeFiltersEverythingElse(t *testing.T) {
	e := New([]Rule{{ID: "a", Kind: KindInclude, Rect: [4]float64{0.2, 0.2, 0.4, 0.4}}})
	if !e.Include() {
		t.Fatal("include rule not detected")
	}
	if !e.Allows("person", 0.3, 0.3) {
		t.Fatal("point inside the area was rejected")
	}
	if e.Allows("person", 0.9, 0.9) {
		t.Fatal("point outside the area was allowed")
	}

	empty := New(nil)
	if !empty.Allows("person", 0.9, 0.9) {
		t.Fatal("without include rules everything must pass")
	}
	if empty.Include() {
		t.Fatal("empty engine claims an include rule")
	}
}

func TestIncludeRespectsClasses(t *testing.T) {
	e := New([]Rule{{ID: "a", Kind: KindInclude, Rect: [4]float64{0, 0, 0.5, 0.5}, Classes: []string{"person"}}})
	if !e.Allows("person", 0.2, 0.2) {
		t.Fatal("person inside the area rejected")
	}
	// A car has no matching include rule, so it is outside every area.
	if e.Allows("vehicle", 0.2, 0.2) {
		t.Fatal("class filter ignored")
	}
}

func TestDwellFiresOnceAfterTheWait(t *testing.T) {
	e := New([]Rule{{ID: "d", Kind: KindDwell, Name: "沙发", Rect: [4]float64{0.2, 0.2, 0.3, 0.3}, Sec: 5}})
	start := time.Unix(1000, 0)
	tr := []Track{{ID: 7, Class: "person", Cx: 0.3, Cy: 0.3}}

	if got := e.Eval(tr, start); len(got) != 0 {
		t.Fatalf("fired immediately: %+v", got)
	}
	if got := e.Eval(tr, start.Add(3*time.Second)); len(got) != 0 {
		t.Fatalf("fired early: %+v", got)
	}
	got := e.Eval(tr, start.Add(5*time.Second))
	if len(got) != 1 || got[0].Rule.ID != "d" {
		t.Fatalf("dwell did not fire: %+v", got)
	}
	if got[0].TrackID != 7 {
		t.Fatalf("trigger lost the track id: %d", got[0].TrackID)
	}
	if again := e.Eval(tr, start.Add(9*time.Second)); len(again) != 0 {
		t.Fatalf("dwell fired twice: %+v", again)
	}

	// Leaving resets the clock, so a second stay fires again.
	e.Eval([]Track{{ID: 7, Class: "person", Cx: 0.9, Cy: 0.9}}, start.Add(10*time.Second))
	e.Eval(tr, start.Add(11*time.Second))
	if got := e.Eval(tr, start.Add(16*time.Second)); len(got) != 1 {
		t.Fatalf("second stay did not fire: %+v", got)
	}
}

func TestDwellUsesADefaultWhenSecIsMissing(t *testing.T) {
	e := New([]Rule{{ID: "d", Kind: KindDwell, Rect: [4]float64{0, 0, 1, 1}}})
	start := time.Unix(2000, 0)
	tr := []Track{{ID: 1, Class: "person", Cx: 0.5, Cy: 0.5}}
	e.Eval(tr, start)
	if got := e.Eval(tr, start.Add(time.Duration(DefaultDwellSec-1)*time.Second)); len(got) != 0 {
		t.Fatalf("fired before the default wait: %+v", got)
	}
	if got := e.Eval(tr, start.Add(time.Duration(DefaultDwellSec)*time.Second)); len(got) != 1 {
		t.Fatalf("default wait did not fire: %+v", got)
	}
}

func TestLineCrossingRespectsDirection(t *testing.T) {
	// A horizontal line at y=0.5, crossed from above (negative side) to below.
	base := Rule{ID: "l", Kind: KindLine, Name: "门口", Line: [4]float64{0, 0.5, 1, 0.5}}

	in := New([]Rule{func() Rule { r := base; r.Direction = "in"; return r }()})
	above := []Track{{ID: 3, Class: "person", Cx: 0.5, Cy: 0.3}}
	below := []Track{{ID: 3, Class: "person", Cx: 0.5, Cy: 0.7}}
	in.Eval(above, time.Unix(0, 0))
	if got := in.Eval(below, time.Unix(1, 0)); len(got) != 1 {
		t.Fatalf("in-direction crossing missed: %+v", got)
	}

	out := New([]Rule{func() Rule { r := base; r.Direction = "out"; return r }()})
	out.Eval(above, time.Unix(0, 0))
	if got := out.Eval(below, time.Unix(1, 0)); len(got) != 0 {
		t.Fatalf("wrong direction fired: %+v", got)
	}

	any := New([]Rule{base})
	any.Eval(below, time.Unix(0, 0))
	if got := any.Eval(above, time.Unix(1, 0)); len(got) != 1 {
		t.Fatalf("any-direction crossing missed: %+v", got)
	}
}

func TestLineIgnoresMovementOutsideTheSegment(t *testing.T) {
	// A short segment in the middle; the object passes far to the left of it.
	e := New([]Rule{{ID: "l", Kind: KindLine, Line: [4]float64{0.6, 0.5, 0.9, 0.5}}})
	e.Eval([]Track{{ID: 2, Class: "person", Cx: 0.1, Cy: 0.3}}, time.Unix(0, 0))
	if got := e.Eval([]Track{{ID: 2, Class: "person", Cx: 0.1, Cy: 0.7}}, time.Unix(1, 0)); len(got) != 0 {
		t.Fatalf("crossing outside the segment fired: %+v", got)
	}
}

func TestLineNeedsTwoFramesToEstablishASide(t *testing.T) {
	e := New([]Rule{{ID: "l", Kind: KindLine, Line: [4]float64{0, 0.5, 1, 0.5}}})
	// First sighting already below the line: there is no crossing yet, because
	// nothing was observed on the other side.
	if got := e.Eval([]Track{{ID: 9, Class: "person", Cx: 0.5, Cy: 0.7}}, time.Unix(0, 0)); len(got) != 0 {
		t.Fatalf("fired without a previous side: %+v", got)
	}
}

func TestStateIsDroppedForVanishedTracks(t *testing.T) {
	e := New([]Rule{{ID: "d", Kind: KindDwell, Rect: [4]float64{0, 0, 1, 1}, Sec: 2}})
	start := time.Unix(0, 0)
	e.Eval([]Track{{ID: 5, Class: "person", Cx: 0.5, Cy: 0.5}}, start)
	if len(e.seen) != 1 {
		t.Fatalf("state not tracked: %d", len(e.seen))
	}
	e.Eval(nil, start.Add(time.Second))
	if len(e.seen) != 0 {
		t.Fatalf("state survived a vanished track: %d", len(e.seen))
	}
	// A new track with the same id starts from zero, not from the old clock.
	if got := e.Eval([]Track{{ID: 5, Class: "person", Cx: 0.5, Cy: 0.5}}, start.Add(2*time.Second)); len(got) != 0 {
		t.Fatalf("reused track fired immediately: %+v", got)
	}
}

func TestNormalizeClampsToFrame(t *testing.T) {
	if got := Normalize(-0.1, 0.5, 0.4, 0.9); got[0] != 0 || got[1]+got[3] > 1.0001 {
		t.Fatalf("normalize did not clamp: %v", got)
	}
}
