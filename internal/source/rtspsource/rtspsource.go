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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	// Audio asks for the camera's audio track. It is a request, not a fact:
	// plenty of RTSP cameras are video only, so the pull maps the stream
	// optionally and OnAudio reports whether packets really arrived.
	Audio bool
	// OnAudio is called with true once the first audio packet is decoded, and
	// never with false — "no audio yet" and "no audio at all" look the same
	// until a packet shows up, so the recorder treats RTSP as silent until
	// this callback says otherwise.
	OnAudio func(bool)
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
func (s *Source) ffmpegArgs(codec media.Codec, hasAudio bool) []string {
	muxer := "h264"
	if codec == media.CodecH265 {
		muxer = "hevc"
	}
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-rtsp_transport", s.cfg.Transport,
		"-fflags", "nobuffer", "-flags", "low_delay",
		"-i", s.cfg.URL,
	}
	videoOut := []string{
		"-map", "0:v:0", "-c:v", "copy",
		"-bsf:v", "dump_extra=freq=keyframe",
		"-f", muxer, "pipe:1",
	}
	if !s.cfg.Audio || !hasAudio {
		// One output. `hasAudio` is not an optimisation: `-map 0:a:0?` makes the
		// mapping optional, but ffmpeg still creates output #1 and, finding no
		// audio stream mapped to it, falls back to its default stream selection —
		// it encodes the *video* as theora into the Ogg pipe. The app then parses
		// Theora as Opus and the session dies before the first frame
		// (KJ-R18-001). A video-only source therefore must not get an audio
		// output at all.
		return append(args, append([]string{"-an"}, videoOut...)...)
	}
	// A second output on fd 3 carries the sound. The mapping is optional
	// (`0:a:0?`) so a video-only camera stays a working video-only camera
	// instead of failing the whole pull with "Stream map '0:a:0' matches no
	// streams". Re-encoding to Opus is deliberate: the recorder's second track
	// is an Opus sample entry, and copying G.711/AAC into it would produce a
	// file whose track claims a codec it does not contain. One mono 48 kHz
	// encoder per RTSP camera is the whole cost — no second upstream session.
	return append(args,
		append(videoOut,
			// -vn is a guard, not decoration: without it a source that loses its
			// audio track between probe and start would send video down the Opus
			// pipe again.
			"-map", "0:a:0?", "-vn", "-c:a", "libopus", "-b:a", "48k",
			"-ar", "48000", "-ac", "1",
			"-f", "ogg", "pipe:3",
		)...,
	)
}

