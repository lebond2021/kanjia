package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/decode"
	"kanjia/internal/face"
)

// maxNativeFrame caps the JPEG we are willing to buffer. A 2560x1440 frame of
// this scene is 200-400 KB; anything past this is ffmpeg writing something we
// did not ask for, and the frame is dropped rather than growing the heap.
const maxNativeFrame = 12 << 20

// errSegmentOpen marks the one failure that looks like corruption but is not:
// an MP4 whose moov atom has not been written yet, because the recorder is still
// appending to it. ffmpeg reports "moov atom not found" for both, so the file's
// modification time is what tells them apart — a file still being written was
// touched seconds ago, a broken file from last week was not.
var errSegmentOpen = errors.New("segment still open")

// openSegmentWindow is how recently a file must have been written to count as
// still open. It is deliberately shorter than the queue lease: if the recorder
// died mid-segment the file stops changing, and after this window the same error
// is treated as real corruption instead of waiting forever.
const openSegmentWindow = 5 * time.Minute

// fileLooksOpen reports whether path was modified recently enough that the
// recorder may still be writing to it.
func fileLooksOpen(path string, now time.Time) bool {
	fi, err := os.Stat(path)
	if err != nil {
		return false
	}
	return now.Sub(fi.ModTime()) < openSegmentWindow
}

// detectCandidates prefers the full-resolution frame taken out of the segment,
// and falls back to the decoded frame when that is unavailable: native
// disabled, the segment rotated away, or ffmpeg could not seek.
func (r *Runtime) detectCandidates(ctx context.Context, eng *face.Engine, lens string, f decode.Frame, dets []ai.Detection) ([]face.Candidate, decode.Frame) {
	if r.cfg.Face.Native && !r.stopping.Load() {
		if cands, src, ok := r.nativeCandidates(ctx, eng, lens, f.At); ok && len(cands) > 0 {
			return cands, src
		}
		// Native found no whole-frame face, but the pixels are still worth
		// taking for the regions the person detector did find: upscaling a
		// 60 px person out of the 960 px frame invents detail, the segment
		// holds the real thing.
		if cands, src, ok := r.nativeRegionCandidates(eng, lens, f, dets); ok && len(cands) > 0 {
			return cands, src
		}
	}
	return r.detectFaces(eng, f, dets), f
}

// nativeRegionCandidates re-runs detection on a full-resolution frame, once for
// the whole picture and once per person box. The result comes back in segment
// coordinates, so everything downstream (crop, align, thumbnail) is cut from
// real pixels instead of an upscaled 960 px frame.
func (r *Runtime) nativeRegionCandidates(eng *face.Engine, lens string, f decode.Frame, dets []ai.Detection) ([]face.Candidate, decode.Frame, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	rgb, w, h, err := r.nativeFrame(ctx, lens, f.At)
	if err != nil || rgb == nil || w < 64 || h < 64 {
		return nil, decode.Frame{}, false
	}
	src := decode.Frame{RGB: rgb, W: w, H: h, At: f.At}
	var out []face.Candidate
	if got, err := eng.DetectAndEmbed(rgb, w, h); err == nil {
		out = append(out, got...)
	} else {
		r.log.Debug("face: native frame detect failed", "err", err)
	}
	sx := float64(w) / float64(f.W)
	sy := float64(h) / float64(f.H)
	for _, reg := range personRegions(dets, f.W, f.H) {
		box := clampBox(face.Box{X: reg.X * sx, Y: reg.Y * sy, W: reg.W * sx, H: reg.H * sy}, w, h)
		if box.W < 32 || box.H < 32 {
			continue
		}
		crop, cw, ch := face.CropRGB(rgb, w, h, box)
		if crop == nil || cw < 32 || ch < 32 {
			continue
		}
		scale := 1.0
		if short := math.Min(float64(cw), float64(ch)); short < 320 {
			scale = math.Min(4, 320/short)
		}
		nw, nh := int(float64(cw)*scale), int(float64(ch)*scale)
		if up := face.ResizeRGB(crop, cw, ch, nw, nh); up != nil {
			crop, cw, ch = up, nw, nh
		} else {
			scale = 1
		}
		got, err := eng.DetectAndEmbed(crop, cw, ch)
		if err != nil {
			r.log.Debug("face: native region detect failed", "err", err)
			continue
		}
		for _, c := range got {
			c.Face = mapFace(c.Face, box.X, box.Y, scale)
			out = append(out, c)
		}
	}
	return out, src, len(out) > 0
}

// mapFace lifts a face measured inside a crop back into the full frame: shift by
// where the crop started, divide by the upscale factor.
func mapFace(f face.Face, dx, dy, scale float64) face.Face {
	if scale <= 0 {
		scale = 1
	}
	f.Box = face.Box{
		X: dx + f.Box.X/scale,
		Y: dy + f.Box.Y/scale,
		W: f.Box.W / scale,
		H: f.Box.H / scale,
	}
	for i := range f.Landmarks {
		f.Landmarks[i][0] = dx + f.Landmarks[i][0]/scale
		f.Landmarks[i][1] = dy + f.Landmarks[i][1]/scale
	}
	return f
}

