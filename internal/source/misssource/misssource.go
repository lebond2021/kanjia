// Package misssource adapts the Xiaomi MISS (CS2/TUTK) client to the hub's
// Upstream interface.
//
// This is the engine that talks to the camera directly over the LAN P2P
// channel instead of going through the MIoT library. It exists because the
// MISS client carries two things the library does not: the raw PTZ motor
// channel and the SD-card index, which is what playback is built on.
//
// One client serves one lens: the protocol keys sessions by (did, channel), so
// a dual-lens body opens two connections. Frames are tagged with the same
// "<camera>#<channel>" lens names the rest of the server uses.
package misssource

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kanjia/internal/hub"
	"kanjia/internal/media"
	"kanjia/internal/xiaomi/proto"
	"kanjia/internal/xiaomi/proto/crypto"
	"kanjia/internal/xiaomi/proto/miss"
)

// Status values reported through Config.OnStatus. They mirror the MIoT
// library's scale (disconnected 1, connecting 2, reconnecting 3, connected 4,
// error 5) so the UI and the API read one number no matter which engine runs.
const (
	StatusConnecting = 2
	StatusConnected  = 4
	StatusFailed     = 5
)

// Config describes one camera session.
type Config struct {
	Cloud    *proto.Cloud // account session used to fetch the per-session keys
	Region   string       // cn, de, sg, us, ...
	DID      string
	Model    string
	IP       string // LAN address the cloud reported
	Channels int
	Quality  string // hd | sd | auto
	// Transport pins the path to the camera: "" / "auto" lets the client try the
	// LAN and fall back to the cloud, "lan" and "wan" forbid the other one.
	Transport string
	Audio     bool
	Queue     int
	// LensPrefix is the camera id used in frame lens names ("<prefix>#<ch>").
	// Empty falls back to DID.
	LensPrefix string
	OnStatus   func(status int)
	Log        *slog.Logger
}

func (c *Config) apply() {
	if c.Channels <= 0 {
		c.Channels = 1
	}
	if c.Quality == "" {
		c.Quality = "hd"
	}
	if c.Queue <= 0 {
		c.Queue = 512
	}
	if c.Region == "" {
		c.Region = "cn"
	}
	switch c.Transport {
	case "lan", "wan":
	default:
		c.Transport = "auto"
	}
	if strings.TrimSpace(c.IP) == "" && c.Transport != "lan" {
		// There is no address to try, so the cloud is the only path. Saying
		// "auto" here would spend 500 ms dialing the placeholder host.
		c.Transport = "wan"
	}
}

// Source is a single camera session.
type Source struct {
	cfg  Config
	ch   chan media.Frame
	stop chan struct{}

	once   sync.Once
	frames atomic.Int64
	drops  atomic.Int64
	key    atomic.Int64
	audio  atomic.Int64
	conns  atomic.Int64
}

// New prepares a session. Nothing is opened until Run.
func New(cfg Config) *Source {
	cfg.apply()
	return &Source{cfg: cfg, ch: make(chan media.Frame, cfg.Queue), stop: make(chan struct{})}
}

// Frames reports how many frames arrived.
func (s *Source) Frames() int64 { return s.frames.Load() }

// Drops reports frames discarded because the consumer fell behind.
func (s *Source) Drops() int64 { return s.drops.Load() }

// Keyframes reports how many keyframes were delivered.
func (s *Source) Keyframes() int64 { return s.key.Load() }

// Close asks the session to stop.
func (s *Source) Close() error {
	s.once.Do(func() { close(s.stop) })
	return nil
}

// Run opens one client per lens and streams frames until ctx is cancelled.
//
// A lens that loses its connection reconnects on its own: the cloud hands out
// fresh keys every time, and a dropped P2P link is routine, not fatal.
// checkAddress decides whether a session can start at all. Only "stay on the
// LAN" needs an address: with none, the cloud relay is the only path, and
// apply() has already pinned the transport to wan for that case.
func checkAddress(ip, transport string) error {
	if strings.TrimSpace(ip) == "" && transport == "lan" {
		return fmt.Errorf("%w: miss: transport=lan needs a local address for this camera", hub.ErrTerminal)
	}
	return nil
}

