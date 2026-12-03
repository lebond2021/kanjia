// Package rules turns tracked objects into the three region rules an NVR
// actually needs: an area that matters, a line that can be crossed, and a place
// where standing still is the event.
//
// Everything here is geometry on normalized coordinates plus per-track state.
// It has no idea what a frame is, which keeps it testable without a camera.
package rules

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// Kinds of rule.
const (
	KindInclude = "include" // only objects inside this area are reported
	KindLine    = "line"    // an object crossed the segment
	KindDwell   = "dwell"   // an object stayed inside the area for Sec
)

// Rule is one region rule of a lens.
type Rule struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	// Classes limits the rule to some object kinds; empty means every class.
	Classes []string `json:"classes,omitempty"`
	// Rect is [x, y, w, h] for include and dwell.
	Rect [4]float64 `json:"rect,omitempty"`
	// Line is [x1, y1, x2, y2] for line rules.
	Line [4]float64 `json:"line,omitempty"`
	// Direction is "any", "in" (negative to positive side) or "out".
	Direction string `json:"direction,omitempty"`
	// Sec is how long a dwell rule waits before firing.
	Sec int `json:"sec,omitempty"`
}

// DefaultDwellSec keeps a dwell rule meaningful when the field is left empty.
const DefaultDwellSec = 20

