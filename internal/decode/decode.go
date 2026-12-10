// Package decode turns a live HEVC/H.264 Annex-B stream into small RGB frames.
// A single ffmpeg process per lens serves both motion detection (which
// downsamples to grayscale in Go) and the ONNX detector, so a dual-lens camera
// only pays for one decoder per stream.
package decode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"kanjia/internal/media"
)

// Frame is one decoded RGB image in the extractor's output size.
type Frame struct {
	RGB []byte
	W   int
	H   int
	At  time.Time
}

// Options configures an Extractor.
type Options struct {
	FFmpeg  string
	Width   int    // output width, default 640
	Height  int    // output height, default 640
	FPS     int    // output rate, default 2
	PixFmt  string // ffmpeg pixel format, default rgb24
	HWAccel bool   // try VAAPI first
	Device  string // VAAPI device, default /dev/dri/renderD128
	Logger  *slog.Logger
}

func (o *Options) fill() {
	if o.FFmpeg == "" {
		o.FFmpeg = "ffmpeg"
	}
	if o.Width <= 0 {
		o.Width = 640
	}
	if o.Height <= 0 {
		o.Height = 640
	}
	if o.FPS <= 0 {
		o.FPS = 2
	}
	if o.PixFmt == "" {
		o.PixFmt = "rgb24"
	}
	if o.Device == "" {
		o.Device = "/dev/dri/renderD128"
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
}

// Extractor runs ffmpeg and exposes decoded frames.
type Extractor struct {
	opt Options
	in  chan []byte
	out chan Frame

	// blank counts frames thrown away because the decoder had no picture to
	// show (see IsConcealment).
	blank atomic.Int64
	// gapDrops counts frames skipped because the queue was full; the whole
	// rest of that GOP is skipped too.
	gapDrops atomic.Int64

	mu       sync.Mutex
	closed   bool
	skipping bool
	cancel context.CancelFunc
	done   chan struct{}
}

// Dropped reports how many decoded frames were discarded as concealment.
func (e *Extractor) Dropped() int64 { return e.blank.Load() }

// GapDrops reports how many frames were skipped because the decoder could not
// keep up. A non-zero value means motion analysis ran on fewer frames than the
// camera produced, which is why it is exposed in the AI status.
func (e *Extractor) GapDrops() int64 { return e.gapDrops.Load() }

// IsConcealment reports whether a decoded frame is the flat grey picture a
// decoder emits when it lacks the frames it references: starting mid-GOP after
// a restart, or after a packet was lost on the way in.
//
// Such a frame is not a picture of anything. Fed into the motion grid it looks
// like the whole scene changed, so it raises an event whose thumbnail is a grey
// rectangle; fed into the detector it produces nonsense boxes.
//
// The test is deliberately narrow: content pixels (padding is black) that are
// exactly mid-grey and carry no chroma. Real footage, including infrared at
// night, is noisy and never lands inside that window for most of the frame.
func IsConcealment(rgb []byte) bool {
	if len(rgb) < 3*1024 {
		return false
	}
	// Sample every 17th pixel: 17 is coprime with the row stride of any
	// sensible width, so the samples do not line up in columns.
	const stride = 3 * 17
	content, grey := 0, 0
	for i := 0; i+2 < len(rgb); i += stride {
		r, g, b := rgb[i], rgb[i+1], rgb[i+2]
		if r < 8 && g < 8 && b < 8 {
			continue // letterbox padding
		}
		content++
		// Exactly mid-grey: ffmpeg fills undecoded areas with Y=128, which
		// comes out as 128/128/128. Allowing one step absorbs rounding in the
		// yuv->rgb conversion without letting a real wall through: even a flat
		// wall carries a couple of levels of sensor noise.
		if r >= 127 && r <= 129 && g >= 127 && g <= 129 && b >= 127 && b <= 129 {
			if maxOf3(r, g, b)-minOf3(r, g, b) <= 1 {
				grey++
			}
		}
	}
	if content < 64 {
		return false
	}
	return float64(grey)/float64(content) > 0.6
}

func maxOf3(a, b, c byte) byte {
	m := a
	if b > m {
		m = b
	}
	if c > m {
		m = c
	}
	return m
}

func minOf3(a, b, c byte) byte {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

// New creates an extractor. Call Start to launch ffmpeg.
func New(opt Options) *Extractor {
	opt.fill()
	return &Extractor{
		opt:  opt,
		in:   make(chan []byte, 16),
		out:  make(chan Frame, 2),
		done: make(chan struct{}),
	}
}

// Frames returns the decoded frame channel. It is closed when the extractor
// stops.
func (e *Extractor) Frames() <-chan Frame { return e.out }

// Start launches the decode loop. It returns immediately.
func (e *Extractor) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	e.cancel = cancel
	go e.loop(ctx)
}

// Write queues an encoded frame. When ffmpeg cannot keep up, frames are dropped
// only from a keyframe onward: H.264/HEVC reference earlier pictures, so cutting
// an arbitrary packet out of the middle of a GOP leaves the decoder without its
// references and it answers with a grey ghost instead of a picture.
func (e *Extractor) Write(annexb []byte, keyframe bool) {
	if len(annexb) == 0 {
		return
	}
	e.mu.Lock()
	closed := e.closed
	if closed {
		e.mu.Unlock()
		return
	}
	if e.skipping {
		// Inside a damaged GOP: nothing is decodable until the next keyframe,
		// so do not spend the queue on it.
		if !keyframe {
			e.mu.Unlock()
			return
		}
		e.skipping = false
	}
	e.mu.Unlock()

	buf := make([]byte, len(annexb))
	copy(buf, annexb)
	select {
	case e.in <- buf:
	default:
		e.mu.Lock()
		e.skipping = true
		e.mu.Unlock()
		if n := e.gapDrops.Add(1); n == 1 || n%100 == 0 {
			e.opt.Logger.Warn("decode: queue full, waiting for a keyframe", "drops", n)
		}
	}
}

// Close stops the extractor and waits for ffmpeg to exit.
func (e *Extractor) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
	}
	select {
	case <-e.done:
	case <-time.After(5 * time.Second):
	}
}