// Run starts ffmpeg and emits frames until the process exits or ctx is done.
func (s *Source) Run(ctx context.Context, emit func(media.Frame)) error {
	codec := s.cfg.Codec
	// The probe runs when the codec is unknown and whenever audio was asked for:
	// an optional stream map is not evidence that the track exists, and getting
	// that wrong costs the whole picture (KJ-R18-001).
	hasAudio := true
	if codec == media.CodecUnknown || s.cfg.Audio {
		probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		info, err := Probe(probeCtx, "ffprobe", s.cfg.URL)
		cancel()
		if err != nil {
			if codec == media.CodecUnknown {
				return fmt.Errorf("rtspsource: probe: %w", err)
			}
			// The codec is known; a failed probe must not stop the picture. Ask
			// for audio anyway and let the optional map decide.
			s.cfg.Logger.Warn("rtsp: probe failed, keeping the audio request",
				"lens", s.cfg.Lens, "err", err)
		} else {
			hasAudio = info.Audio
			if codec == media.CodecUnknown {
				codec = info.Codec
				if codec == media.CodecUnknown {
					codec = media.CodecH264
				}
			}
			if s.cfg.Audio && !info.Audio {
				s.cfg.Logger.Info("rtsp: source has no audio track",
					"lens", s.cfg.Lens, "url_has_audio", false)
			}
		}
	}

	args := s.ffmpegArgs(codec, hasAudio)

	cmd := exec.CommandContext(ctx, s.cfg.FFmpeg, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("rtspsource: stdout: %w", err)
	}
	// fd 3 is the audio pipe. The parent must close its copy of the write end
	// after Start, otherwise the reader never sees EOF when ffmpeg exits and
	// the pump goroutine outlives the session.
	var audioR, audioW *os.File
	if s.cfg.Audio {
		audioR, audioW, err = os.Pipe()
		if err != nil {
			return fmt.Errorf("rtspsource: audio pipe: %w", err)
		}
		cmd.ExtraFiles = []*os.File{audioW}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		if audioR != nil {
			audioR.Close()
			audioW.Close()
		}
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
		if audioR != nil {
			audioR.Close()
			audioW.Close()
		}
		return fmt.Errorf("rtspsource: start ffmpeg: %w", err)
	}
	if audioW != nil {
		audioW.Close() // the child owns the write end now
		defer audioR.Close()
	}
	s.cfg.Logger.Info("rtsp: streaming", "lens", s.cfg.Lens, "codec", codec.String(),
		"transport", s.cfg.Transport, "audio", s.cfg.Audio)

	// Audio packets are collected by their own goroutine and handed over
	// through a channel: emit is called from one goroutine only, exactly like
	// the MIoT source, so nothing downstream has to grow a lock. 512 packets is
	// ten seconds of Opus, enough to ride out a video stall without dropping
	// sound (KJ-R14-002: a 64-packet buffer lost 14% of a segment).
	var audioCh chan []byte
	var audioDropped atomic.Int64
	if audioR != nil {
		audioCh = make(chan []byte, 512)
		go pumpAudio(ctx, audioR, audioCh, &audioDropped)
	}

	// Video is read in its own goroutine. With a blocking read the audio drain
	// only ran after each video read, so a burst of video delayed the sound and
	// the buffer overflowed. Both streams are now consumed by the single loop
	// below, which keeps emit on one goroutine while letting sound through at
	// its own pace.
	type readResult struct {
		buf []byte
		err error
	}
	readCh := make(chan readResult, 4)
	go func() {
		rd := make([]byte, 64<<10)
		for {
			n, err := stdout.Read(rd)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, rd[:n])
				select {
				case readCh <- readResult{buf: chunk}:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				select {
				case readCh <- readResult{err: err}:
				case <-ctx.Done():
				}
				return
			}
		}
	}()

	splitter := media.NewAUSplitter(codec)
	var seq uint32
	var frames int
	var audioFrames int
	if s.cfg.OnStatus != nil {
		defer s.cfg.OnStatus(0)
	}
	online := false
	emitAudio := func(pkt []byte) {
		seq++
		audioFrames++
		if audioFrames == 1 && s.cfg.OnAudio != nil {
			s.cfg.OnAudio(true)
			s.cfg.Logger.Info("rtsp: audio present", "lens", s.cfg.Lens, "codec", "opus", "rate", 48000)
		}
		emit(media.Frame{
			Audio:    true,
			ACodec:   media.AudioOpus,
			Rate:     48000,
			Channels: 1,
			// The packet states its own duration; without this the recorder
			// would time it from arrival gaps and stretch a 60 s track to 85 s
			// (measured, KJ-UI-R14-006).
			Samples: media.OpusPacketSamples(pkt, 48000),
			PTS:     time.Now().UnixMicro(),
			Seq:     seq,
			Lens:    s.cfg.Lens,
			Data:    pkt,
		})
	}
	var readErr error
	for readErr == nil {
		select {
		case pkt, ok := <-audioCh:
			if !ok {
				audioCh = nil // sound ended; keep reading video
				continue
			}
			emitAudio(pkt)
		case res := <-readCh:
			if res.err != nil {
				readErr = res.err
				continue
			}
			for _, au := range splitter.Feed(res.buf) {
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
	}
	if audioCh != nil {
		for {
			select {
			case pkt, ok := <-audioCh:
				if !ok {
					audioCh = nil
				} else {
					emitAudio(pkt)
				}
			default:
				audioCh = nil
			}
			if audioCh == nil {
				break
			}
		}
	}
	if n := audioDropped.Load(); n > 0 {
		s.cfg.Logger.Warn("rtsp: audio packets dropped", "lens", s.cfg.Lens, "dropped", n)
	}
	_ = cmd.Wait()
	if tail := strings.TrimSpace(stderr.String()); tail != "" {
		return fmt.Errorf("rtspsource: %s", lastLine(tail))
	}
	if errors.Is(readErr, io.EOF) {
		return fmt.Errorf("rtspsource: stream ended after %d frames", frames)
	}
	return fmt.Errorf("rtspsource: read: %w", readErr)
}

// pumpAudio turns the Ogg-Opus byte stream on fd 3 into packets. It ends when
// the pipe closes (ffmpeg exited or the session was cancelled) and closes out,
// which tells the video loop to stop draining.
//
// A packet is dropped rather than blocking when the collector is behind, and
// the drop is counted: silent loss is what made a 60 s segment carry 52 s of
// sound before anyone noticed (KJ-R14-002).
func pumpAudio(ctx context.Context, r io.ReadCloser, out chan<- []byte, dropped *atomic.Int64) {
	defer close(out)
	reader := media.NewOggOpusReader(r)
	for {
		pkt, err := reader.Next()
		if err != nil {
			return
		}
		select {
		case out <- pkt:
		case <-ctx.Done():
			return
		default:
			dropped.Add(1)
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
	// Audio reports whether the camera offers an audio stream at all. It is
	// what the settings page shows: a video-only camera must not promise
	// sound that can never arrive.
	Audio      bool
	AudioCodec string
}

// probeStream is the subset of ffprobe's stream object we read. JSON is used
// instead of the flat "key=value" printer because that printer emits fields in
// ffprobe's own order (codec_name before codec_type), which silently made the
// first version of this probe look for the codec in the wrong column and reject
// every camera with "no H.264/H.265 video stream".
type probeStream struct {
	CodecType    string `json:"codec_type"`
	CodecName    string `json:"codec_name"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	AvgFrameRate string `json:"avg_frame_rate"`
}

// Probe asks ffprobe about the streams. It is used when a camera is added (so
// a wrong URL is rejected immediately) and on the first connect.
//
// Both stream types are asked for in one call on purpose: every probe opens a
// second RTSP session, and a camera that allows only one connection would drop
// the picture every time we asked twice.
func Probe(ctx context.Context, ffprobe, url string) (Info, error) {
	out, err := exec.CommandContext(ctx, ffprobe,
		"-v", "error",
		"-rtsp_transport", "tcp",
		"-show_entries", "stream=codec_type,codec_name,width,height,avg_frame_rate",
		"-of", "json",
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
	var doc struct {
		Streams []probeStream `json:"streams"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return Info{}, fmt.Errorf("probe: %w", err)
	}
	info := Info{Codec: media.CodecUnknown}
	for _, s := range doc.Streams {
		switch strings.ToLower(s.CodecType) {
		case "video":
			if info.Codec != media.CodecUnknown {
				continue // keep the first video stream
			}
			switch strings.ToLower(s.CodecName) {
			case "h264":
				info.Codec = media.CodecH264
			case "hevc", "h265":
				info.Codec = media.CodecH265
			default:
				continue
			}
			info.Width, info.Height = s.Width, s.Height
			if num, den, ok := strings.Cut(s.AvgFrameRate, "/"); ok {
				n, _ := strconv.ParseFloat(num, 64)
				d, _ := strconv.ParseFloat(den, 64)
				if d > 0 {
					info.FPS = n / d
				}
			}
		case "audio":
			if info.Audio {
				continue
			}
			info.Audio = true
			info.AudioCodec = strings.ToLower(s.CodecName)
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
