package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/decode"
	"kanjia/internal/face"
	"kanjia/internal/notify"
	"kanjia/internal/store"
)

// ErrFaceDisabled is returned when the face library is switched off or its
// models are missing.
var ErrFaceDisabled = errors.New("人脸识别未启用")

// faceEngine lazily opens both ONNX models. A failure is cached so a missing
// model does not retry on every event.
func (r *Runtime) faceEngine() (*face.Engine, error) {
	r.faceMu.Lock()
	defer r.faceMu.Unlock()
	if r.faceEng != nil {
		return r.faceEng, nil
	}
	if r.faceErr != nil {
		return nil, r.faceErr
	}
	if !r.cfg.Face.Enabled {
		r.faceErr = ErrFaceDisabled
		return nil, r.faceErr
	}
	if !fileExists(r.cfg.Face.ModelPath) || !fileExists(r.cfg.Face.RecModelPath) {
		r.faceErr = fmt.Errorf("找不到人脸模型：%s / %s", r.cfg.Face.ModelPath, r.cfg.Face.RecModelPath)
		r.log.Warn("face: model missing", "det", r.cfg.Face.ModelPath, "rec", r.cfg.Face.RecModelPath)
		return nil, r.faceErr
	}
	eng, err := face.New(face.Options{
		LibPath:     r.cfg.AI.RuntimeLib,
		DetModel:    r.cfg.Face.ModelPath,
		RecModel:    r.cfg.Face.RecModelPath,
		MinScore:    r.cfg.Face.MinScore,
		MinFacePx:   r.cfg.Face.MinFacePx,
		Threads:     r.cfg.AI.Concurrency + 1,
		MatchThresh: r.cfg.Face.MatchThreshold,
		MatchMargin: r.cfg.Face.MatchMargin,
	})
	if err != nil {
		r.faceErr = err
		r.log.Warn("face: init failed", "err", err)
		return nil, err
	}
	r.faceEng = eng
	r.log.Info("face: models loaded", "det", r.cfg.Face.ModelPath, "rec", r.cfg.Face.RecModelPath)
	return eng, nil
}

// resetFaceEngine drops the cached engine so the next call re-reads the config
// (used after a settings change).
func (r *Runtime) resetFaceEngine() {
	r.faceMu.Lock()
	eng := r.faceEng
	r.faceEng = nil
	r.faceErr = nil
	r.faceMu.Unlock()
	if eng != nil {
		eng.Close()
	}
}

// ResetFaceEngine is the exported hook used by the settings handler.
func (r *Runtime) ResetFaceEngine() { r.resetFaceEngine() }

