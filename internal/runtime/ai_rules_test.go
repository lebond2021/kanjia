package runtime

import (
	"testing"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/rules"
)

func ruleLens(settings string) *lensAI {
	a := &lensAI{lens: "test#1"}
	a.SetRules(settings)
	return a
}

func TestApplyIncludeKeepsOnlyTheInterestArea(t *testing.T) {
	a := ruleLens(`{"rules":[{"id":"i","kind":"include","rect":[0.6,0.0,0.4,1.0]}]}`)
	dets := []ai.Detection{
		{Class: 0, Score: 0.6, Box: ai.Box{X: 0.70, Y: 0.3, W: 0.10, H: 0.2}}, // centre 0.75 inside
		{Class: 0, Score: 0.7, Box: ai.Box{X: 0.10, Y: 0.3, W: 0.10, H: 0.2}}, // centre 0.15 outside
	}
	kept := a.applyInclude(dets)
	if len(kept) != 1 || kept[0].Score != 0.6 {
		t.Fatalf("include filter kept the wrong boxes: %+v", kept)
	}
	if a.droppedOutside.Load() != 1 {
		t.Fatalf("dropped_outside = %d, want 1", a.droppedOutside.Load())
	}
}

func TestApplyIncludeIsANoOpWithoutRules(t *testing.T) {
	a := ruleLens("")
	dets := []ai.Detection{{Class: 0, Score: 0.6, Box: ai.Box{X: 0.1, Y: 0.1, W: 0.1, H: 0.1}}}
	if kept := a.applyInclude(dets); len(kept) != 1 {
		t.Fatalf("detections were dropped without an include rule: %+v", kept)
	}
	if a.droppedOutside.Load() != 0 {
		t.Fatal("counter moved without an include rule")
	}
}

func TestBadRulesKeepThePreviousEngine(t *testing.T) {
	a := ruleLens(`{"rules":[{"id":"i","kind":"include","rect":[0.0,0.0,0.5,0.5]}]}`)
	if a.engine() == nil {
		t.Fatal("rules were not loaded")
	}
	a.SetRules(`{"rules":[{"id":"bad","kind":"include","rect":[0.9,0.9,0.5,0.5]}]}`)
	if a.engine() == nil || a.engine().Len() != 1 {
		t.Fatal("a broken blob replaced the working rules")
	}
}

func TestEvalRulesSeesTracks(t *testing.T) {
	a := ruleLens(`{"rules":[{"id":"d","kind":"dwell","name":"沙发","rect":[0.2,0.2,0.4,0.4],"sec":3}]}`)
	dets := []ai.Detection{{Class: 0, Score: 0.7, TrackID: 42, Box: ai.Box{X: 0.3, Y: 0.3, W: 0.1, H: 0.1}}}
	start := time.Unix(3000, 0)
	if got := a.evalRules(dets, start); len(got) != 0 {
		t.Fatalf("fired on the first frame: %+v", got)
	}
	got := a.evalRules(dets, start.Add(3*time.Second))
	if len(got) != 1 {
		t.Fatalf("dwell did not fire: %+v", got)
	}
	if got[0].TrackID != 42 || got[0].Rule.Kind != rules.KindDwell {
		t.Fatalf("trigger lost its identity: %+v", got[0])
	}
}

func TestEvalRulesNeedsAnEngine(t *testing.T) {
	a := ruleLens("")
	if got := a.evalRules([]ai.Detection{{TrackID: 1}}, time.Now()); got != nil {
		t.Fatalf("rules ran without an engine: %+v", got)
	}
}
