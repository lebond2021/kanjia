package runtime

import (
	"context"
	"os"
	"time"

	"kanjia/internal/face"
)

// RebuildReport is the result of re-embedding enrolled faces with the current
// recognizer.
type RebuildReport struct {
	Model   string `json:"model"`
	Scanned int    `json:"scanned"`
	Updated int    `json:"updated"`
	Failed  int    `json:"failed"`
	NoThumb int    `json:"no_thumb"`
	AtMS    int64  `json:"at"`
}

// RebuildFaces re-embeds every enrolled face that was produced by a different
// recognizer than the one now configured.
//
// A stored vector cannot be converted: SFace gives 128 numbers, ArcFace gives
// 512, and they live in unrelated spaces. What survives a model swap is the
// crop on disk, so the rebuild re-detects the face inside that crop (which
// supplies fresh landmarks), aligns it and embeds it again. Crops that no
// longer contain a detectable face are reported instead of being deleted: the
// operator can then decide to re-enroll that person from a photo.
func (r *Runtime) RebuildFaces(ctx context.Context) (RebuildReport, error) {
	eng, err := r.faceEngine()
	if err != nil {
		return RebuildReport{}, err
	}
	model := eng.ModelName()
	fp := eng.RecognizerIdentity().SHA256
	rep := RebuildReport{Model: model, AtMS: time.Now().UnixMilli()}
	// The fingerprint matters as much as the name: a same-named file with
	// different content quarantines every vector it did not make, and a rebuild
	// that only looked at names would never select them.
	stale, err := r.st.FacesWithOtherModel(ctx, model, fp)
	if err != nil {
		return rep, err
	}
	rep.Scanned = len(stale)
	for _, f := range stale {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if f.ThumbPath == "" {
			rep.NoThumb++
			continue
		}
		data, err := os.ReadFile(f.ThumbPath)
		if err != nil {
			rep.NoThumb++
			continue
		}
		rgb, w, h, err := decodeImageRGB(data)
		if err != nil {
			rep.Failed++
			continue
		}
		cands, err := detectInCrop(eng, rgb, w, h)
		if err != nil || len(cands) == 0 {
			rep.Failed++
			continue
		}
		best := cands[0]
		for _, c := range cands {
			if c.Face.Score > best.Face.Score {
				best = c
			}
		}
		if err := r.st.UpdateFaceVec(ctx, f.ID, best.Vec); err != nil {
			rep.Failed++
			continue
		}
		rep.Updated++
	}
	r.log.Info("face rebuild: done", "model", rep.Model, "scanned", rep.Scanned,
		"updated", rep.Updated, "failed", rep.Failed, "no_thumb", rep.NoThumb)
	return rep, nil
}

// detectInCrop finds the face inside a stored crop.
//
// The crop was cut around a face, so the head often touches all four borders.
// SCRFD looks for a face inside a scene and can miss that. Retrying on a padded
// canvas gives the detector the margin it expects, and upscaling helps the very
// small crops (a 40 px face is 3 px per feature at 112 px output).
func detectInCrop(eng *face.Engine, rgb []byte, w, h int) ([]face.Candidate, error) {
	cands, _, _, _, err := detectInCropCanvas(eng, rgb, w, h)
	return cands, err
}

// detectInCropCanvas is detectInCrop that also returns the image the boxes
// refer to. Padding and upscaling move the coordinates, so a caller that crops
// a thumbnail out of the result must use this canvas, not the original buffer.
func detectInCropCanvas(eng *face.Engine, rgb []byte, w, h int) ([]face.Candidate, []byte, int, int, error) {
	cands, err := eng.DetectAndEmbed(rgb, w, h)
	if err == nil && len(cands) > 0 {
		return cands, rgb, w, h, nil
	}
	for _, frac := range []float64{0.35, 0.9} {
		prgb, pw, ph := face.PadRGB(rgb, w, h, frac)
		got, perr := eng.DetectAndEmbed(prgb, pw, ph)
		if perr == nil && len(got) > 0 {
			return got, prgb, pw, ph, nil
		}
		if err == nil {
			err = perr
		}
	}
	if h < 160 && w < 160 {
		prgb, pw, ph := face.PadRGB(rgb, w, h, 1.0)
		big := face.ResizeRGB(prgb, pw, ph, pw*2, ph*2)
		got, perr := eng.DetectAndEmbed(big, pw*2, ph*2)
		if perr == nil && len(got) > 0 {
			return got, big, pw * 2, ph * 2, nil
		}
		if err == nil {
			err = perr
		}
	}
	return nil, rgb, w, h, err
}
