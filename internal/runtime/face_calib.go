package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"

	"kanjia/internal/face"
	"kanjia/internal/store"
)

// EnrollFromCandidate turns a face the pipeline already saw into an enrolled
// sample. This is the shortcut the picker needs: the crop is on disk, the
// vector is already computed, and no photo has to be dug out of a phone.
func (r *Runtime) EnrollFromCandidate(ctx context.Context, candidateID, personID int64) (store.FaceRecord, error) {
	if candidateID <= 0 || personID <= 0 {
		return store.FaceRecord{}, errors.New("需要同时指定候选和人物")
	}
	eng, err := r.faceEngine()
	if err != nil {
		return store.FaceRecord{}, err
	}
	c, err := r.st.GetFaceCandidate(ctx, candidateID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.FaceRecord{}, errors.New("这张候选已经过期了")
		}
		return store.FaceRecord{}, err
	}
	person, err := r.st.GetPerson(ctx, personID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.FaceRecord{}, errors.New("人物不存在")
		}
		return store.FaceRecord{}, err
	}
	thumb := c.ThumbPath
	// Always re-embed from the crop.
	//
	// Reusing the stored vector whenever the dimensions match looks cheaper, but
	// the candidate table records no model identity: a vector of the right width
	// may come from a different file of the same shape, and AddFace would stamp
	// it with the *current* fingerprint. That manufactures a vector claiming a
	// provenance it never had, which is worse than the one-off adoption of
	// legacy rows — it keeps happening. One detection pass per enrollment is a
	// fair price for a library that does not lie about where its vectors came
	// from.
	if thumb == "" {
		return store.FaceRecord{}, errors.New("这个候选没有留下面部图片，换一张吧")
	}
	img, rerr := os.ReadFile(thumb)
	if rerr != nil {
		return store.FaceRecord{}, errors.New("候选图片已丢失")
	}
	rgb, w, h, rerr := decodeImageRGB(img)
	if rerr != nil {
		return store.FaceRecord{}, rerr
	}
	cands, _, _, _, rerr := detectInCropCanvas(eng, rgb, w, h)
	if rerr != nil {
		return store.FaceRecord{}, rerr
	}
	if len(cands) == 0 {
		return store.FaceRecord{}, errors.New("这张图里再没找到人脸，换一张吧")
	}
	best := cands[0]
	for _, x := range cands {
		if x.Face.Score > best.Face.Score {
			best = x
		}
	}
	vec := best.Vec
	rec, err := r.st.AddFace(ctx, personID, vec, thumb, fmt.Sprintf("candidate:%d", candidateID))
	if err != nil {
		return store.FaceRecord{}, err
	}
	if err := r.st.MarkFaceCandidatePerson(ctx, candidateID, personID, person.Name); err == nil {
		r.log.Info("face: enrolled from candidate", "candidate", candidateID, "person", person.Name)
	}
	// The event that produced this crop should carry the name right away: the
	// operator named a face he can see on that card, and waiting for a rescan
	// (or for the same person to walk past again) makes the feature look broken.
	if c.EventID > 0 {
		if err := r.st.SetEventFacePerson(ctx, c.EventID, personID, person.Name, c.Score); err != nil {
			r.log.Debug("face: label event failed", "event", c.EventID, "err", err)
		}
	}
	return rec, nil
}

// CalibRow is one stored candidate expressed against the current library.
type CalibRow struct {
	CandidateID int64   `json:"candidate_id"`
	EventID     int64   `json:"event_id"`
	Best        string  `json:"best"`
	Score       float64 `json:"score"`
	Second      float64 `json:"second"`
	State       string  `json:"state"`
}

// Calibration is the threshold-tuning view: it answers "where do the scores
// actually sit" instead of leaving the operator to guess a number.
type Calibration struct {
	Model       string     `json:"model"`
	Dim         int        `json:"dim"`
	Threshold   float64    `json:"threshold"`
	Margin      float64    `json:"margin"`
	Persons     int        `json:"persons"`
	Vectors     int        `json:"vectors"`
	Candidates  int        `json:"candidates"`
	Stale       int        `json:"stale"`
	Named       int        `json:"named"`
	Suspect     int        `json:"suspect"`
	Unknown     int        `json:"unknown"`
	BestScore   float64    `json:"best_score"`
	MedianScore float64    `json:"median_score"`
	Rows        []CalibRow `json:"rows"`
	Hint        string     `json:"hint"`

	// Labelled subset: what the operator confirmed, and what each threshold
	// would do on it. Empty until somebody labels a candidate.
	Labels    int           `json:"labels,omitempty"`
	Positives int           `json:"positives,omitempty"`
	Negatives int           `json:"negatives,omitempty"`
	Sweep     []CalibBucket `json:"sweep,omitempty"`
	Suggested float64       `json:"suggested_threshold,omitempty"`
}