// recognizeEvent runs face detection on the event frame, matches the vectors
// against the local library and stores the result. It never fails the caller.
func (r *Runtime) recognizeEvent(eventID int64, lens string, f decode.Frame, dets []ai.Detection) {
	if !r.cfg.Face.Enabled || !hasPersonDet(dets) {
		return
	}
	eng, err := r.faceEngine()
	if err != nil {
		return
	}
	if !r.faceSlot(lens, time.Duration(r.cfg.Face.CooldownSec)*time.Second) {
		return
	}
	started := time.Now()
	cands := r.detectFaces(eng, f, dets)
	if err != nil {
		r.log.Warn("face: detect failed", "lens", lens, "err", err)
		return
	}
	if len(cands) == 0 {
		r.log.Info("face: no face found", "event", eventID, "lens", lens,
			"frame", fmt.Sprintf("%dx%d", f.W, f.H), "persons", len(dets),
			"ms", time.Since(started).Milliseconds())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	known, err := r.st.KnownFaces(ctx)
	if err != nil {
		r.log.Warn("face: load library failed", "err", err)
		return
	}
	rows := make([]store.EventFace, 0, len(cands))
	for i, c := range cands {
		m, ok := face.MatchBest(c.Vec, known, r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin)
		// Keep a crop so the UI can show who was seen without re-decoding the
		// original segment. Every candidate gets one: the enrolment picker lets
		// the operator name a face that was never matched to anybody.
		thumb := r.saveFaceThumb(eventID, i, f, c.Face.Box)
		if goodCandidate(c) {
			cand := store.FaceCandidate{
				EventID:   eventID,
				LensID:    lens,
				ThumbPath: thumb,
				Vec:       face.EncodeVec(c.Vec),
				Score:     round3(c.Face.Score),
			}
			if ok {
				cand.PersonID = m.PersonID
				cand.Name = m.Name
			}
			if _, err := r.st.InsertFaceCandidate(ctx, cand); err != nil {
				r.log.Debug("face: candidate store failed", "event", eventID, "err", err)
			}
		}
		if !ok && !r.cfg.Face.KeepUnknown {
			continue
		}
		row := store.EventFace{EventID: eventID, Score: round3(m.Score)}
		if ok {
			row.PersonID = m.PersonID
			row.Name = m.Name
		}
		rows = append(rows, row)
	}
	// The picker only needs a recent window; older crops are dead weight.
	if n, err := r.st.PruneFaceCandidates(ctx, 500); err == nil && n > 0 {
		r.log.Debug("face: pruned candidates", "n", n)
	}
	if len(rows) == 0 {
		return
	}
	if err := r.st.ReplaceEventFaces(ctx, eventID, rows); err != nil {
		r.log.Warn("face: store failed", "event", eventID, "err", err)
		return
	}
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Name != "" {
			names = append(names, row.Name)
		}
	}
	r.log.Info("face: recognised", "event", eventID, "faces", len(rows), "names", names, "ms", time.Since(started).Milliseconds())
	// Notifications already went out when the event was inserted; a face match
	// upgrades the alert only if the allowlist asked for it.
	r.notifyFaces(eventID, lens, rows)
}

// detectFaces runs YuNet around each person box instead of the whole frame.
// A person 60 px tall in a 4K frame gives a face of ~15 px, far below what the
// detector can resolve; cropping and upscaling that region is what makes the
// gate/yard cameras usable at all.
func (r *Runtime) detectFaces(eng *face.Engine, f decode.Frame, dets []ai.Detection) []face.Candidate {
	// Decoded frames are letterboxed into a square canvas while detections are
	// normalised to the video area. Cropping the bars out first keeps boxes and
	// pixels aligned; without it the crop lands on black bars, not on faces.
	x0, y0, cw, ch := contentRect(f.RGB, f.W, f.H)
	rgb, w, h := f.RGB, f.W, f.H
	if cw != f.W || ch != f.H {
		if c, ccw, cch := face.CropRGB(f.RGB, f.W, f.H, face.Box{X: float64(x0), Y: float64(y0), W: float64(cw), H: float64(ch)}); c != nil {
			rgb, w, h = c, ccw, cch
		}
	}
	regions := personRegions(dets, w, h)
	if len(regions) == 0 {
		regions = []face.Box{{X: 0, Y: 0, W: float64(w), H: float64(h)}}
	}
	var out []face.Candidate
	for _, reg := range regions {
		crop, cw2, ch2 := face.CropRGB(rgb, w, h, reg)
		if crop == nil || cw2 < 32 || ch2 < 32 {
			continue
		}
		scale := 1.0
		if short := math.Min(float64(cw2), float64(ch2)); short < 320 {
			scale = math.Min(4, 320/short)
		}
		if scale > 1.01 {
			nw, nh := int(float64(cw2)*scale), int(float64(ch2)*scale)
			if up := face.ResizeRGB(crop, cw2, ch2, nw, nh); up != nil {
				crop, cw2, ch2 = up, nw, nh
			} else {
				scale = 1
			}
		}
		got, err := eng.DetectAndEmbed(crop, cw2, ch2)
		if err != nil {
			r.log.Debug("face: region detect failed", "err", err)
			continue
		}
		for _, c := range got {
			c.Face.Box = face.Box{
				X: float64(x0) + reg.X + c.Face.Box.X/scale,
				Y: float64(y0) + reg.Y + c.Face.Box.Y/scale,
				W: c.Face.Box.W / scale,
				H: c.Face.Box.H / scale,
			}
			for i := range c.Face.Landmarks {
				c.Face.Landmarks[i][0] = float64(x0) + reg.X + c.Face.Landmarks[i][0]/scale
				c.Face.Landmarks[i][1] = float64(y0) + reg.Y + c.Face.Landmarks[i][1]/scale
			}
			out = append(out, c)
		}
	}
	return dedupeCandidates(out)
}