// clampBox keeps a crop inside the frame; CropRGB clamps silently, and a silent
// clamp would shift every coordinate we map back.
func clampBox(b face.Box, w, h int) face.Box {
	if b.X < 0 {
		b.W += b.X
		b.X = 0
	}
	if b.Y < 0 {
		b.H += b.Y
		b.Y = 0
	}
	if b.X+b.W > float64(w) {
		b.W = float64(w) - b.X
	}
	if b.Y+b.H > float64(h) {
		b.H = float64(h) - b.Y
	}
	return b
}

// nativeCandidates samples a few frames before the live event moment and keeps
// the best one. Each sample costs an ffmpeg seek (~200-400 ms), so it stops as
// soon as it has a face large enough to recognise; faces in this scene arrive
// within a second of the motion trigger.
func (r *Runtime) nativeCandidates(ctx context.Context, eng *face.Engine, lens string, at time.Time) ([]face.Candidate, decode.Frame, bool) {
	n := r.sampleCount()
	times := make([]time.Time, 0, n)
	for i := 0; i < n; i++ {
		times = append(times, at.Add(-time.Duration(i)*800*time.Millisecond))
	}
	cands, frame, _, _ := r.sampleFrames(ctx, eng, lens, times)
	return cands, frame, len(cands) > 0
}

// nativeCandidatesWindow samples across a whole recorded event. The re-scan
// knows when the event started and ended, so it can look at the moment the
// person actually walked into frame instead of guessing from the start.
//
// The error is what tells the caller why nothing was sampled: "the recording is
// gone" is a verdict, "ffmpeg timed out" is a retry. Swallowing it here is how
// the old pass turned a temporary failure into a permanent skip.
func (r *Runtime) nativeCandidatesWindow(ctx context.Context, eng *face.Engine, lens string, start, end time.Time) ([]face.Candidate, decode.Frame, int, error) {
	return r.sampleFrames(ctx, eng, lens, windowTimes(start, end, r.sampleCount()))
}

// windowTimes spreads n samples over an event. Midpoints of n equal slices mean
// n=1 lands in the middle of the event, which is where a person is most likely
// to be fully in frame. Events longer than 12 s are clipped: after that the
// recording has moved on and the seek costs more than the extra sample buys.
func windowTimes(start, end time.Time, n int) []time.Time {
	if n < 1 {
		n = 1
	}
	span := end.Sub(start)
	if span < 900*time.Millisecond {
		span = 900 * time.Millisecond
	}
	if span > 12*time.Second {
		span = 12 * time.Second
	}
	out := make([]time.Time, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, start.Add(span*time.Duration(2*i+1)/time.Duration(2*n)))
	}
	return out
}

func (r *Runtime) sampleCount() int {
	n := r.cfg.Face.SampleFrames
	if n < 1 {
		n = 1
	}
	if n > 5 {
		n = 5
	}
	return n
}

// sampleFrames pulls one native frame per timestamp and merges what it sees.
//
// Every decoded frame is kept for the vote: the same face across three frames
// averages into one steadier vector, and a face that only one frame caught
// still survives as its own track. The best frame is remembered separately
// because thumbnails are cut from real pixels, not from an average.
//
// The returned error is the last per-frame failure and is only set when no
// frame was decoded at all. The caller needs it: "no segment covers this
// moment" means the event can never be scanned, while a timeout means it should
// be tried again.
func (r *Runtime) sampleFrames(ctx context.Context, eng *face.Engine, lens string, times []time.Time) ([]face.Candidate, decode.Frame, int, error) {
	var perFrame [][]face.Candidate
	var best []face.Candidate
	var bestFrame decode.Frame
	sampled := 0
	var lastErr error
	for _, t := range times {
		if err := ctx.Err(); err != nil {
			lastErr = err
			break
		}
		fctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		rgb, w, h, err := r.nativeFrame(fctx, lens, t)
		cancel()
		if err != nil {
			lastErr = err
			r.faceStat.add("native_fail")
			r.log.Debug("face: native frame failed", "lens", lens, "at", t.Format("15:04:05"), "err", err)
			continue
		}
		r.faceStat.add("native_ok")
		sampled++
		got, err := eng.DetectTiledAndEmbed(rgb, w, h, r.cfg.Face.Tile)
		if err != nil {
			r.faceStat.add("tile_fail")
			r.log.Debug("face: tiled detect failed", "lens", lens, "err", err)
			continue
		}
		r.faceStat.addN("detections", int64(len(got)))
		perFrame = append(perFrame, got)
		if betterCandidates(got, best) {
			best, bestFrame = got, decode.Frame{RGB: rgb, W: w, H: h, At: t}
		}
		if biggestSide(best) >= 96 {
			break
		}
	}
	if len(perFrame) == 0 {
		return nil, bestFrame, sampled, lastErr
	}
	merged := face.TrackCandidates(perFrame, 0.3)
	r.faceStat.addN("tracks", int64(len(merged)))
	if len(perFrame) > 1 {
		r.faceStat.add("multi_frame")
	}
	return merged, bestFrame, sampled, nil
}