func (s *Source) Run(ctx context.Context, emit func(media.Frame)) error {
	if err := checkAddress(s.cfg.IP, s.cfg.Transport); err != nil {
		return err
	}

	var wg sync.WaitGroup
	for ch := 0; ch < s.cfg.Channels; ch++ {
		wg.Add(1)
		go func(ch int) {
			defer wg.Done()
			s.runLens(ctx, ch)
		}(ch)
	}

	defer wg.Wait()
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

func (s *Source) logf(level slog.Level, msg string, args ...any) {
	if s.cfg.Log != nil {
		s.cfg.Log.Log(context.Background(), level, msg, args...)
	}
}

// runLens keeps one (did, channel) client alive.
//
// Every attempt is measured and reported. The recording outage is decided by
// three separate things - the dial, the time until the first frame, and how long
// the session actually lived - and without those numbers "it took four minutes"
// cannot be attributed to the SDK, the backoff or the camera.
func (s *Source) runLens(ctx context.Context, ch int) {
	var r reconnect
	lens := fmt.Sprintf("%s#%d", s.lensPrefix(), ch+1)
	for {
		if ctx.Err() != nil || s.stopped() {
			return
		}
		started := time.Now()
		run, err := s.lensOnce(ctx, ch)
		lived := time.Since(started)
		if ctx.Err() != nil || s.stopped() {
			return
		}
		// The backoff is only forgiven when the session carried real video for
		// long enough to prove the path works. incident_attempt is not cleared
		// by that reset, so a lens that "recovers" every few seconds still shows
		// a growing number here instead of looking healthy.
		wait := r.next(run.video, lived)
		if err != nil {
			s.logf(slog.LevelWarn, "miss: lens disconnected",
				"lens", lens, "err", err, "attempt", r.attempt,
				"incident_attempt", r.incident,
				"lived_ms", lived.Milliseconds(), "frames", run.total(),
				"video_frames", run.video, "audio_frames", run.audio,
				"retry_in", wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		case <-time.After(wait):
		}
	}
}

// Reconnect policy constants.
const (
	// missStableAfter is how long a session must live before its media counts as
	// proof that the path works. A burst of packets at connect time is not.
	missStableAfter = 2 * time.Second
	// missStableVideoFrames is how many video frames that same session must
	// carry. It is not a bitrate target: at the HD tier 30 frames is about two
	// seconds, at the slowest tier a few. What it rules out is a session that
	// connected, delivered one keyframe and died - which used to reset the
	// backoff to 1 s forever - and a session that only carried audio.
	missStableVideoFrames = 30
	// missBackoffCap bounds the retry delay. Unchanged: the cap is what keeps a
	// dead camera from retrying at full speed.
	missBackoffCap = 30 * time.Second
)

// stableSession reports whether an attempt proves the path works: it has to
// carry video (audio alone is a healthy-looking connection with a frozen
// picture) and it has to keep carrying it for a moment. Only such a session may
// reset the backoff, otherwise the same failing dial would retry at full speed
// forever.
func stableSession(videoFrames int64, lived time.Duration) bool {
	return videoFrames >= missStableVideoFrames && lived >= missStableAfter
}

// reconnect is the retry policy of one lens. Two counters are kept on purpose:
// attempt counts the tries since the last session that proved the path works,
// incident counts every try since the lens started and is never cleared by a
// reset. The second is what makes "the backoff keeps going back to 1 s" visible
// in the log, instead of the same lens looking like one clean recovery after
// another.
type reconnect struct {
	backoff  time.Duration
	attempt  int
	incident int
}

// next records one finished attempt and returns how long to wait before the
// next one, jitter included. Only a session with enough video over enough time
// resets the backoff and the attempt counter; the incident counter only grows.
func (r *reconnect) next(videoFrames int64, lived time.Duration) time.Duration {
	if r.backoff <= 0 {
		r.backoff = time.Second
	}
	r.attempt++
	r.incident++
	if stableSession(videoFrames, lived) {
		r.backoff = time.Second
		r.attempt = 0
	}
	wait := jitterWait(r.backoff)
	if r.backoff < missBackoffCap {
		r.backoff *= 2
	}
	return wait
}

// jitterWait spreads retries by +-20%. Lenses of one camera reconnect together
// (they share the cloud lookup), and a fixed table made them all come back at
// the same instant, which is how six attempts in one second happened in
// production instead of six attempts spread over a minute.
func jitterWait(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	span := int64(d) / 5
	if span <= 0 {
		return d
	}
	return d + time.Duration(rand.Int63n(2*span)-span)
}

func (s *Source) stopped() bool {
	select {
	case <-s.stop:
		return true
	default:
		return false
	}
}

// lensRun is what one session carried, split by kind of media. The split is the
// point: audio keeps flowing from a camera whose video pipeline is dead, so
// "some frames arrived" cannot mean "the stream works".
type lensRun struct {
	video int64
	audio int64
}

func (r lensRun) total() int64 { return r.video + r.audio }

// lensOnce dials, starts the stream, and reads until something breaks. It
// returns what the session carried, which is what tells a working path from a
// session that connected and delivered nothing.
func (s *Source) lensOnce(ctx context.Context, ch int) (lensRun, error) {
	dialStart := time.Now()
	raw, err := s.dialURL()
	if err != nil {
		return lensRun{}, err
	}
	client, err := miss.NewClient(raw)
	if err != nil {
		return lensRun{}, fmt.Errorf("dial: %w", err)
	}
	defer client.Close()

	audio := "0"
	if s.cfg.Audio {
		audio = "1"
	}
	if err = client.StartMedia(fmt.Sprint(ch), s.cfg.Quality, audio); err != nil {
		return lensRun{}, fmt.Errorf("start media: %w", err)
	}
	dialMS := time.Since(dialStart).Milliseconds()
	// Channel 0 carries the motor command channel, so it is the one the PTZ
	// handler talks to. Publishing it beats dialing a second session per
	// keypress: the handshake costs a few hundred milliseconds.
	if ch == 0 {
		defer registerMotor(s.lensPrefix(), client)()
	}

	s.conns.Add(1)
	// Protocol() is the only place that says which path the handshake ended up
	// on: cs2+udp is the LAN, cs2+p2p/relay went out through the cloud.
	s.logf(slog.LevelInfo, "miss: connected",
		"lens", fmt.Sprintf("%s#%d", s.lensPrefix(), ch+1), "quality", s.cfg.Quality,
		"via", client.Protocol(), "transport", s.cfg.Transport, "dial_ms", dialMS)
	if s.cfg.OnStatus != nil {
		s.cfg.OnStatus(StatusConnected)
	}
	defer func() {
		if s.cfg.OnStatus != nil {
			s.cfg.OnStatus(StatusConnecting)
		}
	}()

	lens := fmt.Sprintf("%s#%d", s.lensPrefix(), ch+1)

	// ReadPacket blocks; closing the client is what unblocks it.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
		case <-s.stop:
		case <-done:
		}
		client.Close()
	}()

	var run lensRun
	for {
		pkt, err := client.ReadPacket()
		if err != nil {
			return run, err
		}
		switch s.dispatch(lens, pkt) {
		case frameVideo:
			run.video++
		case frameAudio:
			run.audio++
		}
	}
}