// contentRect finds the video area inside a letterboxed frame by trimming
// uniform dark bars. It falls back to the whole frame when the bars are not
// obvious, so a genuinely dark picture is never cropped away.
func contentRect(rgb []byte, w, h int) (x0, y0, cw, ch int) {
	if w <= 0 || h <= 0 || len(rgb) < w*h*3 {
		return 0, 0, w, h
	}
	rowDark := func(y int) bool {
		sum, mn, mx := 0, 255, 0
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			v := (int(rgb[i]) + int(rgb[i+1]) + int(rgb[i+2])) / 3
			sum += v
			if v < mn {
				mn = v
			}
			if v > mx {
				mx = v
			}
		}
		return sum/w < 8 && mx-mn < 12
	}
	colDark := func(x int) bool {
		sum, mn, mx := 0, 255, 0
		for y := 0; y < h; y++ {
			i := (y*w + x) * 3
			v := (int(rgb[i]) + int(rgb[i+1]) + int(rgb[i+2])) / 3
			sum += v
			if v < mn {
				mn = v
			}
			if v > mx {
				mx = v
			}
		}
		return sum/h < 8 && mx-mn < 12
	}
	for y0 < h/3 && rowDark(y0) {
		y0++
	}
	y1 := h
	for y1 > h*2/3 && rowDark(y1-1) {
		y1--
	}
	for x0 < w/3 && colDark(x0) {
		x0++
	}
	x1 := w
	for x1 > w*2/3 && colDark(x1-1) {
		x1--
	}
	if y1-y0 < h/4 || x1-x0 < w/4 {
		return 0, 0, w, h
	}
	return x0, y0, x1 - x0, y1 - y0
}

// A candidate is only worth showing in the picker when the detector is sure and
// the crop is big enough to recognise: a 10-pixel face upscaled four times is
// mush, and a picker full of mush is worse than an empty one.
const (
	candidateMinScore = 0.80
	candidateMinSide  = 40.0
)

func goodCandidate(c face.Candidate) bool {
	return c.Face.Score >= candidateMinScore && math.Min(c.Face.Box.W, c.Face.Box.H) >= candidateMinSide
}

