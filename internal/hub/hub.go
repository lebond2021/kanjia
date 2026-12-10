// Package hub keeps exactly one upstream session per camera and fans frames out
// to any number of consumers.
//
// Our hardware probe showed a camera accepts a single MIoT session that already
// carries every lens (CW500 delivers channel 0 and 1 in parallel from one
// start), so the hub is the only place that opens sessions: consumers never
// talk to the camera themselves, and one camera never costs more than one
// upstream slot no matter how many players, recorders or detectors are running.
package hub

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"kanjia/internal/media"
)

// Upstream is a running camera session. Run blocks until the session ends and
// must reconnect on its own only if it can do so cheaply; returning an error
// hands control back to the hub, which applies the backoff policy.
type Upstream interface {
	Run(ctx context.Context, emit func(media.Frame)) error
	Close() error
}

// Opener creates a fresh upstream session. It is called again after every
// failure, so it must not cache session state.
type Opener func() (Upstream, error)

// Event is what a subscriber receives: a frame, or a reset marker telling the
// consumer that the upstream reconnected and the next frames will start at a
// keyframe again.
type Event struct {
	Frame media.Frame
	Gen   uint64
	Reset bool
}

// Options tunes the hub. The zero value is usable.
type Options struct {
	QueueSize   int           // per-subscriber buffer, frames
	GOPMaxBytes int           // replay cache ceiling per lens
	StallAfter  time.Duration // no frame for this long → force a reconnect
	// KeyframeAfter bounds how long a consumer that fell behind may wait for
	// the next keyframe before the upstream is restarted. Cameras that only
	// emit an IDR when a session opens (Mi cameras do) never send one to a
	// consumer that dropped a frame mid-GOP, so without this bound the
	// recorder waits forever: frames keep arriving, the stall watchdog sees a
	// healthy stream, and no segment is written. Zero means 30 s.
	KeyframeAfter time.Duration
	// ViewerReseedAfter bounds how long a *viewer* that fell behind waits for a
	// keyframe. A viewer must not restart the camera, but it must not stay black
	// forever either: after this long the hub replays the cached GOP into that
	// viewer's queue, which is exactly what a reconnecting player would get.
	// Zero means 2 s; a negative value disables the reseed.
	ViewerReseedAfter time.Duration
	// ViewerKeyframeWait bounds how long a viewer may sit behind a drop waiting
	// for the keyframe that would let it rejoin. Without a bound a camera that
	// sends one IDR per session (MISS/CS2, measured in production) leaves the
	// consumer waiting for the rest of the session: no frames, no error, and an
	// HTTP response that stays open while the screen is black. Closing it turns
	// that silence into EOF, which every client reacts to - the browser player
	// by reconnecting, ffmpeg, HLS and RTSP forwarders by ending the stream.
	// Zero means 15 s; a negative value disables the bound.
	ViewerKeyframeWait time.Duration
	Backoff            []time.Duration
	// BackoffCap bounds the wait once the table above is exhausted. Without
	// it a camera that is simply unreachable (another network, powered off
	// for good) is dialled every 30 seconds forever.
	BackoffCap time.Duration
	Logger     *slog.Logger
	// Ctx is the lifetime of every upstream session. Without it the sessions
	// hang off context.Background() and only stop when their last subscriber
	// leaves; a subscriber that is never closed keeps the dial loop alive past
	// the shutdown budget. Nil means Background, which is the old behaviour.
	Ctx context.Context
}

// ErrTerminal marks an upstream error that cannot heal on its own: a camera
// that lives on another network, a URL that will never parse. The hub still
// retries, but at the cap and without repeating the same line in the log.
var ErrTerminal = errors.New("upstream cannot recover without a config change")

// ErrViewerStarved is why the hub closed a viewer: it fell behind a drop and no
// keyframe arrived within ViewerKeyframeWait, so it could never be given a
// frame again. The session treats it as a normal end - the client reconnects and
// is seeded from the cached GOP - but the reason has to be distinguishable from
// "the browser tab closed", because only one of them is a fault.
var ErrViewerStarved = errors.New("hub: viewer waited for a keyframe and got none")

// backoffFor returns how long to wait before the given attempt. The table is
// used as written, then the last step is multiplied until BackoffCap: a
// transient hiccup retries in seconds, a dead camera settles into minutes.
func (o *Options) backoffFor(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	last := len(o.Backoff) - 1
	wait := o.Backoff[minInt(attempt-1, last)]
	if extra := attempt - 1 - last; extra > 0 {
		wait *= time.Duration(minInt(extra+1, 8))
		if o.BackoffCap > 0 && wait > o.BackoffCap {
			wait = o.BackoffCap
		}
	}
	return wait
}