// frameKind is what one packet turned into: nothing we keep, video, or audio.
type frameKind int

const (
	frameNone frameKind = iota
	frameVideo
	frameAudio
)

func (s *Source) dispatch(lens string, pkt *miss.Packet) frameKind {
	f, ok := frameFromPacket(lens, pkt, time.Now().UnixMicro(), s.cfg.Audio)
	if !ok {
		return frameNone
	}
	kind := frameVideo
	if f.Audio {
		s.audio.Add(1)
		kind = frameAudio
	} else {
		s.frames.Add(1)
		if f.Keyframe {
			s.key.Add(1)
		}
	}
	s.push(f)
	return kind
}

// frameFromPacket turns one P2P packet into a frame, and says whether the
// packet carries anything we want.
//
// The codec ids are the camera's own numbering, not ours: 4 and 5 are H.264 and
// H.265, 1032 is the Opus track. Anything else is a packet type we have no use
// for (metadata, keepalive), so it is dropped rather than guessed at.
func frameFromPacket(lens string, pkt *miss.Packet, now int64, wantAudio bool) (media.Frame, bool) {
	if pkt == nil || len(pkt.Payload) == 0 {
		return media.Frame{}, false
	}
	switch pkt.CodecID {
	case 4, 5:
		codec := media.CodecH264
		if pkt.CodecID == 5 {
			codec = media.CodecH265
		}
		keyframe, params := media.Classify(codec, pkt.Payload)
		return media.Frame{
			Codec:     codec,
			Keyframe:  keyframe,
			HasParams: params,
			PTS:       now,
			SrcTS:     uint64(pkt.Timestamp),
			Seq:       pkt.Sequence,
			Lens:      lens,
			Data:      pkt.Payload,
		}, true
	case 1032:
		if !wantAudio {
			return media.Frame{}, false
		}
		return media.Frame{
			Audio:    true,
			ACodec:   media.AudioOpus,
			Rate:     48000,
			Channels: 1,
			PTS:      now,
			SrcTS:    uint64(pkt.Timestamp),
			Seq:      pkt.Sequence,
			Lens:     lens,
			Data:     pkt.Payload,
		}, true
	}
	return media.Frame{}, false
}

func (s *Source) push(f media.Frame) {
	select {
	case s.ch <- f:
	default:
		s.drops.Add(1)
	}
}