// personRegions returns padded boxes around person detections. Faces sit near
// the top of a standing person, so the padding is asymmetric there.
func personRegions(dets []ai.Detection, w, h int) []face.Box {
	out := make([]face.Box, 0, len(dets))
	for _, d := range dets {
		if ai.Kind(d.Class) != "person" {
			continue
		}
		// YOLO boxes are stored normalized (0..1) because that is what survives
		// a frame size change; crop regions need pixels.
		box := d.Box
		if box.X <= 1.5 && box.Y <= 1.5 && box.W <= 1.5 && box.H <= 1.5 {
			box = ai.Box{
				X: box.X * float64(w), Y: box.Y * float64(h),
				W: box.W * float64(w), H: box.H * float64(h),
			}
		}
		pad := 0.18 * math.Max(box.W, box.H)
		bx := face.Box{
			X: box.X - pad,
			Y: box.Y - pad*1.6,
			W: box.W + 2*pad,
			H: box.H + pad*2.6,
		}
		if bx.X < 0 {
			bx.W += bx.X
			bx.X = 0
		}
		if bx.Y < 0 {
			bx.H += bx.Y
			bx.Y = 0
		}
		if bx.X+bx.W > float64(w) {
			bx.W = float64(w) - bx.X
		}
		if bx.Y+bx.H > float64(h) {
			bx.H = float64(h) - bx.Y
		}
		if bx.W < 24 || bx.H < 24 {
			continue
		}
		out = append(out, bx)
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

// dedupeCandidates keeps the best face per overlapping group and caps the list.
func dedupeCandidates(in []face.Candidate) []face.Candidate {
	if len(in) < 2 {
		return in
	}
	sort.SliceStable(in, func(i, j int) bool { return in[i].Face.Score > in[j].Face.Score })
	kept := make([]face.Candidate, 0, len(in))
	for _, c := range in {
		dup := false
		for _, k := range kept {
			if boxIoU(k.Face.Box, c.Face.Box) > 0.45 {
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, c)
		}
	}
	if len(kept) > 8 {
		kept = kept[:8]
	}
	return kept
}

func boxIoU(a, b face.Box) float64 {
	ix1, iy1 := math.Max(a.X, b.X), math.Max(a.Y, b.Y)
	ix2, iy2 := math.Min(a.X+a.W, b.X+b.W), math.Min(a.Y+a.H, b.Y+b.H)
	iw, ih := ix2-ix1, iy2-iy1
	if iw <= 0 || ih <= 0 {
		return 0
	}
	inter := iw * ih
	union := a.W*a.H + b.W*b.H - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}

func hasPersonDet(dets []ai.Detection) bool {
	for _, d := range dets {
		if ai.Kind(d.Class) == "person" {
			return true
		}
	}
	return false
}

func (r *Runtime) faceSlot(lens string, cooldown time.Duration) bool {
	if cooldown <= 0 {
		return true
	}
	now := time.Now()
	r.faceMu.Lock()
	defer r.faceMu.Unlock()
	if r.faceLast == nil {
		r.faceLast = make(map[string]time.Time)
	}
	if last, ok := r.faceLast[lens]; ok && now.Sub(last) < cooldown {
		return false
	}
	r.faceLast[lens] = now
	return true
}

func (r *Runtime) saveFaceThumb(eventID int64, idx int, f decode.Frame, b face.Box) string {
	crop, w, h := face.CropRGB(f.RGB, f.W, f.H, b)
	if crop == nil {
		return ""
	}
	dir := filepath.Join(r.cfg.DataDir, "faces")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	img := face.ToRGBA(crop, w, h)
	path := filepath.Join(dir, fmt.Sprintf("e%d-%d.jpg", eventID, idx))
	fh, err := os.Create(path)
	if err != nil {
		return ""
	}
	defer fh.Close()
	if err := jpeg.Encode(fh, img, &jpeg.Options{Quality: 82}); err != nil {
		return ""
	}
	return path
}

// EnrollFace adds one face from a still image (JPEG/PNG) to a person.
func (r *Runtime) EnrollFace(ctx context.Context, personID int64, img []byte, source string) (store.FaceRecord, error) {
	eng, err := r.faceEngine()
	if err != nil {
		return store.FaceRecord{}, err
	}
	rgb, w, h, err := decodeImageRGB(img)
	if err != nil {
		return store.FaceRecord{}, err
	}
	cands, err := eng.DetectAndEmbed(rgb, w, h)
	if err != nil {
		return store.FaceRecord{}, err
	}
	if len(cands) == 0 {
		return store.FaceRecord{}, face.ErrNoFace
	}
	best := cands[0]
	for _, c := range cands {
		if c.Face.Score > best.Face.Score {
			best = c
		}
	}
	var thumb string
	if p := r.saveFaceThumb(personID, int(time.Now().UnixNano()%100000), decode.Frame{RGB: rgb, W: w, H: h}, best.Face.Box); p != "" {
		thumb = p
	}
	return r.st.AddFace(ctx, personID, best.Vec, thumb, source)
}

// TestFace runs detection and matching without storing anything.
func (r *Runtime) TestFace(ctx context.Context, img []byte) ([]FaceProbe, error) {
	eng, err := r.faceEngine()
	if err != nil {
		return nil, err
	}
	rgb, w, h, err := decodeImageRGB(img)
	if err != nil {
		return nil, err
	}
	cands, err := eng.DetectAndEmbed(rgb, w, h)
	if err != nil {
		return nil, err
	}
	known, err := r.st.KnownFaces(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]FaceProbe, 0, len(cands))
	for _, c := range cands {
		m, ok := face.MatchBest(c.Vec, known, r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin)
		out = append(out, FaceProbe{
			Score:    round3(c.Face.Score),
			Box:      c.Face.Box,
			Name:     m.Name,
			PersonID: m.PersonID,
			Match:    round3(m.Score),
			Matched:  ok,
		})
	}
	return out, nil
}

// ScanEventFaces looks for faces in an event's stored thumbnail and keeps them
// as candidates. This is the cold-start path: cameras that already recorded
// people before face detection was switched on still get a pickable library,
// and it is what the picker's "扫描最近事件" button calls.
func (r *Runtime) ScanEventFaces(ctx context.Context, eventID int64) (int, error) {
	if eventID <= 0 {
		return 0, errors.New("事件编号无效")
	}
	ev, err := r.st.GetEvent(ctx, eventID)
	if err != nil {
		return 0, errors.New("事件不存在")
	}
	if ev.ThumbPath == "" {
		return 0, errors.New("这个事件没有缩略图")
	}
	img, err := os.ReadFile(ev.ThumbPath)
	if err != nil {
		return 0, errors.New("缩略图已丢失")
	}
	eng, err := r.faceEngine()
	if err != nil {
		return 0, err
	}
	// The thumbnail is written at full frame size, so the boxes stored with the
	// event still line up with it: crop each person region and let detectFaces
	// upscale, which is the only way a face at this distance is legible.
	rgb, w, h, err := decodeImageRGB(img)
	if err != nil {
		return 0, err
	}
	fr := decode.Frame{RGB: rgb, W: w, H: h, At: time.UnixMilli(ev.StartMS)}
	var dets []ai.Detection
	if ev.Detections != "" {
		if err := json.Unmarshal([]byte(ev.Detections), &dets); err != nil {
			dets = nil
		}
	}
	cands := r.detectFaces(eng, fr, dets)
	if len(cands) == 0 {
		// No person box to crop from: try the whole frame once.
		cands, err = eng.DetectAndEmbed(rgb, w, h)
		if err != nil {
			return 0, err
		}
	}
	if len(cands) == 0 {
		return 0, nil
	}
	known, err := r.st.KnownFaces(ctx)
	if err != nil {
		return 0, err
	}
	stored := 0
	for i, c := range cands {
		if !goodCandidate(c) {
			continue
		}
		// Offset the crop index so a re-scan never overwrites the crops the
		// live pipeline wrote for the same event.
		thumb := r.saveFaceThumb(eventID, 100+i, fr, c.Face.Box)
		m, ok := face.MatchBest(c.Vec, known, r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin)
		cand := store.FaceCandidate{
			EventID: eventID, LensID: ev.LensID, ThumbPath: thumb,
			Vec: face.EncodeVec(c.Vec), Score: round3(c.Face.Score),
		}
		if ok {
			cand.PersonID = m.PersonID
			cand.Name = m.Name
		}
		if _, err := r.st.InsertFaceCandidate(ctx, cand); err != nil {
			r.log.Debug("face: scan store failed", "event", eventID, "err", err)
			continue
		}
		stored++
	}
	if _, err := r.st.PruneFaceCandidates(ctx, 500); err != nil {
		r.log.Debug("face: prune failed", "err", err)
	}
	return stored, nil
}

// ScanRecentFaces backfills the picker from the newest events and stops once it
// has a handful of usable faces, so one click gives the operator something to
// choose from without walking the whole history.
func (r *Runtime) ScanRecentFaces(ctx context.Context, max int) (stored, scanned int, err error) {
	if max <= 0 {
		max = 8
	}
	events, err := r.st.ListEvents(ctx, store.EventFilter{Limit: 200})
	if err != nil {
		return 0, 0, err
	}
	for _, ev := range events {
		if stored >= max || scanned >= 80 {
			break
		}
		if ev.ThumbPath == "" {
			continue
		}
		scanned++
		n, err := r.ScanEventFaces(ctx, ev.ID)
		if err != nil {
			continue
		}
		stored += n
	}
	return stored, scanned, nil
}

// FaceProbe is one row of the "test a photo" response.
type FaceProbe struct {
	Score    float64  `json:"score"`
	Box      face.Box `json:"box"`
	Name     string   `json:"name,omitempty"`
	PersonID int64    `json:"person_id,omitempty"`
	Match    float64  `json:"match"`
	Matched  bool     `json:"matched"`
}

// FaceStatus reports why recognition is or is not running.
type FaceStatus struct {
	Enabled   bool   `json:"enabled"`
	Ready     bool   `json:"ready"`
	DetModel  bool   `json:"det_model"`
	RecModel  bool   `json:"rec_model"`
	Persons   int    `json:"persons"`
	Faces     int    `json:"faces"`
	Threshold float64 `json:"match_threshold"`
	Margin    float64 `json:"match_margin"`
	Error     string `json:"error,omitempty"`
}

// FaceStatus gathers the state shown in the settings page.
func (r *Runtime) FaceStatus(ctx context.Context) FaceStatus {
	st := FaceStatus{
		Enabled:   r.cfg.Face.Enabled,
		DetModel:  fileExists(r.cfg.Face.ModelPath),
		RecModel:  fileExists(r.cfg.Face.RecModelPath),
		Threshold: r.cfg.Face.MatchThreshold,
		Margin:    r.cfg.Face.MatchMargin,
	}
	persons, err := r.st.ListPersons(ctx)
	if err == nil {
		st.Persons = len(persons)
		for _, p := range persons {
			st.Faces += p.FaceCount
		}
	}
	if !st.Enabled {
		st.Error = "人脸识别在设置里是关闭的"
		return st
	}
	if !st.DetModel || !st.RecModel {
		st.Error = "找不到人脸模型文件"
		return st
	}
	if eng, err := r.faceEngine(); err != nil || eng == nil {
		if err != nil {
			st.Error = err.Error()
		}
		return st
	}
	st.Ready = true
	return st
}

// decodeImageRGB turns a JPEG/PNG into a tightly packed RGB buffer.
func decodeImageRGB(data []byte) ([]byte, int, int, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("无法解码图片：%w", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	rgb := make([]byte, w*h*3)
	i := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			rgb[i], rgb[i+1], rgb[i+2] = byte(r>>8), byte(g>>8), byte(bl>>8)
			i += 3
		}
	}
	return rgb, w, h, nil
}