func (o *Options) apply() {
	if o.QueueSize <= 0 {
		o.QueueSize = 256
	}
	if o.GOPMaxBytes <= 0 {
		o.GOPMaxBytes = 16 << 20
	}
	if o.StallAfter <= 0 {
		o.StallAfter = 10 * time.Second
	}
	if o.KeyframeAfter <= 0 {
		o.KeyframeAfter = 30 * time.Second
	}
	if o.ViewerReseedAfter == 0 {
		o.ViewerReseedAfter = 2 * time.Second
	}
	if o.ViewerKeyframeWait == 0 {
		o.ViewerKeyframeWait = 15 * time.Second
	}
	if len(o.Backoff) == 0 {
		o.Backoff = []time.Duration{
			200 * time.Millisecond, 500 * time.Millisecond, time.Second,
			2 * time.Second, 4 * time.Second, 8 * time.Second,
			16 * time.Second, 30 * time.Second,
		}
	}
	if o.BackoffCap <= 0 {
		o.BackoffCap = 2 * time.Minute
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
}

// Hub is the registry of camera sessions.
type Hub struct {
	opt     Options
	mu      sync.Mutex
	sources map[string]*source
	wg      sync.WaitGroup
}

// New creates a hub.
func New(opt Options) *Hub {
	opt.apply()
	return &Hub{opt: opt, sources: make(map[string]*source)}
}

type gopState struct {
	frames []media.Frame
	bytes  int
	// codec is the codec of the cached frames. A camera asked for another
	// profile can switch from H.265 to H.264 mid-session; frames of both kinds
	// in one cache would hand a new viewer a keyframe its decoder cannot
	// continue, so the cache restarts on the next keyframe of the new codec.
	codec media.Codec
	// broken is set when the codec changed without a keyframe to start from.
	broken bool
}

type source struct {
	id   string
	open Opener
	hub  *Hub

	mu      sync.Mutex
	subs    map[*Subscriber]struct{}
	gops    map[string]*gopState
	gen     uint64
	running bool
	cancel  context.CancelFunc
	lastErr error

	lastFrame atomic.Int64 // unix nanos of the last dispatched frame
	// delivered says whether the current session has produced any frame at all.
	// lastFrame cannot answer that: it is seeded with the session start time so
	// the outage measurement has an origin, which made the stall watchdog treat
	// a session that was still waiting for its first keyframe as stalled. A
	// camera with a 10 s keyframe interval then reconnected forever, because the
	// watchdog fired at exactly the moment the first IDR was due.
	delivered atomic.Bool
	// prevLast is the last frame of the generation before the current one, and
	// downMS is the measured gap between it and this generation's first frame.
	// Reported once per generation; -1 means "not measured yet".
	prevLast atomic.Int64
	downMS   atomic.Int64
	lastKey  atomic.Int64 // unix nanos of the last keyframe dispatched
	genStart atomic.Int64 // unix nanos when the current upstream session opened
	firstMS  atomic.Int64 // milliseconds from genStart to the first frame
	// firstKeyMS is the same measurement for the first *keyframe*: a stream can
	// deliver frames while nothing is decodable, and only a keyframe lets a
	// consumer (or a segment) start.
	firstKeyMS atomic.Int64
	// lastReal is the last frame that was actually dispatched, never reset per
	// generation, and outageFrom is when the current outage chain began. downMS
	// only spans the last hop (from the previous generation), so an outage that
	// took six failed reconnects used to look like one that took seventy
	// seconds: every attempt reset the origin (KJ-R07-003).
	lastReal   atomic.Int64
	outageFrom atomic.Int64
	outageMS   atomic.Int64
	codec      atomic.Value // string: the codec of the frames actually arriving
	frames     atomic.Int64
	drops      atomic.Int64
	resets     atomic.Int64
	reconns    atomic.Int64
	// starved counts viewers the hub had to close because no keyframe came
	// within ViewerKeyframeWait. It is the difference between "nobody watched"
	// and "people watched and the camera sent them nothing".
	starved atomic.Int64
}

// Register makes a camera known. Registering the same id twice replaces the
// opener, which is what a config reload needs.
func (h *Hub) Register(id string, open Opener) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.sources[id]; ok {
		s.mu.Lock()
		s.open = open
		s.mu.Unlock()
		return
	}
	h.sources[id] = &source{
		id:   id,
		open: open,
		hub:  h,
		subs: make(map[*Subscriber]struct{}),
		gops: make(map[string]*gopState),
	}
}

// Unregister stops a camera session and disconnects its subscribers.
func (h *Hub) Unregister(id string) {
	h.mu.Lock()
	s, ok := h.sources[id]
	delete(h.sources, id)
	h.mu.Unlock()
	if ok {
		s.shutdown(errors.New("hub: camera unregistered"))
	}
}