// dialURL asks the cloud which P2P vendor the camera wants and builds the
// xiaomi:// URL the client parses. The key pair is per session, so this runs
// on every (re)connect.
func (s *Source) dialURL() (string, error) {
	clientPublic, clientPrivate, err := crypto.GenerateKey()
	if err != nil {
		return "", err
	}
	params := fmt.Sprintf(
		`{"app_pubkey":"%x","did":"%s","support_vendors":"TUTK_CS2_MTP"}`,
		clientPublic, s.cfg.DID,
	)
	res, err := s.cfg.Cloud.Request(apiBase(s.cfg.Region), "/v2/device/miss_get_vendor", params, nil)
	if err != nil {
		return "", fmt.Errorf("miss_get_vendor: %w", err)
	}

	var v struct {
		Vendor struct {
			ID     byte `json:"vendor"`
			Params struct {
				UID        string `json:"p2p_id"`
				InitString string `json:"init_string"`
				CRCKey     string `json:"crc_key"`
			} `json:"vendor_params"`
		} `json:"vendor"`
		PublicKey string `json:"public_key"`
		Sign      string `json:"sign"`
	}
	if err = json.Unmarshal(res, &v); err != nil {
		return "", fmt.Errorf("miss_get_vendor: parse: %w", err)
	}
	if v.Vendor.ID == 0 {
		return "", errors.New("miss_get_vendor: no vendor for this camera (legacy TUTK models are not wired yet)")
	}

	uid, _ := s.cfg.Cloud.UserToken()
	// The cloud path does not use the LAN address, but the URL still needs a
	// host, and an empty one would not parse.
	host := strings.TrimSpace(s.cfg.IP)
	if host == "" {
		host = "0.0.0.0"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "xiaomi://%s:%s@%s?did=%s&model=%s",
		uid, s.cfg.Region, host, s.cfg.DID, s.cfg.Model)
	fmt.Fprintf(&b, "&client_public=%s&client_private=%s",
		hex.EncodeToString(clientPublic), hex.EncodeToString(clientPrivate))
	fmt.Fprintf(&b, "&device_public=%s&sign=%s", v.PublicKey, v.Sign)
	fmt.Fprintf(&b, "&vendor=%s", vendorName(v.Vendor.ID))
	if v.Vendor.Params.UID != "" {
		fmt.Fprintf(&b, "&uid=%s", v.Vendor.Params.UID)
	}
	if v.Vendor.Params.InitString != "" {
		fmt.Fprintf(&b, "&init_string=%s", v.Vendor.Params.InitString)
	}
	if v.Vendor.Params.CRCKey != "" {
		fmt.Fprintf(&b, "&crc_key=%s", v.Vendor.Params.CRCKey)
	}
	if s.cfg.Transport != "" && s.cfg.Transport != "auto" {
		fmt.Fprintf(&b, "&transport=%s", s.cfg.Transport)
	}
	return b.String(), nil
}

// Motor sessions.
//
// The MISS control channel is where raw pan/tilt steps live; the cloud spec
// only knows presets. The media client for channel 0 already holds that
// channel, so it is published here for the PTZ handler instead of opening a
// second connection per keypress.
var (
	sharedMu sync.Mutex
	shared   = map[string]*miss.Client{}
)

// ErrNoMotorSession means the camera is not running on the MISS engine right
// now, so there is no control channel to write to.
var ErrNoMotorSession = errors.New("miss: no open session for this camera")

func registerMotor(camera string, c *miss.Client) func() {
	sharedMu.Lock()
	shared[camera] = c
	sharedMu.Unlock()
	return func() {
		sharedMu.Lock()
		if shared[camera] == c {
			delete(shared, camera)
		}
		sharedMu.Unlock()
	}
}

// HasSession reports whether a camera currently has a control channel open,
// which is what makes raw motor steps possible.
func HasSession(camera string) bool {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	return shared[camera] != nil
}

// MoveMotor sends one raw motor command. direction is left, right, up, down,
// stop or calibrate.
func MoveMotor(camera, direction string) error {
	sharedMu.Lock()
	c := shared[camera]
	sharedMu.Unlock()
	if c == nil {
		return ErrNoMotorSession
	}
	return c.MoveMotor(direction)
}

func vendorName(id byte) string {
	switch id {
	case 1:
		return "tutk"
	case 4:
		return "cs2"
	}
	return fmt.Sprintf("%d", id)
}

func apiBase(region string) string {
	switch region {
	case "de", "i2", "in", "ru", "sg", "tw", "us":
		return "https://" + region + ".api.io.mi.com/app"
	}
	return "https://api.io.mi.com/app"
}
