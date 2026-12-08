package runtime

import (
	"context"
	"fmt"
	"math"
	"sort"

	"kanjia/internal/face"
)

// LabelCandidate records what the operator says about one candidate. A positive
// label is also an enrolment: naming a face and teaching the library are the
// same act, and splitting them would let the two drift apart.
func (r *Runtime) LabelCandidate(ctx context.Context, candidateID, personID int64) error {
	cand, err := r.st.GetFaceCandidate(ctx, candidateID)
	if err != nil {
		return fmt.Errorf("找不到这张候选")
	}
	if personID > 0 {
		if _, err := r.EnrollFromCandidate(ctx, candidateID, personID); err != nil {
			return err
		}
	} else if cand.PersonID > 0 {
		return fmt.Errorf("这张候选已经登记过了")
	}
	return r.st.SetFaceLabel(ctx, candidateID, personID)
}

// CalibBucket is one threshold on the sweep: how much of the labelled set it
// would name, and how often it would name the wrong person.
type CalibBucket struct {
	Threshold float64 `json:"threshold"`
	Recall    float64 `json:"recall"`
	FalseRate float64 `json:"false_rate"`
}

// labelSweep scores every labelled candidate against the library and walks the
// thresholds. It is the only honest way to pick one: the scores come from the
// same faces the operator already judged.
func (r *Runtime) labelSweep(ctx context.Context, dim int, known []face.Known, vecs map[int64][]float32) (int, int, int, []CalibBucket, float64) {
	labels, err := r.st.ListFaceLabels(ctx)
	if err != nil || len(labels) == 0 {
		return 0, 0, 0, nil, 0
	}
	byPerson := map[int64][]face.Known{}
	for _, k := range known {
		byPerson[k.PersonID] = append(byPerson[k.PersonID], k)
	}
	var pos, neg []float64
	for _, l := range labels {
		vec := vecs[l.CandidateID]
		if len(vec) != dim {
			continue
		}
		if l.PersonID > 0 {
			own := byPerson[l.PersonID]
			if len(own) == 0 {
				continue
			}
			m, _ := face.MatchBest(vec, own, 0, 0)
			pos = append(pos, m.Score)
			continue
		}
		m, _ := face.MatchBest(vec, known, 0, 0)
		neg = append(neg, m.Score)
	}
	if len(pos) == 0 && len(neg) == 0 {
		return 0, 0, 0, nil, 0
	}
	sweep := make([]CalibBucket, 0, 16)
	best, bestRecall := 0.0, -1.0
	for t := 0.30; t <= 0.6001; t += 0.02 {
		b := CalibBucket{Threshold: math.Round(t*100) / 100}
		for _, s := range pos {
			if s >= b.Threshold {
				b.Recall++
			}
		}
		for _, s := range neg {
			if s >= b.Threshold {
				b.FalseRate++
			}
		}
		if len(pos) > 0 {
			b.Recall = math.Round(b.Recall / float64(len(pos)) * 1000) / 1000
		}
		if len(neg) > 0 {
			b.FalseRate = math.Round(b.FalseRate / float64(len(neg)) * 1000) / 1000
		}
		sweep = append(sweep, b)
		// The suggested threshold is the highest one that still names 60% of
		// what the operator called a match, with at most 3% wrong names.
		if b.Recall >= 0.6 && b.FalseRate <= 0.03 && b.Threshold > bestRecall {
			best, bestRecall = b.Threshold, b.Threshold
		}
	}
	sort.Slice(sweep, func(i, j int) bool { return sweep[i].Threshold < sweep[j].Threshold })
	return len(labels), len(pos), len(neg), sweep, best
}