// IDs returns the registered camera ids.
func (h *Hub) IDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.sources))
	for id := range h.sources {
		out = append(out, id)
	}
	return out
}

// Kind says what a subscriber feeds, which decides who may restart the camera.
//
// A viewer is a display consumer: it is created per HTTP request, dies with it,
// and can always be recreated. A stall there is that viewer's problem, not the
// camera's. A record consumer is the recording and inference path: if it is
// starved, the camera is effectively not recording, and only a new upstream
// session can produce the keyframe it needs.
type Kind string

const (
	// KindRecord is the recording/AI path. Its starvation may restart the
	// upstream session.
	KindRecord Kind = "record"
	// KindViewer is live/HLS/RTSP/WHEP playback. Its starvation must never
	// restart the upstream: a slow phone watching the yard would otherwise
	// punch a hole in every recording of that camera.
	KindViewer Kind = "viewer"
)

// Subscribe attaches a recorder-grade consumer, starting the upstream if this
// is the first one. Pass lens ids to receive only those lenses; nil receives
// every lens of the camera. The cached GOP of each selected lens is replayed
// first, so the consumer sees a keyframe immediately instead of waiting for the
// next IDR.
//
// This is the default because the recording path must not silently lose the
// keyframe watchdog if a call site forgets to declare itself. Display consumers
// call SubscribeViewer instead.
func (h *Hub) Subscribe(id string, lenses ...string) (*Subscriber, error) {
	return h.subscribe(KindRecord, false, id, lenses...)
}

// SubscribeViewer attaches a display consumer. The difference is behavioural,
// not cosmetic: a viewer that falls behind may wait for a keyframe forever
// without the hub restarting the upstream session on its behalf.
func (h *Hub) SubscribeViewer(id string, lenses ...string) (*Subscriber, error) {
	return h.subscribe(KindViewer, false, id, lenses...)
}

// SubscribeViewerNoReseed attaches a viewer that must not be rewound. Use it
// for any consumer that hands frames to a decoder that keeps running: the hub's
// cached GOP replay restarts the stream in the past, which a stateful decoder
// cannot accept, so such a consumer waits for the next keyframe instead.
func (h *Hub) SubscribeViewerNoReseed(id string, lenses ...string) (*Subscriber, error) {
	return h.subscribe(KindViewer, true, id, lenses...)
}

func (h *Hub) subscribe(kind Kind, noReseed bool, id string, lenses ...string) (*Subscriber, error) {
	h.mu.Lock()
	s, ok := h.sources[id]
	h.mu.Unlock()
	if !ok {
		return nil, errors.New("hub: unknown camera " + id)
	}

	sub := &Subscriber{
		src:      s,
		ch:       make(chan Event, h.opt.QueueSize),
		done:     make(chan struct{}),
		kind:     kind,
		noReseed: noReseed,
		allow:    make(map[string]bool, len(lenses)),
	}
	for _, l := range lenses {
		if l != "" {
			sub.allow[l] = true
		}
	}

	s.mu.Lock()
	gen := s.gen
	for lens, st := range s.gops {
		if len(sub.allow) > 0 && !sub.allow[lens] {
			continue
		}
		for _, f := range st.frames {
			if !sub.offer(Event{Frame: f, Gen: gen}) {
				break
			}
		}
	}
	s.subs[sub] = struct{}{}
	if !s.running {
		s.startLocked()
	}
	s.mu.Unlock()
	return sub, nil
}

