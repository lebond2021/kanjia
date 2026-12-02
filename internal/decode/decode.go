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
	"time"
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

	mu     sync.Mutex
	closed bool
	cancel context.CancelFunc
	done   chan struct{}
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

// Write queues an encoded frame. Frames are dropped when ffmpeg cannot keep up:
// neither motion detection nor the detector needs every packet.
func (e *Extractor) Write(annexb []byte) {
	if len(annexb) == 0 {
		return
	}
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return
	}
	buf := make([]byte, len(annexb))
	copy(buf, annexb)
	select {
	case e.in <- buf:
	default: // queue full: drop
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
	w, h := e.opt.Width, e.opt.Height
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-fflags", "nobuffer"}
	hw := e.opt.HWAccel
	if hw {
		args = append(args, "-hwaccel", "vaapi", "-hwaccel_device", e.opt.Device, "-hwaccel_output_format", "vaapi")
	}
	args = append(args, "-f", "hevc", "-i", "pipe:0")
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
	cmd.Stderr = &tailWriter{}
	if err := cmd.Start(); err != nil {
		return err
	}

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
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
		f := Frame{RGB: rgb, W: w, H: h, At: time.Now()}
		select {
		case e.out <- f:
		default: // consumer busy: drop
		}
	}
	stdin.Close()
	<-writeDone
	return cmd.Wait()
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