// betterCandidates prefers more faces, then a larger face. One big face beats
// two smudges: the recognizer needs 112 px of aligned pixels to say anything.
func betterCandidates(a, b []face.Candidate) bool {
	if len(a) != len(b) {
		return len(a) > len(b)
	}
	return biggestSide(a) > biggestSide(b)
}

func biggestSide(cands []face.Candidate) float64 {
	best := 0.0
	for _, c := range cands {
		if s := math.Min(c.Face.Box.W, c.Face.Box.H); s > best {
			best = s
		}
	}
	return best
}

// nativeFrame pulls one frame at (or just before) the given moment out of the
// segment that covers it, at the resolution the camera sent.
//
// Face work needs this because the pipeline decodes every stream into a 960 px
// square: a person standing in the room is 59 px tall there, which makes the
// face eight pixels. The same person is 157 px tall in the 2560x1440 segment,
// so the pixels exist — they are simply not in the frame the detector sees.
//
// The segment a lens is still writing can be read: segments are fragmented MP4
// (ftyp+moov, then one moof+mdat per frame), which is what makes the file
// playable while it grows. Extraction costs one ffmpeg seek (~200-400 ms) and
// runs only on person events, rate-limited by the face cooldown.
func (r *Runtime) nativeFrame(ctx context.Context, lens string, at time.Time) ([]byte, int, int, error) {
	path, startMS, err := r.segmentFor(ctx, lens, at)
	if err != nil {
		return nil, 0, 0, err
	}
	offset := float64(at.UnixMilli()-startMS) / 1000
	if offset < 0 {
		offset = 0
	}
	// A hair before the event: the event row starts 1.5 s in the past and the
	// segment may not have that much yet.
	if offset > 0.2 {
		offset -= 0.2
	}
	return r.frameAt(ctx, path, offset)
}

// segmentFor resolves which file holds the moment. The open segment wins when
// the moment is inside it; otherwise the index knows which segment covered it,
// and a freshly rotated segment is still on disk even before it is indexed.
func (r *Runtime) segmentFor(ctx context.Context, lens string, at time.Time) (string, int64, error) {
	if r.rec != nil {
		if path, startMS, ok := r.rec.OpenSegment(lens); ok {
			// 2 s of slack: the segment start is the first keyframe, and an
			// event a moment earlier belongs to the previous file.
			if at.UnixMilli() >= startMS-2000 {
				return path, startMS, nil
			}
		}
	}
	from := at.Add(-15 * time.Minute).UnixMilli()
	to := at.Add(time.Minute).UnixMilli()
	segs, err := r.st.SegmentsBetween(ctx, from, to)
	if err != nil {
		return "", 0, fmt.Errorf("segment lookup: %w", err)
	}
	best := -1
	for i, s := range segs {
		if s.LensID != lens || s.Path == "" {
			continue
		}
		if s.StartMS <= at.UnixMilli() && at.UnixMilli() <= s.EndMS+5000 {
			return s.Path, s.StartMS, nil
		}
		if s.StartMS <= at.UnixMilli() && (best < 0 || s.StartMS > segs[best].StartMS) {
			best = i
		}
	}
	if best >= 0 {
		return segs[best].Path, segs[best].StartMS, nil
	}
	return "", 0, fmt.Errorf("no segment covers %s", at.Format("15:04:05"))
}

// frameAt runs ffmpeg over one file and returns the first frame as RGB.
func (r *Runtime) frameAt(ctx context.Context, path string, offset float64) ([]byte, int, int, error) {
	cmd := exec.CommandContext(ctx, r.cfg.FFmpegPath(),
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-ss", fmt.Sprintf("%.2f", math.Max(0, offset)),
		"-i", path,
		"-frames:v", "1",
		"-f", "image2pipe", "-vcodec", "mjpeg", "-",
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, 0, err
	}
	if err := cmd.Start(); err != nil {
		return nil, 0, 0, err
	}
	data, readErr := io.ReadAll(io.LimitReader(out, maxNativeFrame))
	waitErr := cmd.Wait()
	if waitErr != nil {
		line := firstLine(stderr.String())
		// The same stderr line means two different things depending on the file:
		// "moov atom not found" on a segment the recorder is still appending to is
		// a segment that is not committed yet, on a week-old file it is damage.
		if strings.Contains(line, "moov atom not found") && fileLooksOpen(path, time.Now()) {
			return nil, 0, 0, fmt.Errorf("ffmpeg frame: %w: %s", errSegmentOpen, line)
		}
		return nil, 0, 0, fmt.Errorf("ffmpeg frame: %w: %s", waitErr, line)
	}
	if readErr != nil {
		return nil, 0, 0, readErr
	}
	if len(data) < 512 {
		return nil, 0, 0, fmt.Errorf("ffmpeg frame: no picture at %.2fs", offset)
	}
	return decodeImageRGB(data)
}

func firstLine(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			return s[:i]
		}
	}
	return s
}