// Stats is a point-in-time snapshot of one camera session.
type Stats struct {
	ID         string   `json:"id"`
	Running    bool     `json:"running"`
	Subs       int      `json:"subs"`
	Generation uint64   `json:"generation"`
	GOPBytes   int      `json:"gop_bytes"`
	Lenses     []string `json:"lenses"`
	Frames     int64    `json:"frames"`
	Drops      int64    `json:"drops"`
	Resets     int64    `json:"resets"`
	Reconnects int64    `json:"reconnects"`
	LastError  string   `json:"last_error,omitempty"`

	// RecordSubs + Viewers split Subs by what the consumer feeds. Only a
	// record consumer may trigger an upstream reconnect, so the two numbers
	// answer different questions: "is recording attended?" and "is someone
	// watching right now?".
	RecordSubs int `json:"record_subs"`
	Viewers    int `json:"viewers"`
	// ViewersStalled counts viewers waiting for a keyframe they never get, and
	// ViewerWaitMS is how long the worst one has waited. Neither affects the
	// session; they exist so a frozen preview is not diagnosed as a camera bug.
	ViewersStalled int   `json:"viewers_stalled"`
	ViewerWaitMS   int64 `json:"viewer_wait_ms"`
	// ViewersExpired counts viewers closed by the hub because they waited for a
	// keyframe past ViewerKeyframeWait. A non-zero value with a healthy camera
	// means the stream stopped producing random access points.
	ViewersExpired int64 `json:"viewers_expired"`

	// Timestamps are wall clock milliseconds; FirstFrameMS is a duration.
	LastFrameMS  int64 `json:"last_frame_ms"`
	LastKeyMS    int64 `json:"last_key_ms"`
	GenStartMS   int64 `json:"gen_start_ms"`
	FirstFrameMS int64 `json:"first_frame_ms"`
	// FirstKeyMS is how long this generation took to produce a decodable
	// keyframe; -1 means none yet. A stream can deliver frames and still be
	// unusable, so this is the number that answers "is the picture back?".
	FirstKeyMS int64 `json:"first_key_ms"`
	// DownMS is the measured outage that preceded this generation: the gap
	// between the previous session's last frame and this one's first. It is -1
	// until measured, which is the case for the first generation after start.
	DownMS int64 `json:"down_ms"`
	// OutageMS is the length of the whole outage chain that ended when this
	// generation delivered its first frame. DownMS only covers the last hop, so
	// an incident that took six reconnects showed as one seventy-second gap;
	// this is the number to compare with a recording gap. -1 until measured.
	OutageMS int64  `json:"outage_ms"`
	Stalled  bool   `json:"stalled"`
	Codec    string `json:"codec,omitempty"`
}

// Stats reports every registered camera.
func (h *Hub) Stats() []Stats {
	h.mu.Lock()
	srcs := make([]*source, 0, len(h.sources))
	for _, s := range h.sources {
		srcs = append(srcs, s)
	}
	h.mu.Unlock()

	out := make([]Stats, 0, len(srcs))
	for _, s := range srcs {
		s.mu.Lock()
		st := Stats{ID: s.id, Running: s.running, Subs: len(s.subs), Generation: s.gen}
		recordSubs := 0
		for sub := range s.subs {
			if sub.kind == KindRecord {
				recordSubs++
			}
		}
		st.RecordSubs = recordSubs
		st.Viewers = len(s.subs) - recordSubs
		for lens, g := range s.gops {
			st.Lenses = append(st.Lenses, lens)
			st.GOPBytes += g.bytes
		}
		if s.lastErr != nil {
			st.LastError = s.lastErr.Error()
		}
		s.mu.Unlock()
		var wait time.Duration
		st.ViewersStalled, wait = s.stalledViewers()
		st.ViewerWaitMS = int64(wait / time.Millisecond)
		st.Frames = s.frames.Load()
		st.Drops = s.drops.Load()
		st.Resets = s.resets.Load()
		st.Reconnects = s.reconns.Load()
		st.ViewersExpired = s.starved.Load()
		st.LastFrameMS = s.lastFrame.Load() / int64(time.Millisecond)
		st.LastKeyMS = s.lastKey.Load() / int64(time.Millisecond)
		st.GenStartMS = s.genStart.Load() / int64(time.Millisecond)
		st.FirstFrameMS = s.firstMS.Load()
		st.FirstKeyMS = s.firstKeyMS.Load()
		if st.FirstKeyMS == 0 {
			st.FirstKeyMS = -1
		}
		st.DownMS = s.downMS.Load()
		st.OutageMS = s.outageMS.Load()
		if st.OutageMS == 0 {
			st.OutageMS = -1
		}
		if c, ok := s.codec.Load().(string); ok {
			st.Codec = c
		}
		// A session that is up but has not delivered a frame for ten seconds is
		// the state the old status code could not express.
		if st.Running && st.LastFrameMS > 0 {
			st.Stalled = time.Since(time.UnixMilli(st.LastFrameMS)) > 10*time.Second
		}
		out = append(out, st)
	}
	return out
}

// Close stops every session.
func (h *Hub) Close() {
	h.mu.Lock()
	srcs := make([]*source, 0, len(h.sources))
	for _, s := range h.sources {
		srcs = append(srcs, s)
	}
	h.sources = make(map[string]*source)
	h.mu.Unlock()
	for _, s := range srcs {
		s.shutdown(errors.New("hub: closed"))
	}
	h.wg.Wait()
}

// ---- source internals ----

func (s *source) startLocked() {
	s.running = true
	base := s.hub.opt.Ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	s.cancel = cancel
	s.hub.wg.Add(1)
	go s.run(ctx)
}

