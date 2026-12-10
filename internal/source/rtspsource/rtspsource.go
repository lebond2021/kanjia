// Package rtspsource pulls a video stream from a plain RTSP camera.
//
// The MIoT library speaks Xiaomi's own protocol, so any camera that is not a
// Xiaomi one had no way in. This upstream shells out to ffmpeg with stream copy
// (no transcoding: the bytes are the camera's own) and reassembles the Annex-B
// byte stream into access units, which is exactly what the hub and recorder
// expect. It implements hub.Upstream, so the rest of the pipeline — recording,
// motion detection, AI, events, playback — is unchanged.
package rtspsource

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"kanjia/internal/media"
)

// Config describes one RTSP stream. URL may embed credentials
// (scheme://user:pass@host/path).
type Config struct {
	URL       string
	Lens      string      // logical lens id the frames are tagged with
	Codec     media.Codec // CodecUnknown probes with ffprobe on first run
	Transport string      // "tcp" (default) or "udp"
	FFmpeg    string      // binary, default "ffmpeg"
	Logger    *slog.Logger
	// OnStatus reports the same status codes the MIoT source uses: 4 while
	// frames are flowing, 0 when the session ends. Alerts key off 4.
	OnStatus func(int)
}

func (c *Config) apply() {
	if c.Transport == "" {
		c.Transport = "tcp"
	}
	if c.FFmpeg == "" {
		c.FFmpeg = "ffmpeg"
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
}

// Source is a hub.Upstream that reads one RTSP stream.
type Source struct {
	cfg Config

	mu     sync.Mutex
	cmd    *exec.Cmd
	closed bool
}

// New returns a source. Each reconnect calls Run again, so nothing is cached
// between sessions except the probed codec.
func New(cfg Config) *Source {
	cfg.apply()
	return &Source{cfg: cfg}
}

// ffmpegArgs builds the command line that turns RTSP into an Annex-B
// elementary stream on stdout.
//
// dump_extra is not optional. An RTSP camera sends SPS/PPS in the SDP, so the
// demuxer keeps them in the codec extradata and no access unit carries them
// in-band; the raw h264/hevc muxer does not write extradata either. Without
// this filter every frame reaches the recorder with HasParams=false, open()
// refuses every keyframe, and an RTSP camera records nothing at all — the
// failure looks like "recorder: no parameter sets in keyframe" repeating every
// GOP, with an empty recordings tree. freq=keyframe puts the parameter sets
// back where a segment needs them: in front of every IDR, which is also what
// makes each segment independently decodable.
func (s *Source) ffmpegArgs(codec media.Codec) []string {
	muxer := "h264"
	if codec == media.CodecH265 {
		muxer = "hevc"
	}
	return []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-rtsp_transport", s.cfg.Transport,
		"-fflags", "nobuffer", "-flags", "low_delay",
		"-i", s.cfg.URL,
		"-an", "-c:v", "copy",
		"-bsf:v", "dump_extra=freq=keyframe",
		"-f", muxer, "pipe:1",
	}
}

// Run starts ffmpeg and emits frames until the process exits or ctx is done.
func (s *Source) Run(ctx context.Context, emit func(media.Frame)) error {
	codec := s.cfg.Codec
	if codec == media.CodecUnknown {
		probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		info, err := Probe(probeCtx, "ffprobe", s.cfg.URL)
		cancel()
		if err != nil {
			return fmt.Errorf("rtspsource: probe: %w", err)
		}
		codec = info.Codec
		if codec == media.CodecUnknown {
			codec = media.CodecH264
		}
	}

	args := s.ffmpegArgs(codec)

	cmd := exec.CommandContext(ctx, s.cfg.FFmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("rtspsource: stdout: %w", err)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("rtspsource: closed")
	}
	s.cmd = cmd
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.cmd = nil
		s.mu.Unlock()
	}()

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("rtspsource: start ffmpeg: %w", err)
	}
	s.cfg.Logger.Info("rtsp: streaming", "lens", s.cfg.Lens, "codec", codec.String(), "transport", s.cfg.Transport)

	splitter := media.NewAUSplitter(codec)
	var seq uint32
	buf := make([]byte, 64<<10)
	var frames int
	if s.cfg.OnStatus != nil {
		defer s.cfg.OnStatus(0)
	}
	online := false
	for {
		n, err := stdout.Read(buf)
		if n > 0 {
			for _, au := range splitter.Feed(buf[:n]) {
				key, params := media.Classify(codec, au)
				seq++
				frames++
				if !online {
					online = true
					if s.cfg.OnStatus != nil {
						s.cfg.OnStatus(4)
					}
				}
				emit(media.Frame{
					Codec:     codec,
					Keyframe:  key,
					HasParams: params,
					PTS:       time.Now().UnixMicro(),
					Seq:       seq,
					Lens:      s.cfg.Lens,
					Data:      au,
				})
			}
		}
		if err != nil {
			_ = cmd.Wait()
			if tail := strings.TrimSpace(stderr.String()); tail != "" {
				return fmt.Errorf("rtspsource: %s", lastLine(tail))
			}
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("rtspsource: stream ended after %d frames", frames)
			}
			return fmt.Errorf("rtspsource: read: %w", err)
		}
	}
}

// Close kills the ffmpeg process, if any.
func (s *Source) Close() error {
	s.mu.Lock()
	s.closed = true
	cmd := s.cmd
	s.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	return nil
}

// Info is what Probe learned about a stream.
type Info struct {
	Codec  media.Codec
	Width  int
	Height int
	FPS    float64
}

// Probe asks ffprobe about the first video stream. It is used when a camera is
// added (so a wrong URL is rejected immediately) and on the first connect.
func Probe(ctx context.Context, ffprobe, url string) (Info, error) {
	out, err := exec.CommandContext(ctx, ffprobe,
		"-v", "error",
		"-rtsp_transport", "tcp",
		"-select_streams", "v:0",
		"-show_entries", "stream=codec_name,width,height,avg_frame_rate",
		"-of", "default=noprint_wrappers=1",
		url,
	).Output()
	if err != nil {
		msg := "ffprobe failed"
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			msg = lastLine(strings.TrimSpace(string(ee.Stderr)))
		}
		return Info{}, fmt.Errorf("probe: %s", msg)
	}
	info := Info{Codec: media.CodecUnknown}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "codec_name":
			switch strings.ToLower(v) {
			case "h264":
				info.Codec = media.CodecH264
			case "hevc", "h265":
				info.Codec = media.CodecH265
			}
		case "width":
			info.Width, _ = strconv.Atoi(v)
		case "height":
			info.Height, _ = strconv.Atoi(v)
		case "avg_frame_rate":
			if num, den, ok := strings.Cut(v, "/"); ok {
				n, _ := strconv.ParseFloat(num, 64)
				d, _ := strconv.ParseFloat(den, 64)
				if d > 0 {
					info.FPS = n / d
				}
			}
		}
	}
	if info.Codec == media.CodecUnknown {
		return info, errors.New("probe: no H.264/H.265 video stream")
	}
	return info, nil
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