func round3(v float64) float64 { return float64(int(v*1000+0.5)) / 1000 }

// notifyFaces sends a follow-up alert when a recognised person is on the
// allowlist. Events with no allowlist (or no match) keep the generic alert that
// already went out, so a household does not get two messages per visitor.
func (r *Runtime) notifyFaces(eventID int64, lens string, rows []store.EventFace) {
	allow := r.cfg.Notify.Persons
	if len(allow) == 0 || !r.cfg.Notify.MailEnabled {
		return
	}
	want := make(map[string]bool, len(allow))
	for _, n := range allow {
		want[n] = true
	}
	var hit []string
	for _, row := range rows {
		if row.Name != "" && want[row.Name] {
			hit = append(hit, row.Name)
		}
	}
	if len(hit) == 0 {
		return
	}
	m := r.mailer()
	if !m.Configured() {
		return
	}
	subject := fmt.Sprintf("[kanjia] 识别到 %s · %s", joinNames(hit), time.Now().Format("01-02 15:04"))
	body := fmt.Sprintf("镜头 %s 的事件 #%d 识别到：%s\n", lens, eventID, joinNames(hit))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for attempt := 0; attempt < 3; attempt++ {
		if err := m.Send(ctx, notify.Message{Subject: subject, Text: body}); err == nil {
			return
		}
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	r.log.Warn("face: notify failed", "event", eventID)
}

func joinNames(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += "、"
		}
		out += n
	}
	return out
}