func (s *source) shutdown(err error) {
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	subs := make([]*Subscriber, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.subs = make(map[*Subscriber]struct{})
	s.gops = make(map[string]*gopState)
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, sub := range subs {
		sub.closeWith(err)
	}
}

func (s *source) run(ctx context.Context) {
	defer func() {
		s.mu.Lock()
		s.running = false
		s.cancel = nil
		s.mu.Unlock()
		s.hub.wg.Done()
	}()

	attempt := 0
	for {
		if ctx.Err() != nil {
			return
		}

		s.mu.Lock()
		open := s.open
		active := len(s.subs) > 0
		s.mu.Unlock()
		if !active || open == nil {
			return
		}

		framesBefore := s.frames.Load()
		up, err := open()
		if err == nil {
			s.mu.Lock()
			if len(s.subs) == 0 {
				s.mu.Unlock()
				_ = up.Close()
				return
			}
			s.gen++
			gen := s.gen
			s.gops = make(map[string]*gopState)
			s.mu.Unlock()
			s.resets.Add(1)
			// Remember when the previous generation last delivered a frame
			// before overwriting it: the difference to the next first frame is
			// the real outage, measured on the monotonic side by Go's clock and
			// not inferred from a byte counter.
			if last := s.lastFrame.Load(); last > 0 {
				s.prevLast.Store(last)
			}
			// The outage chain starts at the last frame that actually reached a
			// consumer. A failed attempt must not move that origin forward, so
			// only the first generation of a chain records it.
			if lastReal := s.lastReal.Load(); lastReal > 0 && s.outageFrom.Load() == 0 {
				s.outageFrom.Store(lastReal)
			}
			s.downMS.Store(-1)
			s.lastFrame.Store(time.Now().UnixNano())
			s.delivered.Store(false)
			s.genStart.Store(time.Now().UnixNano())
			s.firstMS.Store(0)
			s.firstKeyMS.Store(0)
			s.broadcastReset(gen)

			err = s.pump(ctx, up)
			_ = up.Close()
		}

		if ctx.Err() != nil {
			return
		}

		if s.frames.Load() > framesBefore {
			// The session was healthy for a while: restart the escalation.
			attempt = 0
		}
		attempt++
		s.reconns.Add(1)
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		wait := s.hub.opt.backoffFor(attempt)
		if errors.Is(err, ErrTerminal) {
			// Nothing changes until the config does, so hammering it every
			// second only writes the same sentence to the log. Keep a slow
			// retry so a fixed address is picked up without a restart.
			wait = s.hub.opt.BackoffCap
			if wait < 30*time.Second {
				wait = 30 * time.Second
			}
			if attempt == 1 {
				// One line so the cause is in the log; the rest would repeat
				// the same sentence every two minutes.
				s.hub.opt.Logger.Warn("upstream needs a config change",
					"camera", s.id, "err", errString(err))
			} else {
				s.hub.opt.Logger.Debug("upstream needs a config change",
					"camera", s.id, "err", errString(err))
			}
		} else {
			s.hub.opt.Logger.Warn("upstream ended",
				"camera", s.id, "err", errString(err), "attempt", attempt)
		}
		if !sleepCtx(ctx, wait) {
			return
		}
	}
}

// pump runs one upstream session and enforces the stall watchdog.
func (s *source) pump(ctx context.Context, up Upstream) error {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- up.Run(sctx, s.dispatch)
	}()

	stall := s.hub.opt.StallAfter
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	started := time.Now()

	for {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			cancel()
			<-done
			return ctx.Err()
		case <-tick.C:
			if !s.delivered.Load() {
				// Nothing has arrived yet: this session may still be waiting for
				// its first keyframe, which for a long-GOP camera is longer than
				// the mid-stream stall threshold. Give the handshake its own,
				// longer budget instead of reconnecting in a loop.
				if time.Since(started) > 3*stall {
					s.hub.opt.Logger.Warn("no frames since connect, forcing reconnect",
						"camera", s.id, "waited", time.Since(started).String())
					cancel()
					<-done
					return errors.New("hub: upstream produced no frames")
				}
				continue
			}
			last := s.lastFrame.Load()
			if time.Since(time.Unix(0, last)) > stall {
				s.hub.opt.Logger.Warn("no frames, forcing reconnect",
					"camera", s.id, "stall", stall.String())
				cancel()
				<-done
				return errors.New("hub: upstream stalled")
			}
			// Frames are arriving, but a consumer that dropped one mid-GOP is
			// waiting for a keyframe the camera may never send on its own.
			// Restarting the session is the only way to get one.
			if wait, drops := s.starvedKeyframe(); wait > s.hub.opt.KeyframeAfter {
				s.hub.opt.Logger.Warn("no keyframe since a consumer fell behind, forcing reconnect",
					"camera", s.id, "waited", wait.String(), "drops", drops)
				cancel()
				<-done
				return errors.New("hub: no keyframe after a drop")
			}
			// A viewer may not restart the camera, but it must not stay black
			// either: replay the cached GOP into the ones that fell behind.
			if n, dropped, expired := s.reseedStalledViewers(s.hub.opt.ViewerReseedAfter); n > 0 || dropped > 0 {
				s.hub.opt.Logger.Info("viewer recovered from the cached GOP",
					"camera", s.id, "reseeded", n, "dropped", dropped, "expired", expired)
			}
		}
	}
}

