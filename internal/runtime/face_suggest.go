package runtime

import (
	"context"
	"math"
	"sort"

	"kanjia/internal/face"
)

// Suggestion is a candidate crop that already looks like an enrolled person.
// Enrolling one is still a human decision: this only ranks the queue, because
// the whole point is to add samples the operator has actually looked at.
type Suggestion struct {
	CandidateID int64   `json:"candidate_id"`
	EventID     int64   `json:"event_id"`
	LensID      string  `json:"lens_id"`
	Score       float64 `json:"score"`
	Quality     float64 `json:"quality"`
	Seen        int     `json:"seen"`
	SeenAtMS    int64   `json:"seen_at_ms"`
}

// suggestFloor is the similarity below which a candidate is not worth showing.
// It sits well under the naming threshold on purpose: this is a "have a look"
// list, not a match.
const suggestFloor = 0.2

// SuggestForPerson ranks the unnamed candidates against one person's library.
func (r *Runtime) SuggestForPerson(ctx context.Context, personID int64, limit int) ([]Suggestion, error) {
	if limit <= 0 || limit > 24 {
		limit = 8
	}
	eng, err := r.faceEngine()
	if err != nil {
		return nil, err
	}
	known, err := r.st.KnownFaces(ctx, eng.ModelName())
	if err != nil {
		return nil, err
	}
	centroid := centroidFor(known, personID)
	if centroid == nil {
		return nil, nil
	}
	cands, err := r.st.ListUnknownCandidateVectors(ctx, 400)
	if err != nil {
		return nil, err
	}
	out := make([]Suggestion, 0, limit)
	for _, c := range cands {
		vec := face.DecodeVec(c.Vec)
		if len(vec) != len(centroid) {
			continue
		}
		s := face.Cosine(centroid, vec)
		if s < suggestFloor {
			continue
		}
		out = append(out, Suggestion{
			CandidateID: c.ID,
			EventID:     c.EventID,
			LensID:      c.LensID,
			Score:       round3(s),
			Quality:     c.Quality,
			Seen:        c.Seen,
			SeenAtMS:    c.LastSeenMS,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// EnrollCandidates adds several crops to one person in one go. It returns how
// many went in and one line per failure, because a batch that silently drops
// half its input is worse than no batch at all.
func (r *Runtime) EnrollCandidates(ctx context.Context, personID int64, ids []int64) (int, []string) {
	added := 0
	var problems []string
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		if _, err := r.EnrollFromCandidate(ctx, id, personID); err != nil {
			problems = append(problems, err.Error())
			continue
		}
		added++
	}
	return added, problems
}

// centroidFor averages one person's vectors into a unit vector. Averaging the
// samples is what makes the suggestion list better than picking a random crop:
// a single bad sample cannot drag the whole library with it.
func centroidFor(known []face.Known, personID int64) []float32 {
	var sum []float32
	n := 0
	for _, k := range known {
		if k.PersonID != personID || len(k.Vec) == 0 {
			continue
		}
		if sum == nil {
			sum = make([]float32, len(k.Vec))
		}
		if len(k.Vec) != len(sum) {
			continue
		}
		for i, v := range k.Vec {
			sum[i] += v
		}
		n++
	}
	if n == 0 {
		return nil
	}
	var norm float64
	for i := range sum {
		sum[i] /= float32(n)
		norm += float64(sum[i]) * float64(sum[i])
	}
	if norm <= 0 {
		return nil
	}
	norm = math.Sqrt(norm)
	for i := range sum {
		sum[i] = float32(float64(sum[i]) / norm)
	}
	return sum
}
