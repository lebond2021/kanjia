// Package miotsource adapts the Xiaomi MIoT camera library to the hub's
// Upstream interface.
//
// One session carries every lens of the camera: the library invokes the raw
// frame callback per registered channel, and the frames already carry the
// channel number, so a dual-lens body (CW500, C300 dual, ...) needs exactly one
// start() no matter how many lenses we record.
package miotsource

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kanjia/internal/hub"
	"kanjia/internal/media"
	"kanjia/internal/miotlib"
)

// ErrNoLocalIP means the cloud has no LAN address for this camera, which is
// what happens when the camera lives on a different network. Nothing about the
// camera is broken; it simply cannot be reached by peer-to-peer from here.
var ErrNoLocalIP = errors.New("miot: camera has no local ip, it is on another network")

// Config describes one camera session.
type Config struct {
	Lib      *miotlib.Lib
	DID      string
	Model    string
	IP       string
	Channels int   // lenses carried by this body, at least 1
	Quality  uint8 // video_qualities value; 3 is what both reference builds use
	Audio    bool  // request the audio track
	Queue    int   // internal frame buffer, 0 picks a default
	// LensPrefix is the camera id used in frame lens names ("<prefix>#<ch>").
	// Empty falls back to DID.
	LensPrefix string
	OnStatus   func(status int)
}

func (c *Config) apply() {
	if c.Channels <= 0 {
		c.Channels = 1
	}
	if c.Quality == 0 {
		c.Quality = 3
	}
	if c.Queue <= 0 {
		c.Queue = 512
	}
}

// Source is a single camera session.
type Source struct {
	cfg  Config
	ch   chan media.Frame
	stop chan struct{}

	mu     sync.Mutex
	cam    *miotlib.Camera
	closed bool
	once   sync.Once

	frames   atomic.Int64
	drops    atomic.Int64
	keyframe atomic.Int64
	audio    atomic.Int64
	audioSeq atomic.Int64
}

// New prepares a session. Nothing is opened until Run.
func New(cfg Config) *Source {
	cfg.apply()
	return &Source{cfg: cfg, ch: make(chan media.Frame, cfg.Queue), stop: make(chan struct{})}
}

// Frames reports how many frames the library delivered.
func (s *Source) Frames() int64 { return s.frames.Load() }

// Drops reports frames discarded because the consumer fell behind.
func (s *Source) Drops() int64 { return s.drops.Load() }

// Keyframes reports how many keyframes were delivered.
func (s *Source) Keyframes() int64 { return s.keyframe.Load() }

// Close asks the session to stop. The camera handle itself is torn down by Run,
// which is the only owner: calling miot_camera_free twice crashes the library.
func (s *Source) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		close(s.stop)
	})
	return nil
}

// Run opens the session, streams frames to emit until ctx is cancelled and
// tears the session down again.
func (s *Source) Run(ctx context.Context, emit func(media.Frame)) error {
	// The library is a LAN peer-to-peer client: it dials the address the cloud
	// reported for the camera. When the camera sits on another network that
	// field comes back empty, and starting a session with it just burns 10
	// seconds in the stall watchdog before failing anyway. Say what is wrong
	// instead of pretending to connect.
	if strings.TrimSpace(s.cfg.IP) == "" {
		return fmt.Errorf("%w: %w", hub.ErrTerminal, ErrNoLocalIP)
	}
	cam, err := s.cfg.Lib.NewCamera(s.cfg.DID, s.cfg.Model, s.cfg.IP, s.cfg.Channels)
	if err != nil {
		return fmt.Errorf("miotsource: create camera: %w", err)
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cam.Close()
		return context.Canceled
	}
	s.cam = cam
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.cam = nil
		s.mu.Unlock()
		cam.Stop()
		cam.Close()
	}()

	cam.OnFrame(s.onFrame)
	if s.cfg.OnStatus != nil {
		cam.OnStatus(s.cfg.OnStatus)
	}
	if err := cam.RegisterWires(s.cfg.Channels); err != nil {
		return fmt.Errorf("miotsource: register channels: %w", err)
	}

	// The library reads channel_count+1 quality slots and treats the last one as
	// the terminator; a shorter slice makes it read out of bounds.
	qualities := make([]uint8, s.cfg.Channels+1)
	for i := 0; i < s.cfg.Channels; i++ {
		qualities[i] = s.cfg.Quality
	}
	if err := cam.Start(qualities, s.cfg.Audio); err != nil {
		return fmt.Errorf("miotsource: start: %w", err)
	}
	if s.cfg.OnStatus != nil {
		s.cfg.OnStatus(cam.Status())
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.stop:
			return nil
		case f := <-s.ch:
			emit(f)
		}
	}
}

func (s *Source) lensPrefix() string {
	if s.cfg.LensPrefix != "" {
		return s.cfg.LensPrefix
	}
	return s.cfg.DID
}

func (s *Source) onFrame(raw miotlib.Frame) {
	var codec media.Codec
	switch raw.CodecID {
	case miotlib.CodecH264:
		codec = media.CodecH264
	case miotlib.CodecH265:
		codec = media.CodecH265
	case miotlib.CodecOpus:
		s.onAudio(raw)
		return
	default:
		return
	}

	// The library's frame_type field is unreliable (it reads 0 on real bodies),
	// so the bitstream decides what a keyframe is. Its timestamp field does not
	// advance either (measured: constant for the whole session), so arrival time
	// is what orders frames and drives the muxer.
	keyframe, params := media.Classify(codec, raw.Data)

	f := media.Frame{
		Codec:     codec,
		Keyframe:  keyframe,
		HasParams: params,
		PTS:       time.Now().UnixMicro(),
		SrcTS:     raw.Timestamp,
		Seq:       raw.Sequence,
		// The library numbers channels from 0, while the UI/DB addresses lenses
		// from 1 (main lens is #1), so shift by one here.
		Lens: fmt.Sprintf("%s#%d", s.lensPrefix(), int(raw.Channel)+1),
		Data: raw.Data,
	}
	s.frames.Add(1)
	if keyframe {
		s.keyframe.Add(1)
	}

	select {
	case s.ch <- f:
	default:
		s.drops.Add(1)
	}
}

// onAudio forwards one Opus packet. The camera sends 20 ms frames at 48 kHz,
// mono, with no container around them: the payload is the raw Opus packet,
// which is exactly what an MP4 audio track wants.
func (s *Source) onAudio(raw miotlib.Frame) {
	if !s.cfg.Audio || len(raw.Data) == 0 {
		return
	}
	f := media.Frame{
		Audio:    true,
		ACodec:   media.AudioOpus,
		Rate:     48000,
		Channels: 1,
		PTS:      time.Now().UnixMicro(),
		SrcTS:    raw.Timestamp,
		Seq:      uint32(s.audioSeq.Add(1)),
		Lens:     fmt.Sprintf("%s#%d", s.lensPrefix(), int(raw.Channel)+1),
		Data:     raw.Data,
	}
	s.audio.Add(1)
	select {
	case s.ch <- f:
	default:
		s.drops.Add(1)
	}
}

// AwaitReady waits until the library reports a connected state.
func AwaitReady(ctx context.Context, s *Source, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		s.mu.Lock()
		cam := s.cam
		s.mu.Unlock()
		if cam != nil && cam.Status() == miotlib.StatusConnected {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("miotsource: camera did not connect within %s", timeout)
}