// starvedKeyframe returns how long the worst-off recording consumer has been
// waiting for a keyframe, and how many frames it has dropped. A consumer is
// only put in that state by a drop in the middle of a GOP; the camera is not
// obliged to send another IDR, so the wait has to be bounded from this side.
//
// Viewers are deliberately excluded. They are one HTTP request each and can be
// recreated at will; letting one slow phone restart the camera would trade a
// stalled preview for a gap in the recording, which is the wrong way round.
func (s *source) starvedKeyframe() (wait time.Duration, drops int64) {
	s.mu.Lock()
	subs := make([]*Subscriber, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.mu.Unlock()

	now := time.Now()
	for _, sub := range subs {
		if sub.kind != KindRecord {
			continue
		}
		at := sub.behindSince.Load()
		if at == 0 {
			continue
		}
		if d := now.Sub(time.Unix(0, at)); d > wait {
			wait, drops = d, sub.Drops()
		}
	}
	return wait, drops
}

// stalledViewers reports how many viewers are currently waiting for a keyframe
// and how long the worst one has waited. Nothing acts on this: it exists so a
// stalled preview is visible without being mistaken for a camera fault.
func (s *source) stalledViewers() (count int, worst time.Duration) {
	s.mu.Lock()
	subs := make([]*Subscriber, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.mu.Unlock()

	now := time.Now()
	for _, sub := range subs {
		if sub.kind != KindViewer {
			continue
		}
		at := sub.behindSince.Load()
		if at == 0 {
			continue
		}
		count++
		if d := now.Sub(time.Unix(0, at)); d > worst {
			worst = d
		}
	}
	return count, worst
}

// reseedStalledViewers hands a viewer that dropped a frame the cached GOP
// instead of a keyframe the camera may not send for hours. It is the local
// equivalent of what a reconnecting player gets, and it never touches the
// camera session: a stalled preview must not cost a recording gap.
//
// Returns how many viewers were reseeded, how many had to be dropped because
// the cached GOP does not fit their queue (a partial GOP is worse than a
// reconnect, which seeds the subscriber from the same cache), and how many were
// closed because no keyframe arrived inside ViewerKeyframeWait.
func (s *source) reseedStalledViewers(after time.Duration) (int, int, int) {
	wait := s.hub.opt.ViewerKeyframeWait
	if after <= 0 && wait <= 0 {
		return 0, 0, 0
	}
	now := time.Now()
	var doomed, starved []*Subscriber
	reseeded := 0

	s.mu.Lock()
	for sub := range s.subs {
		if sub.kind != KindViewer {
			continue
		}
		at := sub.behindSince.Load()
		if at == 0 {
			continue
		}
		waited := now.Sub(time.Unix(0, at))
		// No keyframe inside the bound means this consumer is not going to get
		// anything it can decode: MISS/CS2 cameras send one IDR per session, so
		// "wait for the next keyframe" can mean "wait until the session dies".
		// Closing turns that silence into EOF, the only signal every client
		// understands - the browser player reconnects, ffmpeg and the RTSP/HLS
		// forwarders end the stream - and the reconnect is seeded from the
		// cached GOP, so the next attempt starts on a keyframe.
		if wait > 0 && waited >= wait {
			starved = append(starved, sub)
			continue
		}
		if sub.noReseed {
			// This consumer feeds a decoder that has already seen part of the
			// stream. Replaying the cached GOP would move it backwards in time,
			// which ffmpeg answers with "Duplicate POC in a sequence" and
			// "Could not find ref" - the replay cannot recover it, so it waits
			// for the next keyframe and the player reconnects.
			continue
		}
		if waited < after {
			continue
		}
		sub.drain()
		// Clear the flag before replaying: offer() drops everything but a
		// keyframe while a consumer is behind, and the cache starts at one.
		sub.behind.Store(false)
		ok := true
		keys := 0
		for lens, st := range s.gops {
			if !sub.wants(lens) {
				continue
			}
			for _, f := range st.frames {
				if f.Keyframe {
					keys++
				}
				if !sub.offer(Event{Frame: f, Gen: s.gen}) {
					ok = false
					break
				}
			}
			if !ok {
				break
			}
		}
		// A cache that holds no keyframe is not a recovery: the ceiling can
		// reject even the keyframe itself, and a codec switch empties it. Sending
		// what is there would hand the decoder mid-GOP pictures it cannot use and
		// then clear the flag, so the viewer would be marked healthy while the
		// screen stays broken until the next IDR. Leave it waiting instead;
		// viewers_stalled is where that state is visible.
		if ok && keys > 0 {
			sub.behindSince.Store(0)
			reseeded++
			continue
		}
		if ok {
			sub.behind.Store(true)
			continue
		}
		doomed = append(doomed, sub)
	}
	s.mu.Unlock()

	// Close outside the lock: closeWith takes it again to unlink the subscriber.
	for _, sub := range doomed {
		sub.Close()
	}
	if len(starved) > 0 {
		s.starved.Add(int64(len(starved)))
		s.hub.opt.Logger.Info("viewer closed, no keyframe within the bound",
			"camera", s.id, "viewers", len(starved), "waited", wait.String())
	}
	for _, sub := range starved {
		sub.closeWith(ErrViewerStarved)
	}
	return reseeded, len(doomed), len(starved)
}

func (s *source) broadcastReset(gen uint64) {
	s.mu.Lock()
	subs := make([]*Subscriber, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.mu.Unlock()
	for _, sub := range subs {
		sub.offer(Event{Gen: gen, Reset: true})
	}
}

func (s *source) dispatch(f media.Frame) {
	s.frames.Add(1)
	now := time.Now().UnixNano()
	s.lastFrame.Store(now)
	s.delivered.Store(true)
	if f.Keyframe {
		s.lastKey.Store(now)
		if start := s.genStart.Load(); start > 0 {
			ms := (now - start) / int64(time.Millisecond)
			if s.firstKeyMS.CompareAndSwap(0, ms) && s.firstMS.Load() > 0 {
				// Frames were arriving but nothing was decodable until now: that
				// gap is the difference between "the link is back" and "the
				// picture is back", so it gets its own line.
				s.hub.opt.Logger.Info("media keyframe",
					"camera", s.id, "gen", s.gen, "first_key_ms", ms)
			}
		}
	}
	if c := f.Codec.String(); c != "" {
		s.codec.Store(c)
	}
	// How long this session took to produce its first frame. Recorded once per
	// generation, which is what "first frame latency" means for an upstream.
	if start := s.genStart.Load(); start > 0 && s.firstMS.Load() == 0 {
		if s.firstMS.CompareAndSwap(0, (now-start)/int64(time.Millisecond)) {
			// The whole outage chain, not just this hop: six failed reconnects
			// still belong to one incident, and the operator needs the length of
			// the incident (KJ-R07-003).
			if from := s.outageFrom.Load(); from > 0 {
				outage := (now - from) / int64(time.Millisecond)
				s.outageMS.Store(outage)
				s.outageFrom.Store(0)
			}
			s.lastReal.Store(now)
			// One line per reconnect, with the numbers that matter and nothing
			// to infer: how long the stream was gone, how long the new session
			// took to produce its first frame.
			if prev := s.prevLast.Load(); prev > 0 {
				down := (start - prev) / int64(time.Millisecond)
				s.downMS.Store(down)
				key := s.firstKeyMS.Load()
				if key == 0 {
					key = -1 // no keyframe yet; the "media keyframe" line follows
				}
				s.hub.opt.Logger.Info("media recovered",
					"camera", s.id, "gen", s.gen,
					"down_ms", down, "outage_ms", s.outageMS.Load(),
					"first_frame_ms", (now-start)/int64(time.Millisecond),
					"first_key_ms", key)
			}
		}
	} else {
		s.lastReal.Store(now)
	}

	lensID := f.Lens
	if lensID == "" {
		lensID = s.id
	}

	s.mu.Lock()
	g := s.gops[lensID]
	if g == nil {
		g = &gopState{}
		s.gops[lensID] = g
	}
	changed := false
	if f.Keyframe {
		g.frames = g.frames[:0]
		g.bytes = 0
		g.broken = false
	}
	if !f.Audio && g.codec != 0 && g.codec != f.Codec {
		// New codec, old keyframe: nothing in the cache can be continued.
		g.frames = g.frames[:0]
		g.bytes = 0
		g.broken = true
		changed = true
	}
	if !f.Audio {
		g.codec = f.Codec
	}
	// The GOP cache exists so a subscriber that joins mid-stream can start on a
	// keyframe. Audio packets have no such role, and keeping them would push
	// video frames out of the byte budget.
	if !f.Audio && !g.broken && g.bytes+len(f.Data) <= s.hub.opt.GOPMaxBytes {
		g.frames = append(g.frames, f)
		g.bytes += len(f.Data)
	}
	gen := s.gen
	subs := make([]*Subscriber, 0, len(s.subs))
	for sub := range s.subs {
		subs = append(subs, sub)
	}
	s.mu.Unlock()

	if changed {
		// Whoever is watching has a decoder configured for the old codec and
		// cannot follow this stream any more. Tell them to start over.
		s.resets.Add(1)
		for _, sub := range subs {
			sub.offer(Event{Gen: gen, Reset: true})
		}
	}

	for _, sub := range subs {
		if !sub.wants(lensID) {
			continue
		}
		if !sub.offer(Event{Frame: f, Gen: gen}) {
			s.drops.Add(1)
		}
	}
}

// ---- subscriber ----

// Subscriber is a consumer's view of a camera session.
type Subscriber struct {
	src   *source
	ch    chan Event
	done  chan struct{}
	kind  Kind
	allow map[string]bool
	drops atomic.Int64
	// behind is set when a frame was dropped mid-GOP: until the next keyframe
	// the consumer can only be given garbage.
	behind atomic.Bool
	// noReseed opts this consumer out of the cached-GOP replay. It is set for
	// consumers that feed a running decoder: ffmpeg cannot rewind, so a replay
	// makes it report "Duplicate POC in a sequence" and "Could not find ref"
	// instead of recovering (measured on a 10 s open GOP). Those consumers wait
	// for the next keyframe instead, and the player reconnects. The zero value
	// keeps the replay, which is what a browser that restarts its own decoder
	// wants.
	noReseed bool
	// behindSince is when behind was set (unix nanos, 0 when not behind). It
	// is what lets the pump notice a consumer that will never be given a
	// keyframe again instead of waiting for one forever.
	behindSince atomic.Int64
	once        sync.Once
	mu          sync.Mutex
	err         error
}

// Events returns the delivery channel.
func (s *Subscriber) Events() <-chan Event { return s.ch }

// Done is closed when the subscriber is closed or the camera goes away.
func (s *Subscriber) Done() <-chan struct{} { return s.done }

// Drops reports frames discarded because this consumer was too slow.
func (s *Subscriber) Drops() int64 { return s.drops.Load() }

// Camera returns the camera id.
func (s *Subscriber) Camera() string { return s.src.id }

// Kind reports whether this subscriber feeds the recording path or a viewer.
func (s *Subscriber) Kind() Kind { return s.kind }

// Err returns why the subscriber was closed, if the hub closed it.
func (s *Subscriber) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close detaches the consumer. The upstream is stopped when the last
// subscriber leaves, which is what frees the camera slot.
func (s *Subscriber) Close() {
	s.once.Do(func() {
		src := s.src
		src.mu.Lock()
		delete(src.subs, s)
		empty := len(src.subs) == 0
		cancel := src.cancel
		if empty {
			src.cancel = nil
		}
		src.mu.Unlock()
		if empty && cancel != nil {
			cancel()
		}
		close(s.done)
	})
}

func (s *Subscriber) wants(lens string) bool {
	if len(s.allow) == 0 {
		return true
	}
	return s.allow[lens]
}

func (s *Subscriber) offer(ev Event) bool {
	select {
	case <-s.done:
		return true
	default:
	}
	// A consumer that fell behind cannot be fed from the middle of a GOP: the
	// frames it missed are the references the rest of the group is built on.
	// Drop everything until the next keyframe, then hand it a clean start.
	if s.behind.Load() && !ev.Reset {
		if ev.Frame.Audio || !ev.Frame.Keyframe {
			s.drops.Add(1)
			return false
		}
		s.drain()
		s.behind.Store(false)
		s.behindSince.Store(0)
	}
	select {
	case s.ch <- ev:
		return true
	default:
		s.drops.Add(1)
		if !ev.Reset && !ev.Frame.Audio && !ev.Frame.Keyframe {
			// Only the transition starts the clock: re-stamping on every drop
			// would keep pushing the deadline forward and hide the stall.
			if s.behind.CompareAndSwap(false, true) {
				s.behindSince.Store(time.Now().UnixNano())
			}
		}
		return false
	}
}

// drain throws away whatever is still queued, so the keyframe about to be
// offered is the first thing the consumer sees.
func (s *Subscriber) drain() {
	for {
		select {
		case <-s.ch:
		default:
			return
		}
	}
}

func (s *Subscriber) closeWith(err error) {
	s.once.Do(func() {
		src := s.src
		src.mu.Lock()
		delete(src.subs, s)
		src.mu.Unlock()
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		close(s.done)
	})
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