// Parse reads the rules out of a lens settings JSON document. A missing or
// empty "rules" key is not an error: most lenses have none.
func Parse(settingsJSON string) ([]Rule, error) {
	if strings.TrimSpace(settingsJSON) == "" {
		return nil, nil
	}
	var doc struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal([]byte(settingsJSON), &doc); err != nil {
		return nil, err
	}
	out := make([]Rule, 0, len(doc.Rules))
	for _, r := range doc.Rules {
		r.Kind = strings.ToLower(strings.TrimSpace(r.Kind))
		if r.Name == "" {
			r.Name = defaultName(r.Kind)
		}
		if err := r.validate(); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func defaultName(kind string) string {
	switch kind {
	case KindInclude:
		return "兴趣区"
	case KindLine:
		return "越线"
	case KindDwell:
		return "停留"
	}
	return kind
}

func (r Rule) validate() error {
	clampRect := func(v [4]float64) bool {
		return v[2] > 0 && v[3] > 0 && v[0] >= 0 && v[1] >= 0 && v[0]+v[2] <= 1.001 && v[1]+v[3] <= 1.001
	}
	switch r.Kind {
	case KindInclude, KindDwell:
		if !clampRect(r.Rect) {
			return fmt.Errorf("rule %q: rect must be [x y w h] inside the frame", r.Name)
		}
		if r.Kind == KindDwell && r.Sec <= 0 {
			// A zero-second dwell is just a detection; give it a useful default.
			return nil
		}
	case KindLine:
		for _, v := range r.Line {
			if v < -0.001 || v > 1.001 {
				return fmt.Errorf("rule %q: line points must be inside the frame", r.Name)
			}
		}
		if r.Line[0] == r.Line[2] && r.Line[1] == r.Line[3] {
			return fmt.Errorf("rule %q: line has zero length", r.Name)
		}
		if d := r.Direction; d != "" && d != "any" && d != "in" && d != "out" {
			return fmt.Errorf("rule %q: direction must be any, in or out", r.Name)
		}
	default:
		return fmt.Errorf("rule %q: unknown kind %q", r.Name, r.Kind)
	}
	return nil
}

// Track is the part of a tracked object the rules care about.
type Track struct {
	ID    int64
	Class string
	// Cx, Cy is the box centre in normalized coordinates.
	Cx, Cy float64
}

// Trigger is one rule firing for one track.
type Trigger struct {
	Rule    Rule
	TrackID int64
	// Detail is a short human-readable reason, used in the event row.
	Detail string
}

// Engine holds the per-track state of one lens. Not safe for concurrent use;
// the AI loop owns it.
type Engine struct {
	rules []Rule
	// seen maps trackID -> ruleID -> state.
	seen map[int64]map[string]*state
}

type state struct {
	// enterMS is when the track first appeared inside the dwell area.
	enterMS int64
	fired   bool
	// side is the sign of the track centre relative to the line, 0 when the
	// track has not been on either side yet.
	side float64
}

// New builds an engine for the given rules. Unknown kinds are skipped: they
// cannot be produced by Parse, but a hand-edited config should not panic the
// AI loop.
func New(rs []Rule) *Engine {
	kept := make([]Rule, 0, len(rs))
	for _, r := range rs {
		if r.validate() == nil {
			kept = append(kept, r)
		}
	}
	return &Engine{rules: kept, seen: map[int64]map[string]*state{}}
}

// Len reports how many rules the engine holds.
func (e *Engine) Len() int {
	if e == nil {
		return 0
	}
	return len(e.rules)
}

// Rules returns a copy of the rules, for the API and the UI.
func (e *Engine) Rules() []Rule {
	if e == nil {
		return nil
	}
	out := make([]Rule, len(e.rules))
	copy(out, e.rules)
	return out
}

// Include reports whether the lens has any include rule. When it does, objects
// outside every include area are not reported at all.
func (e *Engine) Include() bool {
	if e == nil {
		return false
	}
	for _, r := range e.rules {
		if r.Kind == KindInclude {
			return true
		}
	}
	return false
}

// Allows reports whether an object of this class at this point passes the
// include rules. Without include rules everything is allowed.
func (e *Engine) Allows(class string, cx, cy float64) bool {
	if !e.Include() {
		return true
	}
	for _, r := range e.rules {
		if r.Kind != KindInclude || !r.accepts(class) {
			continue
		}
		if inRect(r.Rect, cx, cy) {
			return true
		}
	}
	return false
}

func (r Rule) accepts(class string) bool {
	if len(r.Classes) == 0 {
		return true
	}
	for _, c := range r.Classes {
		if c == class {
			return true
		}
	}
	return false
}

// Eval advances the state of every rule and returns what fired on this frame.
// Tracks not seen this frame lose their state, so a track id that comes back
// later (a new object) starts clean.
func (e *Engine) Eval(ts []Track, now time.Time) []Trigger {
	if e == nil || len(e.rules) == 0 {
		return nil
	}
	nowMS := now.UnixMilli()
	var out []Trigger
	alive := make(map[int64]bool, len(ts))
	for _, t := range ts {
		alive[t.ID] = true
		st, ok := e.seen[t.ID]
		if !ok {
			st = map[string]*state{}
			e.seen[t.ID] = st
		}
		for _, r := range e.rules {
			if !r.accepts(t.Class) {
				continue
			}
			s := st[r.ID]
			if s == nil {
				s = &state{}
				st[r.ID] = s
			}
			switch r.Kind {
			case KindDwell:
				if !inRect(r.Rect, t.Cx, t.Cy) {
					// Leaving resets the clock: dwell is continuous presence.
					s.enterMS, s.fired = 0, false
					continue
				}
				if s.enterMS == 0 {
					s.enterMS = nowMS
					continue
				}
				sec := r.Sec
				if sec <= 0 {
					sec = DefaultDwellSec
				}
				if !s.fired && nowMS-s.enterMS >= int64(sec)*1000 {
					s.fired = true
					out = append(out, Trigger{Rule: r, TrackID: t.ID,
						Detail: fmt.Sprintf("%s 停留 %d 秒", r.Name, sec)})
				}
			case KindLine:
				side, ok := sideOf(r.Line, t.Cx, t.Cy)
				if !ok {
					continue
				}
				if s.side != 0 && side != s.side {
					if r.Direction == "" || r.Direction == "any" ||
						(r.Direction == "in" && s.side < 0) ||
						(r.Direction == "out" && s.side > 0) {
						out = append(out, Trigger{Rule: r, TrackID: t.ID,
							Detail: r.Name + " 越线"})
					}
				}
				s.side = side
			}
		}
	}
	for id := range e.seen {
		if !alive[id] {
			delete(e.seen, id)
		}
	}
	return out
}

func inRect(rect [4]float64, x, y float64) bool {
	return x >= rect[0] && x <= rect[0]+rect[2] && y >= rect[1] && y <= rect[1]+rect[3]
}

// sideOf returns which side of the segment a point is on, and whether the point
// projects onto the segment (rather than onto its extension).
func sideOf(line [4]float64, x, y float64) (float64, bool) {
	dx, dy := line[2]-line[0], line[3]-line[1]
	px, py := x-line[0], y-line[1]
	cross := dx*py - dy*px
	// Projection parameter: only crossings between the two endpoints count.
	den := dx*dx + dy*dy
	if den == 0 {
		return 0, false
	}
	t := (px*dx + py*dy) / den
	if t < -0.02 || t > 1.02 {
		return 0, false
	}
	switch {
	case cross > 0:
		return 1, true
	case cross < 0:
		return -1, true
	}
	return 0, false
}

// Normalize clamps a rectangle drawn on the preview into the frame.
func Normalize(x, y, w, h float64) [4]float64 {
	x, y = clamp01(x), clamp01(y)
	w, h = math.Min(w, 1-x), math.Min(h, 1-y)
	return [4]float64{x, y, w, h}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
