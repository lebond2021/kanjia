package face

import "math"

// TrackCandidates merges the same face seen in several sampled frames.
//
// One frame is a coin flip. A half-turned head, a blink, or a moment of motion
// blur can push a face under the quality gate while the frames on either side
// are fine, and the scan already paid to decode all of them. Merging by box
// overlap and averaging the embeddings uses every frame instead of keeping the
// single best one and throwing the rest away.
//
// Vectors are averaged with the detection score as weight, so a crisp frame
// counts more than a marginal one, and the result is scaled back to unit length
// (cosine ignores the length, but unit vectors make the stored blobs
// comparable). Landmarks come from the frame with the largest face: alignment
// is only as good as the pixels behind the five points.
func TrackCandidates(perFrame [][]Candidate, minIoU float64) []Candidate {
	if minIoU <= 0 {
		minIoU = 0.3
	}
	type track struct {
		box    Box
		vec    []float32
		weight float64
		score  float64
		frames int
		land   [5][2]float64
		side   float64
	}
	var tracks []*track
	for _, frame := range perFrame {
		for _, c := range frame {
			best, bestIoU := -1, minIoU
			for i, t := range tracks {
				if iou := iouBox(t.box, c.Face.Box); iou >= bestIoU {
					best, bestIoU = i, iou
				}
			}
			side := math.Min(c.Face.Box.W, c.Face.Box.H)
			if best < 0 {
				t := &track{
					box:    c.Face.Box,
					score:  c.Face.Score,
					frames: 1,
					land:   c.Face.Landmarks,
					side:   side,
					weight: math.Max(c.Face.Score, 0.05),
				}
				if len(c.Vec) > 0 {
					t.vec = append([]float32(nil), c.Vec...)
				}
				tracks = append(tracks, t)
				continue
			}
			t := tracks[best]
			n := float64(t.frames)
			t.box = Box{
				X: (t.box.X*n + c.Face.Box.X) / (n + 1),
				Y: (t.box.Y*n + c.Face.Box.Y) / (n + 1),
				W: (t.box.W*n + c.Face.Box.W) / (n + 1),
				H: (t.box.H*n + c.Face.Box.H) / (n + 1),
			}
			if len(c.Vec) == len(t.vec) && len(t.vec) > 0 {
				w := math.Max(c.Face.Score, 0.05)
				for i := range t.vec {
					t.vec[i] += c.Vec[i] * float32(w)
				}
				t.weight += w
			}
			t.frames++
			if c.Face.Score > t.score {
				t.score = c.Face.Score
			}
			if side > t.side {
				t.side, t.land = side, c.Face.Landmarks
			}
		}
	}
	out := make([]Candidate, 0, len(tracks))
	for _, t := range tracks {
		vec := t.vec
		if t.frames > 1 && t.weight > 0 {
			vec = make([]float32, len(t.vec))
			var norm float64
			for i, v := range t.vec {
				vec[i] = v / float32(t.weight)
				norm += float64(vec[i]) * float64(vec[i])
			}
			if norm > 0 {
				inv := float32(1 / math.Sqrt(norm))
				for i := range vec {
					vec[i] *= inv
				}
			}
		}
		out = append(out, Candidate{
			Face: Face{Box: t.box, Score: t.score, Landmarks: t.land},
			Vec:  vec,
		})
	}
	return mergeSimilar(out)
}

// mergeSimilar collapses two tracks of the same person that moved far enough
// between frames for the box overlap test to miss them. Embeddings are the
// signal: the same face scores far above two different people, while the box
// distance keeps two faces that happen to look alike from being fused.
func mergeSimilar(in []Candidate) []Candidate {
	if len(in) < 2 {
		return in
	}
	alive := make([]bool, len(in))
	for i := range alive {
		alive[i] = true
	}
	for i := range in {
		if !alive[i] || len(in[i].Vec) == 0 {
			continue
		}
		for j := i + 1; j < len(in); j++ {
			if !alive[j] || len(in[j].Vec) != len(in[i].Vec) {
				continue
			}
			if !nearBox(in[i].Face.Box, in[j].Face.Box) {
				continue
			}
			if Cosine(in[i].Vec, in[j].Vec) < 0.55 {
				continue
			}
			in[i].Face.Box = unionBox(in[i].Face.Box, in[j].Face.Box)
			if in[j].Face.Score > in[i].Face.Score {
				in[i].Face.Score = in[j].Face.Score
			}
			for k := range in[i].Vec {
				in[i].Vec[k] = (in[i].Vec[k] + in[j].Vec[k]) / 2
			}
			alive[j] = false
		}
	}
	out := make([]Candidate, 0, len(in))
	for i, c := range in {
		if alive[i] {
			out = append(out, c)
		}
	}
	return out
}

// nearBox reports whether two boxes are close enough to be the same face a
// moment apart: centres within two face widths.
func nearBox(a, b Box) bool {
	acx, acy := a.X+a.W/2, a.Y+a.H/2
	bcx, bcy := b.X+b.W/2, b.Y+b.H/2
	reach := math.Max(math.Max(a.W, b.W), math.Max(a.H, b.H)) * 2
	return math.Abs(acx-bcx) <= reach && math.Abs(acy-bcy) <= reach
}

func unionBox(a, b Box) Box {
	x1, y1 := math.Min(a.X, b.X), math.Min(a.Y, b.Y)
	x2, y2 := math.Max(a.X+a.W, b.X+b.W), math.Max(a.Y+a.H, b.Y+b.H)
	return Box{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}
}
