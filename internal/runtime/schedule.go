package runtime

import (
	"context"
	"sort"
	"strings"
	"time"

	"kanjia/internal/store"
)

// planState is the verdict a weekly schedule gives one lens right now.
type planState struct {
	Motion bool
	AI     bool
	Notify bool
	// Windows counts the enabled rows that cover this lens, active or not; it
	// lets the UI explain "计划外" instead of "没有计划".
	Windows int
	Active  int
}

// planAllows maps the atomic tri-state (-1 no plan, 0 blocked, 1 allowed) to a
// boolean. A lens without a plan always passes.
func planAllows(v int32) bool { return v != 0 }

// scheduleLoop re-evaluates the weekly plans every 30 seconds. The cadence is
// deliberately short: a plan boundary should not be up to a minute late.
func (r *Runtime) scheduleLoop() {
	defer r.wg.Done()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	r.refreshPlans(r.ctx)
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
			r.refreshPlans(r.ctx)
		}
	}
}

// RefreshPlans recomputes the schedule verdict immediately (called after a CRUD
// via the HTTP layer so the UI sees the effect without waiting for the ticker).
func (r *Runtime) RefreshPlans() { r.refreshPlans(r.ctx) }

func (r *Runtime) refreshPlans(ctx context.Context) {
	rows, err := r.st.ListSchedules(ctx)
	if err != nil {
		r.log.Warn("schedule load failed", "err", err)
		return
	}
	now := time.Now()
	plans := make(map[string]planState, len(rows))
	// Two passes: lens-specific rows override the global ("" lens) rows.
	globalRows := make([]store.Schedule, 0, len(rows))
	perLens := make(map[string][]store.Schedule, len(rows))
	for _, sc := range rows {
		if !sc.Enabled {
			continue
		}
		if sc.LensID == "" {
			globalRows = append(globalRows, sc)
			continue
		}
		perLens[sc.LensID] = append(perLens[sc.LensID], sc)
	}

	merge := func(dst planState, sc store.Schedule, active bool) planState {
		dst.Windows++
		if !active {
			return dst
		}
		dst.Active++
		dst.Motion = dst.Motion || sc.Motion
		dst.AI = dst.AI || sc.AI
		dst.Notify = dst.Notify || sc.Notify
		return dst
	}

	if len(globalRows) > 0 {
		var g planState
		for _, sc := range globalRows {
			g = merge(g, sc, scheduleActive(sc, now))
		}
		// A global plan covers every lens that has no specific rows.
		for _, lens := range r.runningLenses() {
			if _, ok := perLens[lens]; ok {
				continue
			}
			plans[lens] = g
		}
	}
	for lens, list := range perLens {
		var ps planState
		for _, sc := range list {
			ps = merge(ps, sc, scheduleActive(sc, now))
		}
		plans[lens] = ps
	}

	r.planMu.Lock()
	r.plans = plans
	r.planMu.Unlock()

	r.applyPlans()
}

// runningLenses lists the lens IDs whose motion loop is alive right now.
func (r *Runtime) runningLenses() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.cams))
	for _, c := range r.cams {
		for lens := range c.motions {
			out = append(out, lens)
		}
	}
	sort.Strings(out)
	return out
}

// applyPlans pushes the new verdict into every running motion loop. The loops
// check the atomics on each frame, so no decoder restart is needed.
func (r *Runtime) applyPlans() {
	r.planMu.RLock()
	plans := r.plans
	r.planMu.RUnlock()

	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.cams {
		for lens, m := range c.motions {
			ps, ok := plans[lens]
			if !ok {
				m.planMotion.Store(-1)
				m.planAI.Store(-1)
				continue
			}
			m.planMotion.Store(boolTri(ps.Motion))
			m.planAI.Store(boolTri(ps.AI))
		}
	}
}

func boolTri(v bool) int32 {
	if v {
		return 1
	}
	return 0
}

// planNotify reports whether notifications are allowed for a lens right now.
// Lenses without a plan are always allowed.
func (r *Runtime) planNotify(lens string) bool {
	r.planMu.RLock()
	ps, ok := r.plans[lens]
	r.planMu.RUnlock()
	if !ok {
		return true
	}
	return ps.Notify
}

// PlanState exposes the current verdict for the API.
func (r *Runtime) PlanState(lens string) (planState, bool) {
	r.planMu.RLock()
	ps, ok := r.plans[lens]
	r.planMu.RUnlock()
	return ps, ok
}

// scheduleActive reports whether a schedule window covers t. Windows may wrap
// past midnight, in which case the early-morning part belongs to the previous
// day's bit.
func scheduleActive(sc store.Schedule, t time.Time) bool {
	if !sc.Enabled {
		return false
	}
	start, end := sc.StartMin, sc.EndMin
	if start == end {
		return false // zero-length window guards against "everything is active"
	}
	min := t.Hour()*60 + t.Minute()
	// Monday-first bit index: Go's Sunday is 0, ours is 6.
	day := (int(t.Weekday()) + 6) % 7
	has := func(d int) bool { return sc.Days&(1<<uint(d)) != 0 }

	if start < end {
		return min >= start && min < end && has(day)
	}
	// Wrapped window: [start, 24h) belongs to today, [0, end) to yesterday.
	if min >= start {
		return has(day)
	}
	if min < end {
		return has((day + 6) % 7)
	}
	return false
}

// DayLabels renders a schedule bitmask for the UI/debug log.
func DayLabels(days int) string {
	names := []string{"一", "二", "三", "四", "五", "六", "日"}
	var b strings.Builder
	for i, n := range names {
		if days&(1<<uint(i)) != 0 {
			b.WriteString(n)
		}
	}
	if b.Len() == 0 {
		return "无"
	}
	return b.String()
}

// ScheduleActive is scheduleActive for callers outside the runtime package.
func ScheduleActive(sc store.Schedule, t time.Time) bool { return scheduleActive(sc, t) }
