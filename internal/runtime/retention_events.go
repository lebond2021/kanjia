package runtime

import (
	"context"
	"errors"
	"os"
	"time"

	"kanjia/internal/store"
)

// eventTypeOrder is the retention sweep order; it also covers types that have
// no per-type window so the global window still applies to them.
var eventTypeOrder = []string{"person", "vehicle", "pet", "motion", "object"}

// enforceEventRetention deletes events (rows plus thumbnails and clips) older
// than the configured window. A per-type window overrides the global one for
// that type; zero days keeps that type forever.
func (r *Runtime) enforceEventRetention(ctx context.Context) {
	globalDays := r.cfg.Storage.EventRetainDays
	byType := r.cfg.Storage.EventRetainByType
	now := time.Now()

	done := make(map[string]bool, len(byType))
	for typ, days := range byType {
		done[typ] = true
		if days <= 0 {
			continue
		}
		r.purgeEvents(ctx, []string{typ}, cutoffMS(now, days), "type="+typ, days)
	}

	var rest []string
	for _, t := range eventTypeOrder {
		if !done[t] {
			rest = append(rest, t)
		}
	}
	if globalDays > 0 && len(rest) > 0 {
		r.purgeEvents(ctx, rest, cutoffMS(now, globalDays), "all", globalDays)
	}
}

// purgeEvents removes up to a few thousand matching events. It loops in batches
// so one busy morning cannot stall the retention tick.
func (r *Runtime) purgeEvents(ctx context.Context, types []string, cutMS int64, label string, days int) {
	total := 0
	for i := 0; i < 20; i++ {
		evs, err := r.st.EventsBeforeTypes(ctx, types, cutMS, 500)
		if err != nil {
			r.log.Warn("event retention query failed", "scope", label, "err", err)
			return
		}
		if len(evs) == 0 {
			break
		}
		for _, ev := range evs {
			removeIfExists(r.log, ev.ThumbPath)
			removeIfExists(r.log, ev.ClipPath)
			if _, err := r.st.DeleteEvent(ctx, ev.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				r.log.Warn("event removal failed", "id", ev.ID, "err", err)
			}
		}
		total += len(evs)
		if len(evs) < 500 {
			break
		}
	}
	if total > 0 {
		r.log.Info("event retention removed events", "count", total, "scope", label, "days", days)
	}
}

func cutoffMS(now time.Time, days int) int64 {
	return now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
}

func removeIfExists(log interface {
	Warn(msg string, args ...any)
}, path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warn("file removal failed", "path", path, "err", err)
	}
}
