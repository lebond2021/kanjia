package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/face"
	"kanjia/internal/store"
)

// NativeScanResult is what one backfill pass did. It is reported instead of
// logged because the operator clicks a button and wants the numbers.
type NativeScanResult struct {
	Hours    int `json:"hours"`
	Scanned  int `json:"scanned"`
	Frames   int `json:"frames"`
	Faces    int `json:"faces"`
	Stored   int `json:"stored"`
	Rejected int `json:"rejected"`
	Skipped  int `json:"skipped"`
	Failed   int `json:"failed"`
}

// ScanNativeFaces re-runs face detection over recent person events, taking the
// frame out of the recording instead of the 960 px thumbnail.
//
// scanBounds keeps a backfill pass to something that finishes: each event costs
// one ffmpeg seek into a recording, so an unbounded window would hold the
// request open for hours.
// backfillKeepQuality is the bar a crop must clear before its event counts as
// done. Below it the event is scanned again: the first version of this pass
// measured faces on the event thumbnail, and a 31 px crop there can score 0.4
// while the recording holds a 62 px face worth keeping.
const backfillKeepQuality = 0.5

func scanBounds(hours, limit int) (int, int) {
	if hours <= 0 {
		hours = 24
	}
	if hours > 24*14 {
		hours = 24 * 14
	}
	if limit <= 0 {
		limit = 40
	}
	if limit > 200 {
		limit = 200
	}
	return hours, limit
}

// The thumbnail scan can only find what the decode kept: on this camera a
// person is 59 px tall in that frame, so every face is eight pixels and the
// detector has nothing to work with. The recordings still hold the 2560x1440
// stream, which is why this pass finds faces the old one could not.
func (r *Runtime) ScanNativeFaces(ctx context.Context, hours, limit int) (NativeScanResult, error) {
	res := NativeScanResult{Hours: hours}
	if !r.cfg.Face.Enabled {
		return res, fmt.Errorf("人脸识别在设置里是关闭的")
	}
	hours, limit = scanBounds(hours, limit)
	res.Hours = hours
	eng, err := r.faceEngine()
	if err != nil {
		return res, err
	}
	from := time.Now().Add(-time.Duration(hours) * time.Hour)
	events, err := r.st.ListEvents(ctx, store.EventFilter{
		Types:  []string{"person"},
		FromMS: from.UnixMilli(),
		Limit:  limit * 4,
	})
	if err != nil {
		return res, err
	}
	// One candidate per event is enough for the picker; the pass must not pile
	// up duplicates when it runs twice. The bar is quality, not presence: crops
	// from the old thumbnail path sit below it, so those events get redone.
	have := map[int64]bool{}
	if ids, err := r.st.FaceCandidateEventIDs(ctx, backfillKeepQuality); err == nil {
		have = ids
	} else {
		r.log.Debug("face scan: cannot read the done set", "err", err)
	}
	for _, ev := range events {
		if res.Scanned >= limit {
			break
		}
		if ctx.Err() != nil {
			break
		}
		if have[ev.ID] {
			res.Skipped++
			continue
		}
		if ev.FaceScanMS > 0 {
			// This event already went through a native pass; the verdict it
			// wrote is the answer. Without this the newest events were redone
			// every pass, because their crops score below the keep bar.
			res.Skipped++
			continue
		}
		// Mark before the work: an event whose recording is already archived
		// away, or whose pass dies halfway, must not be retried forever.
		if err := r.st.SetEventFaceScan(ctx, ev.ID, time.Now().UnixMilli()); err != nil {
			r.log.Debug("face scan: cannot mark the event", "event", ev.ID, "err", err)
		}
		// Sample across the event: the person may walk in after the trigger, and
		// one instant in the middle of a 20 s event is a coin flip.
		start := time.UnixMilli(ev.StartMS)
		end := time.UnixMilli(ev.EndMS)
		if ev.EndMS <= ev.StartMS {
			end = start.Add(time.Second)
		}
		cands, src, sampled := r.nativeCandidatesWindow(eng, ev.LensID, start, end)
		if sampled == 0 {
			res.Failed++
			r.log.Debug("face scan: no frame", "event", ev.ID)
			continue
		}
		res.Scanned++
		res.Frames += sampled
		res.Faces += len(cands)
		if len(cands) == 0 {
			// The backfill writes the same verdict the live pass would, so an
			// event scanned here explains itself in the list too.
			r.setFaceStatus(ev.ID, "no_face")
			continue
		}
		// The same gates as the live path: a face that is not attached to a
		// person the detector saw is usually a picture frame or a wall clock.
		// Without this the scan stored the framed 福 on this camera twice.
		var dets []ai.Detection
		if ev.Detections != "" {
			_ = json.Unmarshal([]byte(ev.Detections), &dets)
		}
		// Same coordinate problem as the single-event rescan: these boxes are in
		// thumbnail pixels, the frame is the full segment.
		if tw, th := imageSize(ev.ThumbPath); tw > 0 {
			dets = normalizeDets(dets, tw, th)
		}
		persons := personPixels(dets, src)
		known, err := r.st.KnownFaces(ctx, eng.ModelName())
		if err != nil {
			return res, err
		}
		namedHere, keptHere, whyHere := 0, 0, ""
		cleared := false
		for i, c := range cands {
			if i >= 3 {
				break
			}
			why, q := rejectReason(c, persons, src, r.faceGatesFor())
			if why != "" && !backfillKeepsFace(c, why, r.faceGatesFor()) {
				res.Rejected++
				r.faceStat.add("scan_rejected:" + why)
				if whyHere == "" {
					whyHere = why
				}
				continue
			}
			keptHere++
			if !cleared {
				// Weak crops from an older pass would collide on the unique
				// (event, thumb) index and keep the rescan out. Drop them first.
				if n, err := r.st.DeleteFaceCandidatesForEvent(ctx, ev.ID, backfillKeepQuality); err == nil && n > 0 {
					r.log.Info("face scan: replacing weak crops", "event", ev.ID, "dropped", n)
				}
				cleared = true
			}
			thumb := r.saveFaceThumb(ev.ID, i, src, c.Face)
			m, ok := face.MatchBest(c.Vec, known, r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin)
			cand := store.FaceCandidate{
				EventID:   ev.ID,
				LensID:    ev.LensID,
				ThumbPath: thumb,
				Vec:       face.EncodeVec(c.Vec),
				Score:     round3(c.Face.Score),
				Quality:   round3(q.Score),
				State:     m.State(r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin),
			}
			if ok && (!q.Night || r.cfg.Face.NightEnroll) {
				cand.PersonID = m.PersonID
				cand.Name = m.Name
				namedHere++
			} else if q.Night && !r.cfg.Face.NightEnroll {
				cand.State = face.StateUnknown
			}
			if _, err := r.storeCandidate(ctx, cand, c.Vec, start); err == nil {
				res.Stored++
			}
		}
		switch {
		case namedHere > 0:
			r.setFaceStatus(ev.ID, "named")
		case keptHere == 0:
			r.setFaceStatus(ev.ID, "rejected:"+whyHere)
		default:
			r.setFaceStatus(ev.ID, "unknown")
		}
	}
	if _, err := r.st.PruneFaceCandidates(ctx, 500); err != nil {
		r.log.Debug("face scan: prune failed", "err", err)
	}
	r.log.Info("face scan: done", "hours", res.Hours, "scanned", res.Scanned,
		"frames", res.Frames, "faces", res.Faces, "stored", res.Stored,
		"rejected", res.Rejected, "skipped", res.Skipped, "failed", res.Failed)
	return res, nil
}
