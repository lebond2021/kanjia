package runtime

import (
	"context"
	"math"
	"time"

	"kanjia/internal/face"
	"kanjia/internal/store"
)

// A person who walks past the camera for a minute triggers several events, and
// each event used to leave its own candidate: the picker then showed the same
// face five times with slightly different crops. Two sightings on the same lens
// inside this window whose embeddings agree are the same visit, not a new one.
//
// The threshold is measured, not guessed: across the rows already in the
// library, two crops of the same enrolled person score 0.32-0.59 while two
// different people top out at 0.31. 0.38 sits in that gap. It is below the
// match threshold (0.42) on purpose: merging two rows is cheap and reversible,
// while leaving twelve rows of one visit makes the picker unusable.
const (
	candidateMergeWindow = 5 * time.Minute
	candidateMergeCos    = 0.38
)

// A single enrolled photo is a weak reference: ArcFace vectors of the same
// person across poses only agree around 0.4-0.6, so one sample cannot cover the
// angles a doorway sees. When a sighting matches an existing person clearly
// better than the threshold, keep it as another sample (capped, and skipped when
// it is nearly identical to one already stored).
const (
	autoEnrollGap      = 0.08
	autoEnrollQuality  = 0.55
	autoEnrollCos      = 0.9
	maxVectorsPerHuman = 12
)

// growPerson stores one more sample for a person when the sighting is strong
// enough. Best effort: a failure here must not fail the recognition.
func (r *Runtime) growPerson(ctx context.Context, personID int64, vec []float32, thumb string, score, quality float64) {
	if personID == 0 || len(vec) == 0 {
		return
	}
	if score < r.cfg.Face.MatchThreshold+autoEnrollGap || quality < autoEnrollQuality {
		return
	}
	faces, err := r.st.ListFaces(ctx, personID)
	if err != nil || len(faces) >= maxVectorsPerHuman {
		return
	}
	for _, f := range faces {
		old := f.Vec
		if len(old) != len(vec) {
			continue
		}
		if face.Cosine(vec, old) >= autoEnrollCos {
			return
		}
	}
	if _, err := r.st.AddFace(ctx, personID, vec, thumb, "auto"); err == nil {
		r.faceStat.add("grown")
	}
}

// storeCandidate inserts the candidate, or bumps the row it duplicates. It
// returns true when an existing row was updated.
func (r *Runtime) storeCandidate(ctx context.Context, cand store.FaceCandidate, probe []float32, at time.Time) (bool, error) {
	merged, _, err := r.storeCandidateID(ctx, cand, probe, at)
	return merged, err
}

// candidateMergeTarget looks for an existing candidate of the same lens inside
// the merge window whose embedding is close enough to be the same visit.
//
// It only decides; it does not write. The backfill collects the decision and
// commits every row of the pass in one transaction (store.CommitFaceScan), so
// an executor that lost its claim cannot leave a half-applied pass behind.
//
// A merged sighting keeps the crop it already had. Writing a fresher crop would
// leave the old file unreferenced, and the picker already has a picture.
func (r *Runtime) candidateMergeTarget(ctx context.Context, cand store.FaceCandidate, probe []float32, at time.Time) (store.FaceCandidate, bool) {
	if len(probe) == 0 {
		return store.FaceCandidate{}, false
	}
	from := at.Add(-candidateMergeWindow).UnixMilli()
	to := at.Add(candidateMergeWindow).UnixMilli()
	recent, err := r.st.RecentFaceCandidates(ctx, cand.LensID, from, to, 50)
	if err != nil {
		return store.FaceCandidate{}, false
	}
	var best store.FaceCandidate
	bestCos := candidateMergeCos
	for _, c := range recent {
		v := face.DecodeVec(c.Vec)
		if len(v) != len(probe) {
			continue
		}
		if cos := face.Cosine(probe, v); cos >= bestCos {
			best, bestCos = c, cos
		}
	}
	if best.ID == 0 {
		return store.FaceCandidate{}, false
	}
	best.Seen++
	best.Score = math.Max(best.Score, cand.Score)
	best.Quality = math.Max(best.Quality, cand.Quality)
	best.ThumbPath = ""
	best.LastSeenMS = at.UnixMilli()
	if cand.PersonID != 0 && (best.PersonID == 0 || cand.Score >= best.Score) {
		best.PersonID, best.Name = cand.PersonID, cand.Name
	}
	if cand.State == face.StateNamed {
		best.State = face.StateNamed
	}
	return best, true
}

// storeCandidateID is storeCandidate with the resulting row id, so a caller can
// tell "a new candidate exists" from "an existing one was updated" without
// guessing. A zero id means nothing was written.
//
// The merge window is centred on the sighting, not opened at it: a backfill
// looks at events from days ago, and the old lower bound alone matched today's
// rows as well, so an old face was merged into a recent event's candidate.
func (r *Runtime) storeCandidateID(ctx context.Context, cand store.FaceCandidate, probe []float32, at time.Time) (bool, int64, error) {
	if len(probe) > 0 {
		from := at.Add(-candidateMergeWindow).UnixMilli()
		to := at.Add(candidateMergeWindow).UnixMilli()
		recent, err := r.st.RecentFaceCandidates(ctx, cand.LensID, from, to, 50)
		if err == nil {
			var best store.FaceCandidate
			bestCos := candidateMergeCos
			for _, c := range recent {
				v := face.DecodeVec(c.Vec)
				if len(v) != len(probe) {
					continue
				}
				if cos := face.Cosine(probe, v); cos >= bestCos {
					best, bestCos = c, cos
				}
			}
			if best.ID != 0 {
				seen := best.Seen + 1
				score := math.Max(best.Score, cand.Score)
				quality := math.Max(best.Quality, cand.Quality)
				thumb := ""
				if cand.Quality > best.Quality {
					// Only replace the crop when the new frame is clearer:
					// otherwise a blurry pass would overwrite a good sample.
					thumb = cand.ThumbPath
				}
				personID, name, state := best.PersonID, best.Name, best.State
				if cand.PersonID != 0 && (best.PersonID == 0 || cand.Score >= best.Score) {
					personID, name = cand.PersonID, cand.Name
				}
				if cand.State == face.StateNamed {
					state = face.StateNamed
				}
				if err := r.st.BumpFaceCandidate(ctx, best.ID, seen, score, quality, state,
					personID, name, thumb, at.UnixMilli()); err == nil {
					r.faceStat.add("merged")
					return true, best.ID, nil
				}
			}
		}
	}
	id, err := r.st.InsertFaceCandidate(ctx, cand)
	return false, id, err
}
