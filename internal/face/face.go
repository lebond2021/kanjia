// Package face runs YuNet (detection) and SFace (embedding) ONNX models through
// ONNX Runtime, aligns a face with the ArcFace five-point template and compares
// embeddings by cosine similarity. Everything stays on the local machine.
package face

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

var (
	envOnce sync.Once
	envErr  error
)

// Init loads the ONNX Runtime shared library. internal/ai may have loaded it
// already, in which case this is a no-op: the environment is per process.
func Init(libPath string) error {
	envOnce.Do(func() {
		if ort.GetVersion() != "" {
			return
		}
		if libPath == "" {
			envErr = errors.New("face: 未配置 ONNX Runtime 库路径")
			return
		}
		if _, err := os.Stat(libPath); err != nil {
			envErr = fmt.Errorf("face: ONNX Runtime 库：%w", err)
			return
		}
		ort.SetSharedLibraryPath(libPath)
		if err := ort.InitializeEnvironment(); err != nil && ort.GetVersion() == "" {
			envErr = fmt.Errorf("face: 初始化 ONNX Runtime：%w", err)
		}
	})
	return envErr
}

func ensureEnv() error {
	if ort.GetVersion() != "" {
		return nil
	}
	if envErr != nil {
		return envErr
	}
	return errors.New("face: ONNX Runtime 尚未初始化")
}

// Version reports the ONNX Runtime version, or "" when not initialised.
func Version() string { return ort.GetVersion() }

// Embedding is one stored face vector tied to a person.
type Embedding struct {
	PersonID int64
	Name     string
	Vec      []float32
}

// Known is the stored-library row used by MatchBest.
type Known struct {
	PersonID int64
	Name     string
	Vec      []float32
}

// MatchBest is Best over the store's Known rows.
func MatchBest(probe []float32, known []Known, threshold, margin float64) (Match, bool) {
	lib := make([]Embedding, len(known))
	for i, k := range known {
		lib[i] = Embedding{PersonID: k.PersonID, Name: k.Name, Vec: k.Vec}
	}
	return Best(probe, lib, threshold, margin)
}

// EncodeVec packs a vector for BLOB storage.
func EncodeVec(v []float32) []byte { return EncodeEmbedding(v) }

// DecodeVec unpacks a BLOB written by EncodeVec.
func DecodeVec(b []byte) []float32 { return DecodeEmbedding(b) }

// Match is the best candidate for a probe embedding.
type Match struct {
	PersonID int64
	Name     string
	Score    float64
	Second   float64
}

// How a match should be shown. A face that clears the threshold but sits too
// close to a different person is not "unknown": somebody saw it, the model just
// cannot say who, and hiding that behind an empty label loses the hint.
const (
	StateNamed   = "named"
	StateSuspect = "suspect"
	StateUnknown = "unknown"
)

// State classifies the match with the same two numbers Best uses.
func (m Match) State(threshold, margin float64) string {
	if m.Score < 0 || m.Score < threshold {
		return StateUnknown
	}
	if m.Second >= 0 && m.Score-m.Second < margin {
		return StateSuspect
	}
	return StateNamed
}

// Cosine returns the cosine similarity of two vectors (0 when either is empty).
func Cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// Best picks the closest person. It returns ok=false when the best score is
// below threshold or when the runner-up (a different person) is within margin:
// between two similar people an unknown label is better than a wrong name.
//
// Each person is scored twice — best single sample and the centroid of all
// their samples — and the better of the two counts. One enrolment is a single
// viewpoint; a centroid of three cancels part of that bias, while the single
// best sample keeps a good angle from being averaged away.
func Best(probe []float32, lib []Embedding, threshold, margin float64) (Match, bool) {
	type person struct {
		id    int64
		name  string
		score float64
		sum   []float32
		n     int
	}
	byID := map[int64]*person{}
	var order []*person
	for _, e := range lib {
		if len(e.Vec) != len(probe) || len(probe) == 0 {
			continue
		}
		s := Cosine(probe, e.Vec)
		p := byID[e.PersonID]
		if p == nil {
			p = &person{id: e.PersonID, name: e.Name, score: s, sum: make([]float32, len(probe))}
			byID[e.PersonID] = p
			order = append(order, p)
		}
		if s > p.score {
			p.score = s
		}
		for i := range e.Vec {
			p.sum[i] += e.Vec[i]
		}
		p.n++
	}
	for _, p := range order {
		if p.n < 2 {
			continue
		}
		mean := make([]float32, len(p.sum))
		for i := range p.sum {
			mean[i] = p.sum[i] / float32(p.n)
		}
		if c := Cosine(probe, mean); c > p.score {
			p.score = c
		}
	}
	best := Match{Score: -1, Second: -1}
	for _, p := range order {
		switch {
		case p.score > best.Score:
			best.Second = best.Score
			best.Score, best.PersonID, best.Name = p.score, p.id, p.name
		case p.score > best.Second:
			best.Second = p.score
		}
	}
	if best.Score < threshold {
		return best, false
	}
	if best.Second >= 0 && best.Score-best.Second < margin {
		return best, false
	}
	return best, true
}

// EncodeEmbedding packs a vector as little-endian float32 for BLOB storage.
func EncodeEmbedding(v []float32) []byte {
	buf := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return buf
}

// DecodeEmbedding unpacks a BLOB written by EncodeEmbedding.
func DecodeEmbedding(b []byte) []float32 {
	if len(b) < 4 || len(b)%4 != 0 {
		return nil
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}
