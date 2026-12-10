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
	"strconv"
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
		DetKind:     r.cfg.Face.DetKind,
		RecKind:     r.cfg.Face.RecKind,
	})
	if err != nil {
		r.faceErr = err
		r.log.Warn("face: init failed", "err", err)
		return nil, err
	}
	r.faceEng = eng
	r.log.Info("face: models loaded", "det", r.cfg.Face.ModelPath, "rec", r.cfg.Face.RecModelPath)
	r.registerFaceModelIdentity(eng)
	return eng, nil
}

// registerFaceModelIdentity records which file is producing vectors and makes
// matching use that answer.
//
// Three cases, and they must not be conflated:
//   - no state row: first run with this model name. If no vector exists yet,
//     there is nothing to interpret: the identity is simply recorded. If vectors
//     already exist they predate any fingerprint, and nothing recorded which file
//     made them — so they are *not* blessed with the current hash. They stay in
//     the legacy state, keep matching (an upgrade must not silently stop
//     recognising everybody), and the status asks for one confirmation.
//   - same fingerprint: nothing to do, but an unconfirmed legacy state stays
//     unconfirmed until an administrator confirms it.
//   - different fingerprint: the file was replaced. New vectors get the new
//     identity, old ones keep theirs and drop out of matching. Nothing is
//     deleted, and rebuilding them stays an explicit operator action.
func (r *Runtime) registerFaceModelIdentity(eng *face.Engine) {
	id := eng.RecognizerIdentity()
	name := eng.ModelName()
	if !id.Known() {
		// No identity: nothing can be verified, so nothing is claimed. Matching
		// falls back to vectors that are equally unverified, and the status says
		// the identity is unknown.
		r.st.SetFaceModelFingerprint(name, "")
		r.st.SetFaceModelLegacy(name, false)
		r.log.Warn("face: model identity unknown, matching unverified vectors only",
			"model", name, "err", id.Error)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	prev, ok, err := r.st.GetFaceModelState(ctx, name)
	if err != nil {
		r.log.Warn("face: read model state", "err", err)
		return
	}
	now := time.Now().UnixMilli()
	switch {
	case !ok:
		legacy, cerr := r.st.CountLegacyFaces(ctx, name)
		if cerr != nil {
			r.log.Warn("face: count legacy vectors", "err", cerr)
		}
		state := store.FaceModelOK
		note := ""
		if legacy > 0 {
			state = store.FaceModelLegacy
			note = "旧特征没有记录来源，等待管理员确认"
		}
		if serr := r.st.SaveFaceModelState(ctx, store.FaceModelState{
			Name: name, FP: id.SHA256, Dim: eng.Dim(), State: state, UpdatedMS: now, Note: note,
		}); serr != nil {
			r.log.Warn("face: save model state", "err", serr)
		}
		r.st.SetFaceModelFingerprint(name, id.SHA256)
		r.st.SetFaceModelLegacy(name, legacy > 0)
		if legacy > 0 {
			r.log.Warn("face: legacy vectors await confirmation",
				"model", name, "sha256", id.Short, "vectors", legacy)
		} else {
			r.log.Info("face: model identity recorded", "model", name, "sha256", id.Short)
		}
	case prev.FP == id.SHA256:
		r.st.SetFaceModelFingerprint(name, id.SHA256)
		r.st.SetFaceModelLegacy(name, prev.State == store.FaceModelLegacy)
	default:
		if serr := r.st.SaveFaceModelState(ctx, store.FaceModelState{
			Name: name, FP: id.SHA256, Dim: eng.Dim(), State: store.FaceModelChanged, UpdatedMS: now,
			Note: "模型文件内容已变，旧特征已隔离",
		}); serr != nil {
			r.log.Warn("face: save model state", "err", serr)
		}
		r.st.SetFaceModelFingerprint(name, id.SHA256)
		r.st.SetFaceModelLegacy(name, false)
		total, usable, quarantined, serr := r.st.FaceModelSplit(ctx, name, id.SHA256)
		if serr != nil {
			r.log.Warn("face: count quarantined vectors", "err", serr)
		}
		r.log.Warn("face: recognizer content changed",
			"model", name, "was", shortHash(prev.FP), "now", id.Short,
			"vectors", total, "usable", usable, "quarantined", quarantined)
	}
}

// AdoptFaceModelIdentity confirms that the model file on disk is the one that
// produced the vectors which predate fingerprints. Until an administrator does
// this, those vectors keep matching in the legacy state but the system does not
// claim to know where they came from.
func (r *Runtime) AdoptFaceModelIdentity(ctx context.Context) (int64, error) {
	eng, err := r.faceEngine()
	if err != nil {
		return 0, err
	}
	id := eng.RecognizerIdentity()
	if !id.Known() {
		return 0, errors.New("模型文件读不出来，无法确认身份")
	}
	name := eng.ModelName()
	n, err := r.st.AdoptLegacyFaces(ctx, name, id.SHA256)
	if err != nil {
		return 0, err
	}
	if err := r.st.SaveFaceModelState(ctx, store.FaceModelState{
		Name: name, FP: id.SHA256, Dim: eng.Dim(), State: store.FaceModelOK,
		UpdatedMS: time.Now().UnixMilli(), Note: "已由管理员确认",
	}); err != nil {
		return n, err
	}
	r.st.SetFaceModelFingerprint(name, id.SHA256)
	r.st.SetFaceModelLegacy(name, false)
	r.log.Info("face: legacy vectors confirmed", "model", name, "sha256", id.Short, "vectors", n)
	return n, nil
}

func shortHash(fp string) string {
	if len(fp) >= 12 {
		return fp[:12]
	}
	return fp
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
	if !r.cfg.Face.Enabled || len(dets) == 0 {
		return
	}
	eng, err := r.faceEngine()
	if err != nil {
		return
	}
	if !r.faceSlot(lens, time.Duration(r.cfg.Face.CooldownSec)*time.Second) {
		r.setFaceStatus(eventID, "cooldown")
		return
	}
	r.faceStat.add("events")
	started := time.Now()
	// The frame the pipeline hands over is a 960 px square: a person standing in
	// the room is 59 px tall there, which makes the face eight pixels. The
	// segment the lens is writing still holds the 2560x1440 stream, so the
	// pixels exist — they are just not in this frame. Native extraction wins
	// when it finds anything; the decoded frame stays as the fallback for a
	// segment that has already rotated away.
	cands, src := r.detectCandidates(context.Background(), eng, lens, f, dets)
	if len(cands) == 0 {
		r.log.Info("face: no face found", "event", eventID, "lens", lens,
			"frame", fmt.Sprintf("%dx%d", src.W, src.H), "persons", len(dets),
			"native", r.cfg.Face.Native, "ms", time.Since(started).Milliseconds())
		r.setFaceStatus(eventID, "no_face")
		return
	}
	r.faceStat.addN("candidates", int64(len(cands)))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	known, err := r.st.KnownFaces(ctx, eng.ModelName())
	if err != nil {
		r.log.Warn("face: load library failed", "err", err)
		return
	}
	rows := make([]store.EventFace, 0, len(cands))
	persons := personPixels(dets, src)
	gates := r.faceGatesFor()
	// One line on the event card has to explain the whole pass, so keep the
	// tally here instead of leaving the operator to read the log.
	named, kept, night, small := 0, 0, 0, 0
	reasons := map[string]int{}
	for i, c := range cands {
		m, ok := face.MatchBest(c.Vec, known, r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin)
		// A face smaller than the recognition floor is still shown to the
		// operator — they may well recognise the person — but its vector is not
		// trusted enough to put a name on the event or to enter the library.
		side := math.Min(c.Face.Box.W, c.Face.Box.H)
		nameable := gates.minRecog <= 0 || side >= gates.minRecog
		if ok && nameable {
			r.faceStat.add("named")
			named++
		} else if ok {
			r.faceStat.add("small_unnamed")
		}
		if !nameable {
			small++
		}
		// Keep a crop so the UI can show who was seen without re-decoding the
		// original segment. Every candidate gets one: the enrolment picker lets
		// the operator name a face that was never matched to anybody.
		thumb := r.saveFaceThumb(eventID, i, src, c.Face)
		if why, q := rejectReason(c, persons, src, gates); why == "" {
			kept++
			if q.Night {
				night++
			}
			cand := store.FaceCandidate{
				EventID:   eventID,
				LensID:    lens,
				ThumbPath: thumb,
				Vec:       face.EncodeVec(c.Vec),
				Score:     round3(c.Face.Score),
				Quality:   round3(q.Score),
				State:     m.State(r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin),
			}
			// A night-vision face is grey: the vector cannot be compared with the
			// daylight samples, so it is kept as a candidate for the operator to
			// confirm, but it does not get a name and does not enter the library.
			// The same goes for a face below the recognition floor.
			if ok && nameable && (!q.Night || r.cfg.Face.NightEnroll) {
				cand.PersonID = m.PersonID
				cand.Name = m.Name
			} else if (q.Night && !r.cfg.Face.NightEnroll) || !nameable {
				cand.State = face.StateUnknown
			}
			if _, err := r.storeCandidate(ctx, cand, c.Vec, src.At); err != nil {
				r.log.Debug("face: candidate store failed", "event", eventID, "err", err)
			}
			// A match can name the face, but only a frame where the detector
			// also saw a person is allowed to teach the library: otherwise a
			// photo on the wall slowly becomes a sample of whoever it shows.
			if ok && nameable && len(persons) > 0 && (!q.Night || r.cfg.Face.NightEnroll) {
				r.growPerson(ctx, m.PersonID, c.Vec, thumb, m.Score, q.Score)
			}
		} else {
			r.faceStat.add("rejected:" + why)
			reasons[why]++
			r.log.Info("face: candidate rejected", "event", eventID, "lens", lens, "why", why,
				"score", round3(c.Face.Score), "side", math.Round(side))
		}
		if !ok && !r.cfg.Face.KeepUnknown {
			continue
		}
		row := store.EventFace{EventID: eventID, Score: round3(m.Score)}
		if ok && nameable {
			row.PersonID = m.PersonID
			row.Name = m.Name
		}
		rows = append(rows, row)
	}
	status := "unknown"
	switch {
	case named > 0:
		status = "named"
	case kept == 0:
		// Nothing usable came out of this event; report the reason that cost
		// the most faces rather than the first one the loop happened to hit.
		worst, worstN := "", 0
		for why, n := range reasons {
			if n > worstN || (n == worstN && why < worst) {
				worst, worstN = why, n
			}
		}
		if worst != "" {
			status = "rejected:" + worst
		}
	case night > 0:
		status = "night"
	case small > 0:
		status = "small"
	}
	r.setFaceStatus(eventID, status)
	// The picker only needs a recent window; older crops are dead weight.
	if n, err := r.st.PruneFaceCandidates(ctx, 500); err == nil && n > 0 {
		r.log.Debug("face: pruned candidates", "n", n)
	}
	if err := r.replaceFacesKeepingNames(ctx, eventID, rows); err != nil {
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
	var out []face.Candidate
	// Whole frame first, raw pixels — no letterbox trim. contentRect is only
	// needed to line person boxes up with a letterboxed canvas; running it over
	// the whole frame is how real faces got lost, because a dark room reads as
	// bars and the trim can shave a third off the width, which is exactly where
	// a person standing on the left of the picture is.
	if got, err := eng.DetectAndEmbed(f.RGB, f.W, f.H); err == nil {
		out = append(out, got...)
	} else {
		r.log.Debug("face: frame detect failed", "err", err)
	}
	for _, reg := range personRegions(dets, w, h) {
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
		return sum/w < 6 && mx-mn < 6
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
		return sum/h < 6 && mx-mn < 6
	}
	for y0 < h/4 && rowDark(y0) {
		y0++
	}
	y1 := h
	for y1 > h*3/4 && rowDark(y1-1) {
		y1--
	}
	for x0 < w/4 && colDark(x0) {
		x0++
	}
	x1 := w
	for x1 > w*3/4 && colDark(x1-1) {
		x1--
	}
	if y1-y0 < h/4 || x1-x0 < w/4 {
		return 0, 0, w, h
	}
	return x0, y0, x1 - x0, y1 - y0
}

// A candidate is only worth showing in the picker when the detector is sure and
// the face is big enough *in the original frame*.
//
// The size test used to run in crop coordinates, which made upscaling defeat
// it: a 40 px wide "person" on a TV screen got enlarged four times, so its
// 10-pixel face passed as 40 px and filled the picker while real faces in the
// room were dropped for scoring 0.70–0.78. Measuring the box after it has been
// mapped back to frame pixels is what separates a face on the wall-mounted TV
// (≈12 px) from a person standing in the room (34–82 px measured here).
const (
	candidateMinScore    = 0.62
	candidateMinSidePx   = 24.0
	candidateMinSideFrac = 0.028
)

func goodCandidate(c face.Candidate, w, h int, minSide float64) bool {
	if c.Face.Score < candidateMinScore {
		return false
	}
	side := math.Min(c.Face.Box.W, c.Face.Box.H)
	if side < minSide {
		return false
	}
	short := float64(w)
	if float64(h) < short {
		short = float64(h)
	}
	return side >= candidateMinSideFrac*short
}

// Faces that are not attached to a person the detector actually saw are almost
// always something else wearing a face: a wall clock, a photograph, a poster.
// Requiring the face centre to sit inside a person box removed every one of
// those on this camera, and the minimum width keeps a figure printed on a TV
// screen (a 40 px "person" in a 960 px frame) from qualifying.
const (
	personMinWidthFrac = 0.06
	faceMinLuma        = 38.0
)

// personPixels converts the detections of one frame into pixels of f.
//
// Detections are normalised to the frame the detector actually saw, which is
// the square the decoder produces: the picture sits in a band across the middle
// with black bars above and below. Treating those numbers as already
// picture-relative shifted every person box up by the bar height — 210 px on a
// 960x960 frame, which is exactly where the head is, so faces failed the
// "is there a person here" gate while the box visibly covered the person. The
// box is converted to a fraction of the picture area first, then scaled into f,
// which may be that same square or the native 2560x1440 frame.
func personPixels(dets []ai.Detection, f decode.Frame) []face.Box {
	x0, y0, cw, ch := contentRect(f.RGB, f.W, f.H)
	if cw <= 0 || ch <= 0 {
		x0, y0, cw, ch = 0, 0, f.W, f.H
	}
	// The detector saw a frame of the picture's aspect, so the bar fraction
	// follows from the content aspect of f.
	bar := 0.0
	if aspect := float64(cw) / float64(ch); aspect > 1.01 {
		bar = (1 - 1/aspect) / 2
	}
	inner := 1 - 2*bar
	out := make([]face.Box, 0, len(dets))
	for _, d := range dets {
		if ai.Kind(d.Class) != "person" {
			continue
		}
		b := d.Box
		if b.X > 1.5 || b.Y > 1.5 || b.W > 1.5 || b.H > 1.5 {
			// Pixels of the detected frame: normalise before converting.
			b = ai.Box{
				X: b.X / float64(f.W), Y: b.Y / float64(f.H),
				W: b.W / float64(f.W), H: b.H / float64(f.H),
			}
		}
		out = append(out, face.Box{
			X: b.X*float64(cw) + float64(x0),
			Y: (b.Y-bar)/inner*float64(ch) + float64(y0),
			W: b.W * float64(cw),
			H: b.H / inner * float64(ch),
		})
	}
	return out
}

// faceNearPerson reports whether a face belongs to a person the detector saw.
//
// The old test asked for the face centre to sit inside the person box. That is
// wrong in the two cases this camera actually produces: a head bowed over a
// phone, or a person sitting with their shoulders turned, puts the face centre
// above the box drawn around the body, and somebody walking in from the edge of
// the frame has a box that stops at the picture border. Overlap plus a band
// above the box covers both. The television is still rejected: a face printed on
// the screen has no person box anywhere near it, and the minimum person width
// keeps a 40 px "person" on a screen from counting as somebody in the room.
func faceNearPerson(b face.Box, persons []face.Box, frameW int, overlapMin float64) bool {
	area := b.W * b.H
	if area <= 0 {
		return false
	}
	if overlapMin <= 0 {
		overlapMin = 0.3
	}
	minW := personMinWidthFrac * float64(frameW)
	for _, p := range persons {
		if p.W < minW {
			continue
		}
		ix := math.Min(b.X+b.W, p.X+p.W) - math.Max(b.X, p.X)
		iy := math.Min(b.Y+b.H, p.Y+p.H) - math.Max(b.Y, p.Y)
		if ix > 0 && iy > 0 && ix*iy/area >= overlapMin {
			return true
		}
		// Head above the body: the person detector often boxes only the torso,
		// so a face that sits just above the box top still belongs to it. The
		// face has to be over the body horizontally, though — that is what
		// keeps a poster on the wall from attaching to somebody across the room.
		if b.Y+b.H >= p.Y-0.5*p.H && b.Y+b.H <= p.Y+0.2*p.H {
			ox := math.Min(b.X+b.W, p.X+p.W) - math.Max(b.X, p.X)
			if ox >= 0.7*b.W {
				return true
			}
		}
	}
	return false
}

// insidePerson is the strict centre test, kept for the geometry tests that
// document why the overlap rule replaced it.
func insidePerson(b face.Box, persons []face.Box, frameW int) bool {
	cx, cy := b.X+b.W/2, b.Y+b.H/2
	minW := personMinWidthFrac * float64(frameW)
	for _, p := range persons {
		if p.W < minW {
			continue
		}
		if cx >= p.X && cx <= p.X+p.W && cy >= p.Y && cy <= p.Y+p.H {
			return true
		}
	}
	return false
}

// faceLuma is the mean brightness of the face box. Night frames score 0.67–0.88
// on pure sensor noise, and those crops are useless for recognition, so a dark
// box is dropped before it reaches the picker.
func faceLuma(rgb []byte, w, h int, b face.Box) float64 {
	x0 := int(math.Max(0, b.X))
	y0 := int(math.Max(0, b.Y))
	x1 := int(math.Min(float64(w), b.X+b.W))
	y1 := int(math.Min(float64(h), b.Y+b.H))
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	var sum, n int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*w + x) * 3
			sum += (int(rgb[i]) + int(rgb[i+1]) + int(rgb[i+2])) / 3
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return float64(sum) / float64(n)
}

// faceGates bundles the numeric floors, so adding one does not touch every
// call site with another positional argument.
// backfillKeepsFace reports whether a face the person gate threw out is still
// worth keeping as a candidate.
//
// A backfill reads old recordings. There the person detector often logs a
// single box — the person by the door — and misses whoever else is in the
// room, so every other face looks like it belongs to nobody and the rescan
// returns nothing at all. That is what made "scan the old events" look broken.
// Only faces that are clearly faces survive this relaxation: high detector
// score and big enough to recognise. The live path keeps the strict gate, so a
// photo on the wall still cannot walk into the library on its own.
func backfillKeepsFace(c face.Candidate, why string, g faceGates) bool {
	if why != "no_person" {
		return false
	}
	side := math.Min(c.Face.Box.W, c.Face.Box.H)
	return c.Face.Score >= 0.8 && (g.minRecog <= 0 || side >= g.minRecog)
}

type faceGates struct {
	minSide       float64
	minQuality    float64
	minFrontal    float64
	minRecog      float64
	requirePerson bool
	personOverlap float64
}

// keepFace is the single gate the re-scan path uses. It keeps the person gate
// on: a crop the live pipeline would have thrown away must not sneak into the
// library through a rescan.
func keepFace(c face.Candidate, persons []face.Box, f decode.Frame, minSide float64) bool {
	why, _ := rejectReason(c, persons, f, faceGates{minSide: minSide, requirePerson: true, personOverlap: 0.3})
	return why == ""
}

// rejectReason names the gate that dropped a candidate, or "" when it passes.
// Without it "no faces" is indistinguishable from "a face was there and got
// thrown away", which is exactly the question this pipeline kept raising.
func rejectReason(c face.Candidate, persons []face.Box, f decode.Frame, g faceGates) (string, face.Quality) {
	q := face.Score(f.RGB, f.W, f.H, c.Face)
	if c.Face.Score < candidateMinScore {
		return "low_score", q
	}
	if !goodCandidate(c, f.W, f.H, g.minSide) {
		return "too_small", q
	}
	// The person gate only speaks when the detector actually saw somebody in
	// this frame. An empty person list means "no opinion", not "not a person":
	// the detector runs on a downscaled frame and misses people at the far end
	// of a room, while the face detector is looking at a 2560 px original.
	if g.requirePerson && len(persons) > 0 && !faceNearPerson(c.Face.Box, persons, f.W, g.personOverlap) {
		return "no_person", q
	}
	if q.Brightness < faceMinLuma {
		return "too_dark", q
	}
	if g.minFrontal > 0 && q.Frontality < g.minFrontal {
		return "side_face", q
	}
	if g.minQuality > 0 && q.Score < g.minQuality {
		return "low_quality", q
	}
	return "", q
}

// faceQualityMin is the sharpness/frontality floor. Zero means "accept every
// crop that passed the size and person gates", which is the old behaviour.
func (r *Runtime) faceQualityMin() float64 {
	return r.cfg.Face.QualityMin
}

// faceFrontalMin rejects profiles: a side view aligns to the template badly, and
// the vector it produces is closer to a stranger than to the same person.
func (r *Runtime) faceFrontalMin() float64 {
	return r.cfg.Face.FrontalityMin
}

// faceGatesFor reads the three floors in one place.
func (r *Runtime) faceGatesFor() faceGates {
	return faceGates{
		minSide:       r.faceMinSide(),
		minQuality:    r.faceQualityMin(),
		minFrontal:    r.faceFrontalMin(),
		minRecog:      r.cfg.Face.RecogMinPx,
		requirePerson: r.cfg.Face.RequirePerson,
		personOverlap: r.cfg.Face.PersonOverlap,
	}
}

// faceMinSide is the smallest face worth keeping: the configured minimum, but
// never below the hard floor. A 24 px face is already a stretch for a 112 px
// recogniser; the default config asks for 40.
func (r *Runtime) faceMinSide() float64 {
	side := float64(r.cfg.Face.MinFacePx)
	if side < candidateMinSidePx {
		return candidateMinSidePx
	}
	return side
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

// setFaceStatus records the outcome of the face pass on the event. Failures are
// not worth an error: the event is already stored, and the operator sees the
// empty status as "no idea" rather than a lie.
func (r *Runtime) setFaceStatus(eventID int64, status string) {
	if eventID <= 0 || status == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := r.st.SetEventFaceStatus(ctx, eventID, status); err != nil {
		r.log.Debug("face: status write failed", "event", eventID, "err", err)
	}
}

func (r *Runtime) saveFaceThumb(eventID int64, idx int, f decode.Frame, fc face.Face) string {
	return r.saveFaceThumbGen(eventID, idx, "", f, fc)
}

// saveFaceThumbGen is saveFaceThumb with a generation suffix. A rescan writes
// to a new file name instead of deleting the old crops first: the unique
// (event, thumb_path) index then cannot swallow the new row, and a failed
// insert leaves the previous crop in place instead of emptying the event.
func (r *Runtime) saveFaceThumbGen(eventID int64, idx int, gen string, f decode.Frame, fc face.Face) string {
	// Save the aligned 112x112 crop, not the raw detector box: the picker is
	// where the operator decides who this is, and it should show the same pixels
	// the recogniser was fed. A box that is half hair reads as a stranger to a
	// human too, which is how good samples used to get skipped.
	crop, err := face.Align(f.RGB, f.W, f.H, fc)
	w, h := 112, 112
	if err != nil || crop == nil {
		crop, w, h = face.CropRGB(f.RGB, f.W, f.H, fc.Box)
	}
	if crop == nil {
		return ""
	}
	dir := filepath.Join(r.cfg.DataDir, "faces")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	img := face.ToRGBA(crop, w, h)
	name := fmt.Sprintf("e%d-%d.jpg", eventID, idx)
	if gen != "" {
		name = fmt.Sprintf("e%d-%d-%s.jpg", eventID, idx, gen)
	}
	path := filepath.Join(dir, name)
	// Write through a temporary file and rename: the database row is inserted
	// right after this returns, and a crash halfway through a plain os.Create
	// would leave a truncated JPEG at a path the row points to. Rename is atomic
	// within a directory, so a referenced file is always a complete one.
	tmp := path + ".tmp"
	fh, err := os.Create(tmp)
	if err != nil {
		return ""
	}
	if err := jpeg.Encode(fh, img, &jpeg.Options{Quality: 88}); err != nil {
		fh.Close()
		os.Remove(tmp)
		return ""
	}
	if err := fh.Close(); err != nil {
		os.Remove(tmp)
		return ""
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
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
	cands, canvas, cw, ch, err := detectInCropCanvas(eng, rgb, w, h)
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
	if p := r.saveFaceThumb(personID, int(time.Now().UnixNano()%100000), decode.Frame{RGB: canvas, W: cw, H: ch}, best.Face); p != "" {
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
	cands, _, cw, ch, err := detectInCropCanvas(eng, rgb, w, h)
	if err != nil {
		return nil, err
	}
	// A padded or upscaled canvas moves the boxes; report them in the uploaded
	// image's coordinates so the person check and the UI both make sense.
	if cw != w || ch != h {
		sx, sy := float64(w)/float64(cw), float64(h)/float64(ch)
		for i := range cands {
			b := &cands[i].Face.Box
			b.X, b.Y, b.W, b.H = b.X*sx, b.Y*sy, b.W*sx, b.H*sy
			for j := range cands[i].Face.Landmarks {
				cands[i].Face.Landmarks[j][0] *= sx
				cands[i].Face.Landmarks[j][1] *= sy
			}
		}
	}
	known, err := r.st.KnownFaces(ctx, eng.ModelName())
	if err != nil {
		return nil, err
	}
	// Run the same object detector the live pipeline uses, so the probe can say
	// whether a detected face would actually be kept as a candidate. Without
	// this the test card happily reports the wall clock as a face.
	var persons []face.Box
	if r.aiDet != nil {
		if dets, derr := detectFrame(r.aiDet, rgb, w, h); derr == nil {
			persons = personPixels(dets, decode.Frame{RGB: rgb, W: w, H: h})
		}
	}
	frame := decode.Frame{RGB: rgb, W: w, H: h}
	out := make([]FaceProbe, 0, len(cands))
	for _, c := range cands {
		m, ok := face.MatchBest(c.Vec, known, r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin)
		why, q := rejectReason(c, persons, frame, r.faceGatesFor())
		out = append(out, FaceProbe{
			Score:    round3(c.Face.Score),
			Quality:  round3(q.Score),
			Box:      c.Face.Box,
			Name:     m.Name,
			PersonID: m.PersonID,
			Match:    round3(m.Score),
			Matched:  ok,
			Rejected: why,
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
	// The event row stores detections in the pixel space of the thumbnail it
	// was cut from. Native sampling hands back a bigger frame, so the boxes
	// have to be normalised first or the person gate compares two different
	// coordinate systems and rejects every real face.
	dets = normalizeDets(dets, w, h)
	// The recording still holds the 2560x1440 stream, and this is the whole
	// point of a backfill: in the stored thumbnail the same face measures 31 px
	// and fails the size gate, while the segment has it at 62 px. Only when the
	// segment is already gone do we fall back to the thumbnail.
	start := time.UnixMilli(ev.StartMS)
	end := time.UnixMilli(ev.EndMS)
	if ev.EndMS <= ev.StartMS {
		end = start.Add(time.Second)
	}
	cands, src, sampled, _ := r.nativeCandidatesWindow(ctx, eng, ev.LensID, start, end)
	if sampled == 0 || len(cands) == 0 {
		r.log.Debug("face: rescan fell back to the thumbnail", "event", eventID, "sampled", sampled)
		cands, src = r.detectFaces(eng, fr, dets), fr
	}
	if len(cands) == 0 {
		return 0, nil
	}
	known, err := r.st.KnownFaces(ctx, eng.ModelName())
	if err != nil {
		return 0, err
	}
	stored := 0
	rows := make([]store.EventFace, 0, len(cands))
	persons := personPixels(dets, src)
	// Crops from the thumbnail era would sit next to the new ones and the picker
	// would offer the same blurry face twice. They are dropped after the new
	// rows are stored: deleting first meant a failed insert left the event with
	// no crop at all. Rows an operator already named are left alone either way.
	gen := strconv.FormatInt(time.Now().UnixMilli(), 36)
	var newPaths []string
	for i, c := range cands {
		why, q := rejectReason(c, persons, src, r.faceGatesFor())
		if why != "" && !backfillKeepsFace(c, why, r.faceGatesFor()) {
			r.log.Info("face: scan rejected", "event", eventID, "why", why,
				"score", round3(c.Face.Score), "quality", round3(q.Score),
				"side", math.Round(math.Min(c.Face.Box.W, c.Face.Box.H)))
			continue
		}
		if why != "" {
			r.log.Info("face: backfill kept a face the person gate dropped", "event", eventID,
				"why", why, "score", round3(c.Face.Score), "side",
				math.Round(math.Min(c.Face.Box.W, c.Face.Box.H)))
		}
		// Offset the crop index so a re-scan never overwrites the crops the
		// live pipeline wrote for the same event.
		thumb := r.saveFaceThumbGen(eventID, 100+i, gen, src, c.Face)
		if thumb == "" {
			r.log.Debug("face: scan cannot write the crop", "event", eventID, "idx", 100+i)
			continue
		}
		m, ok := face.MatchBest(c.Vec, known, r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin)
		cand := store.FaceCandidate{
			EventID: eventID, LensID: ev.LensID, ThumbPath: thumb,
			Vec: face.EncodeVec(c.Vec), Score: round3(c.Face.Score), Quality: round3(q.Score),
			State:     m.State(r.cfg.Face.MatchThreshold, r.cfg.Face.MatchMargin),
			CreatedAt: ev.StartMS,
		}
		if ok && (!q.Night || r.cfg.Face.NightEnroll) {
			cand.PersonID = m.PersonID
			cand.Name = m.Name
		} else if q.Night && !r.cfg.Face.NightEnroll {
			cand.State = face.StateUnknown
		}
		merged, id, err := r.storeCandidateID(ctx, cand, c.Vec, start)
		if err != nil {
			r.log.Debug("face: scan store failed", "event", eventID, "err", err)
			continue
		}
		if merged {
			stored++
		} else if id > 0 {
			stored++
			newPaths = append(newPaths, thumb)
		}
		if ok && (!q.Night || r.cfg.Face.NightEnroll) {
			rows = append(rows, store.EventFace{EventID: eventID, PersonID: m.PersonID, Name: m.Name, Score: round3(m.Score)})
		}
	}
	if len(newPaths) > 0 {
		if n, err := r.st.DeleteFaceCandidatesForEventExcept(ctx, eventID, backfillKeepQuality, newPaths); err == nil && n > 0 {
			r.log.Info("face: replacing weak crops", "event", eventID, "dropped", n)
		}
	}
	if len(rows) > 0 {
		// A rescan is what makes enrolment retroactive: the operator names a
		// candidate, then every event with that face gets the name.
		if err := r.replaceFacesKeepingNames(ctx, eventID, rows); err != nil {
			r.log.Debug("face: scan label failed", "event", eventID, "err", err)
		}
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
	Quality  float64  `json:"quality"`
	Box      face.Box `json:"box"`
	Name     string   `json:"name,omitempty"`
	PersonID int64    `json:"person_id,omitempty"`
	Match    float64  `json:"match"`
	Matched  bool     `json:"matched"`
	// Rejected names the gate that would drop this face before it could become
	// a candidate (low_score/too_small/no_person/too_dark); empty means it would
	// be kept. The probe reports detections, so the UI must say which ones the
	// pipeline would throw away.
	Rejected string `json:"rejected,omitempty"`
}

// FaceStatus reports why recognition is or is not running.
type FaceStatus struct {
	Enabled   bool    `json:"enabled"`
	Ready     bool    `json:"ready"`
	DetModel  bool    `json:"det_model"`
	RecModel  bool    `json:"rec_model"`
	Persons   int     `json:"persons"`
	Faces     int     `json:"faces"`
	Threshold float64 `json:"match_threshold"`
	Margin    float64 `json:"match_margin"`
	// Counters answers "why so few faces": how many person events were looked
	// at, how many native frames came out, how many faces the detector found and
	// which gate dropped the rest.
	Counters map[string]int64 `json:"counters,omitempty"`
	// Verdicts counts the face_status written on each event over the last day:
	// named, unknown, small, night, no_face, rejected:<why>. This is the number
	// to watch when the question is "is recognition getting better".
	Verdicts map[string]int `json:"verdicts_24h,omitempty"`
	// Detector, Model and Dim report what is actually loaded, not what the
	// config asked for: "auto" follows the model file.
	Detector string `json:"detector,omitempty"`
	Model    string `json:"model,omitempty"`
	Dim      int    `json:"dim,omitempty"`
	// FacesStale counts enrolled vectors that came from another recognizer. They
	// can never match the current model, so the count is the "press rebuild"
	// hint rather than a detail.
	FacesStale int    `json:"faces_stale,omitempty"`
	Error      string `json:"error,omitempty"`
	// Queue is the backfill queue as it stands: how much is waiting, how much is
	// blocked on the environment, and why the failed rows failed. Without it the
	// panel could show "scanned N" but never "N is stuck and here is why".
	Queue *store.FaceScanQueueStats `json:"queue,omitempty"`
	// Worker says whether the background consumer is running, paused or last
	// failed: the answer to "does this keep going when I close the tab".
	Worker *FaceWorkerStatus `json:"worker,omitempty"`
	// ModelFP is the content hash of the recognizer file that is loaded. The
	// name is not an identity: two files called sface-128 produce different
	// spaces, and vectors from one cannot be compared with the other.
	ModelFP      string `json:"model_fp,omitempty"`
	ModelFPShort string `json:"model_fp_short,omitempty"`
	ModelFPState string `json:"model_fp_state,omitempty"`
	// FacesQuarantined counts vectors that carry another file's identity. They
	// are kept (person, thumbnail, label intact) but excluded from matching
	// until the operator rebuilds them.
	FacesQuarantined int `json:"faces_quarantined,omitempty"`
	// FacesLegacy counts vectors with no recorded identity. They keep matching
	// while the model is in the legacy state and become verified once an
	// administrator confirms the file.
	FacesLegacy int `json:"faces_legacy,omitempty"`
	// ModelAction is set when the operator has something to do about the
	// identity: "confirm_identity" means legacy vectors are waiting.
	ModelAction string `json:"model_action,omitempty"`
	// DetectorFP identifies the detector file the same way.
	DetectorFP string `json:"detector_fp,omitempty"`
}

// FaceStatus gathers the state shown in the settings page.
func (r *Runtime) FaceStatus(ctx context.Context) FaceStatus {
	st := FaceStatus{
		Enabled:   r.cfg.Face.Enabled,
		DetModel:  fileExists(r.cfg.Face.ModelPath),
		RecModel:  fileExists(r.cfg.Face.RecModelPath),
		Threshold: r.cfg.Face.MatchThreshold,
		Margin:    r.cfg.Face.MatchMargin,
		Counters:  r.faceStat.snapshot(),
	}
	// The queue and the consumer are reported even when recognition is off: "the
	// worker is idle because the feature is disabled" is a different answer from
	// "the worker is not running".
	st.Queue = r.scanQueueSnapshot(ctx)
	worker := r.FaceWorkerStatus()
	st.Worker = &worker
	if m, err := r.st.CountEventFaceStatus(ctx, time.Now().Add(-24*time.Hour).UnixMilli()); err == nil {
		st.Verdicts = m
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
	} else {
		st.Detector = eng.DetectorName()
		st.Model = eng.ModelName()
		st.Dim = eng.Dim()
		// The identity, not the name: a same-named file with different content
		// is the case this whole field exists for.
		id := eng.RecognizerIdentity()
		st.ModelFP = id.SHA256
		st.ModelFPShort = id.Short
		st.DetectorFP = eng.DetectorIdentity().Short
		if n, err := r.st.CountFacesWithOtherModel(ctx, st.Model, id.SHA256); err == nil {
			st.FacesStale = n
		}
		if state, ok, err := r.st.GetFaceModelState(ctx, st.Model); err == nil {
			if !ok {
				st.ModelFPState = store.FaceModelUnknown
			} else {
				st.ModelFPState = state.State
			}
		}
		if _, _, quarantined, err := r.st.FaceModelSplit(ctx, st.Model, id.SHA256); err == nil {
			st.FacesQuarantined = quarantined
		}
		if n, err := r.st.CountLegacyFaces(ctx, st.Model); err == nil {
			st.FacesLegacy = n
		}
		if st.ModelFPState == store.FaceModelLegacy {
			st.ModelAction = "confirm_identity"
		}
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

// replaceFacesKeepingNames writes the face rows of one event, but never throws
// away a name it already has. Recognition runs again whenever the event is
// extended, and a later frame can miss the face (turned away, in shadow) - the
// operator should not see the name blink out because of one bad frame.
func (r *Runtime) replaceFacesKeepingNames(ctx context.Context, eventID int64, rows []store.EventFace) error {
	named := false
	for _, row := range rows {
		if row.Name != "" {
			named = true
			break
		}
	}
	if !named {
		old, err := r.st.EventFacesFor(ctx, []int64{eventID})
		if err != nil {
			return err
		}
		for _, f := range old[eventID] {
			if f.Name != "" {
				return nil
			}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	return r.st.ReplaceEventFaces(ctx, eventID, rows)
}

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