func (e *Extractor) loop(ctx context.Context) {
	defer close(e.done)
	defer close(e.out)
	backoff := 500 * time.Millisecond
	for ctx.Err() == nil {
		started := time.Now()
		err := e.run(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 30*time.Second {
			backoff = 500 * time.Millisecond
		}
		e.opt.Logger.Warn("decode: ffmpeg exited, restarting", "err", err, "in", time.Since(started).Round(time.Millisecond), "backoff", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 8*time.Second {
			backoff *= 2
		}
	}
}

func (e *Extractor) run(ctx context.Context) error {
	e.mu.Lock()
	e.skipping = true // a fresh ffmpeg needs a keyframe before anything decodes
	e.mu.Unlock()
	w, h := e.opt.Width, e.opt.Height

	// The input format must match the stream. ffmpeg's hevc demuxer does not
	// reject H.264 — it swallows the bytes and never emits a picture — so a
	// hardcoded "-f hevc" left every H.264 camera decoding to nothing: no
	// error, no frames, motion and AI silently dead while recording carried
	// on. Sniff the first access unit instead of trusting a constant.
	first, err := e.first(ctx)
	if err != nil {
		return err
	}
	demuxer := "hevc" // the format every Xiaomi camera has always delivered
	switch media.Sniff(first) {
	case media.CodecH264:
		demuxer = "h264"
	case media.CodecH265:
		demuxer = "hevc"
	}

	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-fflags", "nobuffer",
		"-err_detect", "explode"}
	hw := e.opt.HWAccel
	if hw {
		args = append(args, "-hwaccel", "vaapi", "-hwaccel_device", e.opt.Device, "-hwaccel_output_format", "vaapi")
	}
	args = append(args, "-f", demuxer, "-i", "pipe:0")
	filter := fmt.Sprintf("fps=%d,scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2",
		e.opt.FPS, w, h, w, h)
	if hw {
		filter = fmt.Sprintf("fps=%d,scale_vaapi=w=%d:h=%d,hwdownload,format=nv12,%s",
			e.opt.FPS, w, h, fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2", w, h, w, h))
	}
	args = append(args, "-vf", filter, "-pix_fmt", e.opt.PixFmt, "-f", "rawvideo", "pipe:1")

	cmd := exec.CommandContext(ctx, e.opt.FFmpeg, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	tw := &tailWriter{}
	cmd.Stderr = tw
	if err := cmd.Start(); err != nil {
		return err
	}

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		// The access unit the codec was sniffed from is still part of the
		// stream: feed it before the queue or the decoder starts mid-GOP.
		if _, err := stdin.Write(first); err != nil {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case buf, ok := <-e.in:
				if !ok {
					return
				}
				if _, err := stdin.Write(buf); err != nil {
					return
				}
			}
		}
	}()

	size := w * h * 3
	buf := make([]byte, size)
	for {
		if _, err := io.ReadFull(stdout, buf); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			break
		}
		rgb := make([]byte, size)
		copy(rgb, buf)
		// A frame the decoder could not reconstruct is grey noise, not a
		// picture. Passing it on would light up the whole motion grid and
		// produce an event whose thumbnail is a grey rectangle.
		if IsConcealment(rgb) {
			if n := e.blank.Add(1); n == 1 || n%200 == 0 {
				e.opt.Logger.Warn("decode: dropped concealment frames", "count", n)
			}
			continue
		}
		f := Frame{RGB: rgb, W: w, H: h, At: time.Now()}
		select {
		case e.out <- f:
		default: // consumer busy: drop
		}
	}
	stdin.Close()
	<-writeDone
	if err := cmd.Wait(); err != nil {
		// stderr used to be collected and never read, so every decode failure
		// surfaced as "ffmpeg exited, restarting" with no reason. The tail is
		// the difference between a guess and a diagnosis.
		if tail := tw.Tail(); tail != "" {
			return fmt.Errorf("ffmpeg: %w: %s", err, tail)
		}
		return err
	}
	return nil
}

// first waits for the first access unit of a session so run can tell H.264
// from HEVC before it starts ffmpeg.
func (e *Extractor) first(ctx context.Context) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case buf, ok := <-e.in:
		if !ok {
			return nil, io.EOF
		}
		return buf, nil
	}
}

// tailWriter keeps the last ffmpeg stderr line so failures are diagnosable
// without flooding the log.
type tailWriter struct {
	mu  sync.Mutex
	buf []byte
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf = append(w.buf, p...)
	if len(w.buf) > 4096 {
		w.buf = w.buf[len(w.buf)-4096:]
	}
	w.mu.Unlock()
	return len(p), nil
}

// Tail returns the buffered stderr text (for diagnostics).
func (w *tailWriter) Tail() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}