// CalibrateFaces scores every stored candidate against the whole library.
func (r *Runtime) CalibrateFaces(ctx context.Context) (Calibration, error) {
	eng, err := r.faceEngine()
	if err != nil {
		return Calibration{}, err
	}
	known, err := r.st.KnownFaces(ctx, eng.ModelName())
	if err != nil {
		return Calibration{}, err
	}
	list, err := r.st.ListFaceCandidates(ctx, 200, false)
	if err != nil {
		return Calibration{}, err
	}
	out := Calibration{
		Model: eng.ModelName(), Dim: eng.Dim(),
		Threshold: r.cfg.Face.MatchThreshold, Margin: r.cfg.Face.MatchMargin,
		Vectors: len(known), Candidates: len(list),
		Rows: make([]CalibRow, 0, len(list)),
	}
	people := map[int64]bool{}
	for _, k := range known {
		people[k.PersonID] = true
	}
	out.Persons = len(people)

	scores := make([]float64, 0, len(list))
	vecs := make(map[int64][]float32, len(list))
	for _, c := range list {
		// The list query leaves the blob out on purpose; fetch the vector for
		// the handful of rows that actually get scored.
		full, gerr := r.st.GetFaceCandidate(ctx, c.ID)
		if gerr != nil {
			continue
		}
		vec, derr := full.CandidateVector()
		if derr != nil || len(vec) != eng.Dim() {
			out.Stale++
			continue
		}
		vecs[c.ID] = vec
		m, _ := face.MatchBest(vec, known, out.Threshold, out.Margin)
		state := m.State(out.Threshold, out.Margin)
		switch state {
		case face.StateNamed:
			out.Named++
		case face.StateSuspect:
			out.Suspect++
		default:
			out.Unknown++
		}
		out.Rows = append(out.Rows, CalibRow{
			CandidateID: c.ID, EventID: c.EventID,
			Best: m.Name, Score: round3(mathMax(m.Score, 0)), Second: round3(mathMax(m.Second, 0)), State: state,
		})
		if m.Score > 0 {
			scores = append(scores, m.Score)
		}
	}
	if len(scores) > 0 {
		sortFloats(scores)
		out.MedianScore = round3(scores[len(scores)/2])
		out.BestScore = round3(scores[len(scores)-1])
	}
	out.Labels, out.Positives, out.Negatives, out.Sweep, out.Suggested =
		r.labelSweep(ctx, eng.Dim(), known, vecs)
	out.Hint = calibrationHint(out)
	return out, nil
}

// calibrationHint turns the counts into the one sentence that matters: is the
// threshold too high, too low, or does the margin keep stealing the decisions.
func calibrationHint(c Calibration) string {
	if c.Vectors == 0 {
		return "人物库里还没有人脸向量，先把候选登记给某个人再来看分数"
	}
	if c.Candidates == 0 {
		return "还没有候选脸，先跑一次「从录像回扫」"
	}
	if c.Stale == c.Candidates {
		return "这些候选是用上一版模型提出来的，重新回扫一次才有分可比"
	}
	if c.Named == 0 && c.Suspect > 0 {
		return fmt.Sprintf("有 %d 张像某个人但和候选人差得太近：把领先幅度调小，或给那个人多录几张", c.Suspect)
	}
	if c.Named == 0 {
		return fmt.Sprintf("最高分只有 %0.2f，还没够到阈值 %0.2f：先把最像的几张手动登记，再回扫一次", c.BestScore, c.Threshold)
	}
	if c.Unknown > c.Named*3 {
		return fmt.Sprintf("%d 张低于阈值、%d 张认出：阈值 %0.2f 偏保守，可以先看一遍低分候选再决定要不要降", c.Unknown, c.Named, c.Threshold)
	}
	return fmt.Sprintf("%d 张认出、%d 张拿不准、%d 张不认识，阈值 %0.2f 大致合适", c.Named, c.Suspect, c.Unknown, c.Threshold)
}

func mathMax(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func sortFloats(v []float64) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}
