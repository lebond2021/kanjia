package runtime

import (
	"context"
	"math"
	"sort"

	"kanjia/internal/face"
)

// FaceCluster is a group of unnamed crops that look like one person.
//
// Nothing here is a decision: an operator still names the group. What the
// clustering buys is the scale — one look at a dozen crops instead of a dozen
// separate errands, which is what was actually blocking the library from
// growing past its first few samples.
type FaceCluster struct {
	CandidateIDs []int64 `json:"candidate_ids"`
	Size         int     `json:"size"`
	Best         int64   `json:"best_candidate_id"`
	Quality      float64 `json:"quality"`
	Cohesion     float64 `json:"cohesion"`
	Nearest      string  `json:"nearest_person,omitempty"`
	NearestAt    float64 `json:"nearest_score,omitempty"`
	FirstSeenMS  int64   `json:"first_seen_ms"`
	LastSeenMS   int64   `json:"last_seen_ms"`
	Seen         int     `json:"seen"`
}

// clusterFloor keeps noise out: two crops at 0.4 are "similar", not "the same
// person". The naming threshold is 0.42 by default, so a cluster threshold at
// or above it means every member could plausibly be the same face.
const clusterFloor = 0.5

type clusterItem struct {
	id       int64
	vec      []float32
	quality  float64
	seen     int
	firstMS  int64
	lastMS   int64
	thumbPth string
}

// ClusterUnknown groups the unnamed candidates by face similarity.
//
// The growth is greedy and single-linkage against the running centroid: sort by
// quality, start from the best crop nobody has claimed yet, pull in everything
// within the threshold, recompute the centroid, repeat until the group stops
// growing. Two passes of recomputation are enough — a third moves fewer than
// one percent of the members on the corpora we have.
func (r *Runtime) ClusterUnknown(ctx context.Context, minSize int, threshold float64) ([]FaceCluster, error) {
	if minSize <= 0 {
		minSize = 3
	}
	if minSize > 20 {
		minSize = 20
	}
	if threshold <= 0 {
		threshold = clusterFloor
	}
	if threshold < 0.3 {
		threshold = 0.3
	}
	if threshold > 0.9 {
		threshold = 0.9
	}
	cands, err := r.st.ListUnknownCandidateVectors(ctx, 800)
	if err != nil {
		return nil, err
	}
	items := make([]clusterItem, 0, len(cands))
	dim := 0
	for _, c := range cands {
		vec := face.DecodeVec(c.Vec)
		if len(vec) == 0 {
			continue
		}
		if dim == 0 {
			dim = len(vec)
		}
		if len(vec) != dim {
			// Vectors from an older model cannot be compared with these.
			continue
		}
		items = append(items, clusterItem{
			id:      c.ID,
			vec:     vec,
			quality: c.Quality,
			seen:    c.Seen,
			firstMS: c.CreatedAt,
			lastMS:  c.LastSeenMS,
		})
	}
	if len(items) == 0 {
		return nil, nil
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].quality != items[j].quality {
			return items[i].quality > items[j].quality
		}
		return items[i].id > items[j].id
	})

	// Compare against the library built by this same recognizer: a vector from
	// another model would be a different geometry, not a worse match.
	model := ""
	if eng, err := r.faceEngine(); err == nil {
		model = eng.ModelName()
	}
	known, err := r.st.KnownFaces(ctx, model)
	if err != nil {
		return nil, err
	}
	centroids, names := personCentroids(known)

	groups := growClusters(items, minSize, threshold)
	r.log.Info("face clusters", "rows", len(cands), "usable", len(items),
		"groups", len(groups), "min_size", minSize, "threshold", threshold)
	var out []FaceCluster

	for _, members := range groups {
		centroid := meanUnits(members, items)

		cl := FaceCluster{Size: len(members)}
		coh := 0.0
		for k, m := range members {
			it := items[m]
			cl.CandidateIDs = append(cl.CandidateIDs, it.id)
			coh += face.Cosine(centroid, it.vec)
			if k == 0 || it.quality > cl.Quality {
				cl.Quality = it.quality
				cl.Best = it.id
			}
			if cl.FirstSeenMS == 0 || (it.firstMS > 0 && it.firstMS < cl.FirstSeenMS) {
				cl.FirstSeenMS = it.firstMS
			}
			if it.lastMS > cl.LastSeenMS {
				cl.LastSeenMS = it.lastMS
			}
			cl.Seen += it.seen
		}
		cl.Cohesion = round3(coh / float64(len(members)))
		cl.Quality = round3(cl.Quality)

		best, bestName := 0.0, ""
		for pid, c := range centroids {
			if c == nil || len(c) != len(centroid) {
				continue
			}
			s := face.Cosine(centroid, c)
			if s > best {
				best, bestName = s, names[pid]
			}
		}
		if bestName != "" && best >= 0.25 {
			cl.Nearest = bestName
			cl.NearestAt = round3(best)
		}
		out = append(out, cl)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Size != out[j].Size {
			return out[i].Size > out[j].Size
		}
		return out[i].Quality > out[j].Quality
	})
	if len(out) > 20 {
		out = out[:20]
	}
	return out, nil
}

// personCentroids averages each person's samples into one unit vector, so a
// person with three photos is not compared three times.
func personCentroids(known []face.Known) (map[int64][]float32, map[int64]string) {
	centroids := map[int64][]float32{}
	names := map[int64]string{}
	for _, k := range known {
		if len(k.Vec) == 0 {
			continue
		}
		if _, ok := centroids[k.PersonID]; !ok {
			centroids[k.PersonID] = make([]float32, len(k.Vec))
		}
		if len(centroids[k.PersonID]) != len(k.Vec) {
			continue
		}
		for i, v := range k.Vec {
			centroids[k.PersonID][i] += v
		}
		if k.Name != "" {
			names[k.PersonID] = k.Name
		}
	}
	for pid, sum := range centroids {
		centroids[pid] = unit(sum)
	}
	return centroids, names
}

// growClusters is the greedy part, kept separate so the grouping can be tested
// without a store behind it. Items must already be sorted by quality: the seed
// of every group is the best crop nobody has claimed yet.
func growClusters(items []clusterItem, minSize int, threshold float64) [][]int {
	used := make([]bool, len(items))
	var out [][]int
	for i := range items {
		if used[i] {
			continue
		}
		used[i] = true
		members := []int{i}
		centroid := append([]float32(nil), items[i].vec...)
		for pass := 0; pass < 2; pass++ {
			grew := false
			for j := i + 1; j < len(items); j++ {
				if used[j] {
					continue
				}
				if face.Cosine(centroid, items[j].vec) < threshold {
					continue
				}
				used[j] = true
				members = append(members, j)
				centroid = meanUnits(members, items)
				grew = true
			}
			if !grew {
				break
			}
		}
		if len(members) < minSize {
			continue
		}
		out = append(out, members)
	}
	return out
}

// meanUnits recomputes the centroid from the members seen so far. Growing a
// cluster one crop at a time needs the mean to move with it, otherwise the
// second addition is still judged against the first crop alone.
func meanUnits(members []int, items []clusterItem) []float32 {
	sum := make([]float32, len(items[members[0]].vec))
	for _, m := range members {
		if len(items[m].vec) != len(sum) {
			continue
		}
		for i, v := range items[m].vec {
			sum[i] += v
		}
	}
	return unit(sum)
}

func unit(v []float32) []float32 {
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm <= 0 {
		return nil
	}
	norm = math.Sqrt(norm)
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / norm)
	}
	return out
}
