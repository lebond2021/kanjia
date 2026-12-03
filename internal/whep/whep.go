// Package whep serves a live lens over WebRTC (WHEP-style: the client posts an
// offer, the server answers). It exists because MSE keeps about a second of
// buffer by design and HLS is worse; for "someone is at the door right now"
// that delay is the whole problem.
package whep

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	kmedia "kanjia/internal/media"
)

// FrameSource streams one lens as Annex-B access units. Frames must start on a
// keyframe: a WebRTC track that begins with a P-frame shows nothing at all.
type FrameSource interface {
	Frames(ctx context.Context) (<-chan kmedia.Frame, func(), error)
}

// Config carries the knobs the runtime owns.
type Config struct {
	Logger *slog.Logger
	FFmpeg string
	// TranscodeArgs returns the H.264 encoder arguments for a target height.
	// Raw H.264 sources are copied instead of re-encoded.
	TranscodeArgs func(height int) []string
}

// Sessions tracks live peer connections.
type Sessions struct {
	cfg Config

	mu     sync.Mutex
	active map[string]int
}

// New returns a Sessions with no peers connected.
func New(cfg Config) *Sessions {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.FFmpeg == "" {
		cfg.FFmpeg = "ffmpeg"
	}
	return &Sessions{cfg: cfg, active: make(map[string]int)}
}

// Active reports how many viewers are currently connected per lens.
func (s *Sessions) Active() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int, len(s.active))
	for k, v := range s.active {
		out[k] = v
	}
	return out
}

// Answer takes an SDP offer for one lens and returns the answer. The peer
// connection outlives this call: it closes when the browser goes away, the
// upstream ends, or the server shuts down.
func (s *Sessions) Answer(ctx context.Context, lens string, height int, src FrameSource, offer string) (string, error) {
	if len(offer) == 0 {

		return "", errors.New("whep: empty offer")
	}
	// pion's SDP parser stops on the last line unless it is newline-terminated,
	// and a trimmed HTTP body never is ("failed to unmarshal SDP: EOF").
	if !strings.HasSuffix(offer, "\n") {
		offer += "\r\n"
	}

	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		return "", fmt.Errorf("whep: register codecs: %w", err)
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(m))
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return "", fmt.Errorf("whep: new peer connection: %w", err)
	}

	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{
		MimeType:  webrtc.MimeTypeH264,
		ClockRate: 90000,
	}, "video", "kanjia-"+lens)
	if err != nil {
		_ = pc.Close()
		return "", fmt.Errorf("whep: new track: %w", err)
	}
	if _, err := pc.AddTrack(track); err != nil {
		_ = pc.Close()
		return "", fmt.Errorf("whep: add track: %w", err)
	}

	// The session outlives the HTTP request: once the answer is written the
	// request context is cancelled, and inheriting it would tear the stream down
	// a few milliseconds later.
	sessCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	var once sync.Once
	stop := func(reason string) {
		once.Do(func() {
			cancel()
			_ = pc.Close()
			close(done)
			s.untrack(lens)
			s.cfg.Logger.Info("whep: session closed", "lens", lens, "reason", reason)
		})
	}

	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed,
			webrtc.PeerConnectionStateDisconnected:
			stop(st.String())
		}
	})

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		_ = pc.Close()
		return "", fmt.Errorf("whep: set offer: %w", err)
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		_ = pc.Close()
		return "", fmt.Errorf("whep: create answer: %w", err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		_ = pc.Close()
		return "", fmt.Errorf("whep: set answer: %w", err)
	}
	select {
	case <-gathered:
	case <-time.After(5 * time.Second):
		// Return what we have: trickled ICE may still rescue the session.
	case <-sessCtx.Done():
		_ = pc.Close()
		return "", sessCtx.Err()
	}
	local := pc.LocalDescription()
	if local == nil {
		_ = pc.Close()
		return "", errors.New("whep: no local description")
	}

	s.track(lens)
	go func() {
		defer stop("upstream ended")
		if err := s.pump(sessCtx, lens, height, src, track); err != nil && !errors.Is(err, context.Canceled) {
			s.cfg.Logger.Warn("whep: pump stopped", "lens", lens, "err", err)
		}
	}()
	return local.SDP, nil
}

func (s *Sessions) track(lens string) {
	s.mu.Lock()
	s.active[lens]++
	s.mu.Unlock()
}

func (s *Sessions) untrack(lens string) {
	s.mu.Lock()
	if s.active[lens] <= 1 {
		delete(s.active, lens)
	} else {
		s.active[lens]--
	}
	s.mu.Unlock()
}

// pump runs ffmpeg once per viewer: copying or transcoding to H.264 and
// feeding the track one access unit per sample. Sharing one ffmpeg across
// viewers would need its own refcount and failure handling; a single viewer is
// the common case and this keeps the failure modes local.
func (s *Sessions) pump(ctx context.Context, lens string, height int, src FrameSource, track *webrtc.TrackLocalStaticSample) error {
	frames, closeSrc, err := src.Frames(ctx)
	if err != nil {
		return err
	}
	defer closeSrc()

	var first kmedia.Frame
	select {
	case <-ctx.Done():
		return ctx.Err()
	case f, ok := <-frames:
		if !ok {
			return errors.New("whep: upstream closed before the first frame")
		}
		if !f.Keyframe {
			return errors.New("whep: upstream did not start on a keyframe")
		}
		first = f
	}

	srcCodec := "hevc"
	if first.Codec == kmedia.CodecH264 {
		srcCodec = "h264"
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin",
		"-fflags", "nobuffer", "-flags", "low_delay",
		"-f", srcCodec, "-i", "pipe:0"}
	if srcCodec == "h264" {
		// Already H.264: pass it through untouched, resolution and all.
		args = append(args, "-c", "copy")
	} else {
		args = append(args, "-an")
		if s.cfg.TranscodeArgs != nil {
			args = append(args, s.cfg.TranscodeArgs(height)...)
		}
	}
	args = append(args, "-f", "h264", "pipe:1")

	cmd := exec.CommandContext(ctx, s.cfg.FFmpeg, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("whep: start ffmpeg: %w", err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	if _, err := stdin.Write(first.Data); err != nil {
		return err
	}

	feedErr := make(chan error, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case f, ok := <-frames:
				if !ok {
					feedErr <- nil
					return
				}
				if _, err := stdin.Write(f.Data); err != nil {
					feedErr <- err
					return
				}
			}
		}
	}()

	splitter := kmedia.NewAUSplitter(kmedia.CodecH264)
	buf := make([]byte, 64*1024)
	// The sample duration sets how fast the receiver's playout clock advances.
	// A fixed 33 ms on a 15 fps camera makes the browser run at twice real time:
	// its buffer drains, the picture freezes, then a burst arrives. Measure the
	// gap between access units instead and stay on wall clock.
	last := time.Now()
	dur := 200 * time.Millisecond
	for {
		n, err := stdout.Read(buf)
		if n > 0 {
			for _, au := range splitter.Feed(buf[:n]) {
				if len(au) == 0 {
					continue
				}
				now := time.Now()
				// Xiaomi cameras drop to about one frame per second while idle,
				// so the ceiling has to cover that; a fixed 33 ms made the
				// browser burn through its buffer and freeze between updates.
				if gap := now.Sub(last); gap >= 5*time.Millisecond && gap <= 2*time.Second {
					dur = gap
				}
				last = now
				if werr := track.WriteSample(media.Sample{Data: au, Duration: dur}); werr != nil {
					if errors.Is(werr, io.ErrClosedPipe) {
						return nil
					}
					return werr
				}
			}
		}
		if err != nil {
			if tail := splitter.Flush(); tail != nil {
				_ = track.WriteSample(media.Sample{Data: tail, Duration: 33 * time.Millisecond})
			}
			select {
			case fe := <-feedErr:
				return fe
			default:
				return nil
			}
		}
	}
}
