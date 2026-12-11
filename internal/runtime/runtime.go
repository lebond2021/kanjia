// Package runtime owns the live side of kanjia: it turns database rows into
// camera sessions, routes frames through the hub into the recorder and keeps the
// segment index in sync with what is on disk.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/config"
	"kanjia/internal/face"
	"kanjia/internal/hub"
	"kanjia/internal/livetx"
	"kanjia/internal/miotlib"
	"kanjia/internal/mqttbridge"
	"kanjia/internal/recorder"
	"kanjia/internal/source/misssource"
	"kanjia/internal/source/rtspsource"
	"kanjia/internal/store"
	"kanjia/internal/whep"
	"kanjia/internal/xiaomi/miotspec"
	"kanjia/internal/xiaomi/proto"
)

// Runtime is the supervisor of every camera session.
type Runtime struct {
	cfg config.Config
	st  *store.Store
	log *slog.Logger

	hub   *hub.Hub
	rec   *recorder.Manager
	lib   *miotlib.Lib
	aiDet *ai.Detector
	aiErr string
	mq    *mqttbridge.Bridge

	mu    sync.Mutex
	cams  map[string]*cameraRun
	token string

	// stopping flips before teardown so background writers (clip muxing, face
	// recognition) stop touching the database while main closes it.
	stopping atomic.Bool
	stopOnce sync.Once

	// archiveBusy guards against two archive passes copying the same files.
	archiveBusy atomic.Bool

	// WebRTC viewers are negotiated on demand, hence the lazy handle.
	wrtcOnce sync.Once
	wrtc     *whep.Sessions

	refreshToken     string
	tokenDevice      string
	passToken        string
	tokenUserID      int64
	tokenExpires     time.Time
	tokenRefreshedAt time.Time
	tokenErr         string

	hlsMu sync.Mutex
	hls   map[string]*hlsSession

	// tx shares one H.264 encoder between viewers that ask for the same
	// picture. Nil unless stream.shared_transcode is on: the prototype has to be
	// asked for by name.
	tx *livetx.Hub

	// audioCap remembers what each lens really delivers, learned from the
	// source itself (an RTSP camera only proves it has sound by sending a
	// packet). Guarded by audioMu: sources write it from their own goroutine.
	audioMu  sync.Mutex
	audioCap map[string]bool

	ptzMu sync.Mutex
	ptz   *miotspec.Session

	// missMu guards the MISS cloud session. One session serves every camera on
	// the miss engine; it is rebuilt when the account passToken changes.
	missMu      sync.Mutex
	missSession *proto.Cloud
	missPass    string

	ptzCapsMu sync.Mutex
	ptzCaps   map[string]ptzCapsEntry

	// disksMu guards the SMART cache: the alert loop asks every 30 seconds and
	// each smartctl call is a device command, not a file read.
	disksMu sync.Mutex
	disks   []Disk
	disksAt time.Time

	notifyMu   sync.Mutex
	notifyLast map[string]time.Time

	planMu sync.RWMutex
	plans  map[string]planState

	encMu    sync.Mutex
	enc      EncoderInfo
	encReady bool

	faceMu   sync.Mutex
	faceEng  *face.Engine
	faceErr  error
	faceStat faceStats
	faceLast map[string]time.Time
	// scanMu keeps one backfill pass at a time. The queue would stop two passes
	// from claiming the same event, but the box would still get two decoders'
	// worth of ffmpeg seeks competing with live recording.
	scanMu sync.Mutex
	// scanKick wakes the background consumer when something is enqueued or a
	// pass ends. Buffered with one slot: a pending kick is as good as ten.
	scanKick chan struct{}
	// scanStat is the consumer's own state (running, paused, last error). It is
	// separate from faceStat because that one counts recogniser work, not queue
	// work, and the two answer different questions in the status endpoint.
	scanStat faceWorkerState
	// scanTestEngine and scanTestEvent let a test drive the consumer and the
	// verdict path without an ONNX model on the box. Production leaves both nil
	// and takes the real code path; the test seam is two nil checks, not a
	// strategy layer.
	scanTestEngine func() (*face.Engine, error)
	scanTestEvent  func(context.Context, *face.Engine, store.FaceScanTask) scanOutcome
	// scanTestBusy stands in for "a viewer is watching": the fairness rule is
	// about how long the worker yields, and a test needs to hold that condition
	// steady instead of opening a real WebRTC session.
	scanTestBusy func() bool

	// storage is the identity of the recordings filesystem (device + inode),
	// remembered whenever writing worked. It separates "the recording was
	// deleted" from "the volume is not attached", and it is what stops the
	// recorder from writing a day of video onto the host's system disk when the
	// mount disappears.
	storage storageGuard

	reconcileStateMu sync.Mutex
	lastReconcile    *ReconcileReport

	// diskMu serialises jobs that walk the recordings tree (reconcile sweep and
	// clip backfill); see lockDisk.
	diskMu sync.Mutex

	login loginState

	// camStatus holds the last MIoT status code per camera id. The alert loop
	// reads it to tell "offline" from "never connected".
	camStatus map[string]int
	alerts    alertWatch
	// alertEnds remembers the newest segment end per lens so a stale read from
	// one pooled SQLite connection cannot raise a gap alert (KJ-R07-009).
	alertEndMu sync.Mutex
	alertEnds  map[string]int64
	// recStatsOverride lets a test drive the recorder side of the alert loop
	// without an ffmpeg pipeline; production leaves it nil and reads the
	// manager. The question it answers — "is a frame going into the open
	// segment right now?" — cannot be answered by the index.
	recStatsOverride func() []recorder.RecorderStats

	// bus carries new events and alerts to the SSE endpoint.
	bus *EventBus

	// stripMu serialises preview-strip builds; the cache-hit path skips it.
	stripMu sync.Mutex

	ctx        context.Context
	httpClient *http.Client
	cancel     context.CancelFunc
	wg         sync.WaitGroup
}

type cameraRun struct {
	id      string
	sub     *hub.Subscriber
	lenses  []string
	motions map[string]*lensMotion
	ais     map[string]*lensAI
	done    chan struct{}
}

// New creates the supervisor. Nothing is opened until Start.
func New(cfg config.Config, st *store.Store, log *slog.Logger) *Runtime {
	return &Runtime{cfg: cfg, st: st, log: log, cams: make(map[string]*cameraRun),
		camStatus: make(map[string]int), bus: newEventBus(),
		audioCap:   make(map[string]bool),
		httpClient: &http.Client{Timeout: 10 * time.Second}}
}

// Start opens the MIoT library, starts every enabled camera and launches the
// retention loop. A missing library is not fatal: the HTTP side keeps working so
// the operator can see why nothing is recording.
func (r *Runtime) Start(ctx context.Context) error {
	r.ctx, r.cancel = context.WithCancel(ctx)

	libPath := filepath.Join(r.cfg.Xiaomi.LibDir, "libmiot_camera_lite.so")
	cred := r.ensureFresh(ctx, r.loadCredentials(ctx))
	r.mu.Lock()
	r.token, r.refreshToken, r.tokenExpires = cred.Token, cred.Refresh, cred.Expires
	r.tokenDevice, r.passToken, r.tokenUserID = cred.Device, cred.PassToken, cred.UserID
	token := cred.Token
	r.mu.Unlock()
	if _, err := os.Stat(libPath); err != nil {
		r.log.Warn("MIoT library not found, cameras will not start", "path", libPath, "err", err)
	} else {
		lib, err := miotlib.Open(libPath)
		if err != nil {
			r.log.Error("MIoT library failed to load", "path", libPath, "err", err)
		} else {
			lib.SetLogger(func(level int, msg string) {
				if level <= 2 {
					r.log.Debug("miotlib", "msg", msg)
				}
			})
			if v := lib.Version(); v != "" {
				r.log.Info("MIoT library loaded", "version", v, "path", libPath)
			}
			if err := lib.Init(r.cfg.Xiaomi.Host, r.cfg.Xiaomi.ClientID, token); err != nil {
				r.log.Error("MIoT library init failed", "host", r.cfg.Xiaomi.Host, "err", err)
			}
			r.lib = lib
		}
	}

	// Ctx ties the upstream sessions to the runtime: shutdown cancels them
	// instead of hoping every subscriber gets closed.
	r.hub = hub.New(hub.Options{Logger: r.log, Ctx: r.ctx})
	if r.cfg.Stream.SharedTranscode {
		// The spawn function needs the hub, so the shared encoder hub is built
		// after it. It is off by default; when off, nothing in this file runs.
		r.tx = livetx.New(livetx.Options{Spawn: r.spawnSharedEncoder, Logger: r.log})
		r.log.Info("live: shared transcode enabled", "audio", r.cfg.Storage.Audio,
			"hint", "compatible viewers of one lens share a single encoder; incompatible requests stay independent")
	}
	if r.cfg.AI.Enabled {
		opt := r.aiConfig()
		if _, err := os.Stat(opt.ModelPath); err != nil {
			r.aiErr = "model not found: " + opt.ModelPath
			r.log.Warn("ai: model missing, detection disabled", "path", opt.ModelPath, "err", err)
		} else if err := ai.Init(opt.LibPath); err != nil {
			r.aiErr = err.Error()
			r.log.Warn("ai: runtime unavailable, detection disabled", "lib", opt.LibPath, "err", err)
		} else if det, err := ai.New(opt); err != nil {
			r.aiErr = err.Error()
			r.log.Warn("ai: detector unavailable, detection disabled", "err", err)
		} else {
			r.aiDet = det
			r.log.Info("ai: detection enabled", "model", opt.ModelPath, "runtime", ai.Version())
		}
	}
	// The baseline for "is this still the recordings volume?" is loaded from the
	// database before the first segment. It has to be the stored identity, not
	// whatever is mounted now: after a reboot with the wrong disk attached, a
	// fresh baseline would adopt it and record onto it.
	r.initStorageGuard(r.ctx)
	r.rec = recorder.NewManager(recorder.Options{
		Root:   r.cfg.Storage.RecordingsDir,
		Target: time.Duration(r.cfg.Storage.SegmentSec) * time.Second,
		// A hard ceiling on one file: the time target is only honoured at a
		// keyframe, so a camera that never sends an IDR would otherwise write
		// one file until the disk is full.
		MaxSegmentBytes: int64(r.cfg.Storage.MaxSegmentMB) << 20,
		Logger:          r.log,
		Audio:           r.cfg.Storage.Audio,
		AudioFor:        r.audioForLens,
		// Refuse to create a segment on a different filesystem than the one the
		// previous segments went to. Without this an unmounted volume silently
		// redirects a day of video onto the host's system disk.
		RootCheck: r.checkStorageRoot,
		OnSegment: func(info recorder.SegmentInfo) {
			r.persistSegment(info)
		},
	})

	if err := r.Reload(ctx); err != nil {
		return err
	}
	if r.cfg.MQTT.Enabled && r.cfg.MQTT.Broker != "" {
		b := mqttbridge.New(mqttbridge.Options{
			Broker:   r.cfg.MQTT.Broker,
			ClientID: r.cfg.MQTT.ClientID,
			Username: r.cfg.MQTT.Username,
			Password: r.cfg.MQTT.Password,
			Prefix:   r.cfg.MQTT.Prefix,
			Logger:   r.log,
		})
		if err := b.Start(); err != nil {
			r.log.Warn("mqtt: connect failed, bridge disabled", "broker", r.cfg.MQTT.Broker, "err", err)
		} else {
			r.mq = b
			r.publishDiscovery()
		}
	}
	r.wg.Add(1)
	go r.retentionLoop()
	r.wg.Add(1)
	go r.scheduleLoop()
	r.wg.Add(1)
	go r.hlsSweeper()
	r.wg.Add(1)
	go r.tokenLoop()
	r.wg.Add(1)
	go r.alertsLoop()
	// The backfill queue drains on its own: without this, work only moved while
	// somebody held an HTTP request open, so closing the browser stopped it and a
	// retry due at 03:00 waited for the next click.
	r.startFaceWorker()
	return nil
}

// publishDiscovery announces every enabled camera to Home Assistant.
func (r *Runtime) publishDiscovery() {
	if r.mq == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cams, err := r.st.ListCameras(ctx)
	if err != nil {
		return
	}
	for _, c := range cams {
		if !c.Enabled {
			continue
		}
		lenses, _ := r.st.ListLenses(ctx, c.ID)
		r.mq.Discover(mqttbridge.Camera{ID: c.ID, Name: c.Name, Model: c.Model, Channels: len(lenses)})
		r.mq.PublishLenses(c.ID, len(lenses))
	}
}

// Stop tears every session down and finalises open segments. The library can
// block inside a network call while a session is being closed, so the whole
// shutdown is time-boxed: losing a clean dlclose is better than hanging
// systemd until it SIGKILLs us.
func (r *Runtime) Stop() { r.stopOnce.Do(r.stop) }

// Stopping reports whether teardown has started. Background writers check it
// before touching the database so they do not race store.Close.
func (r *Runtime) Stopping() bool { return r.stopping.Load() }

func (r *Runtime) stop() {
	r.stopping.Store(true)
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Lock()
	runs := make([]*cameraRun, 0, len(r.cams))
	for _, c := range r.cams {
		runs = append(runs, c)
	}
	r.cams = make(map[string]*cameraRun)
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		r.closeAllHLS()
		for _, c := range runs {
			// Closing the subscriber ends consume(), which closes c.done.
			c.sub.Close()
		}
		if r.tx != nil {
			// Before the hub: a shared encoder holds a viewer subscription, and
			// stopping it first lets the hub see the subscriber go away.
			r.tx.Close()
		}
		if r.rec != nil {
			r.rec.Close()
		}
		if r.mq != nil {
			r.mq.Close()
		}
		if r.hub != nil {
			r.hub.Close()
		}
		r.wg.Wait()
		if r.aiDet != nil {
			r.aiDet.Close()
		}
	}()

	// The MIoT library joins its CS2 threads inside miot_camera_free and can
	// block for a long time when the network is unhappy. Segments are written as
	// crash-safe fMP4 fragments, so skipping the unload is safe and keeps
	// systemd restarts snappy. The writers themselves get a much longer budget:
	// cutting them off is what produced "database is closed" in the log.
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		r.log.Warn("shutdown timed out, exiting without unloading the library")
	}
}

// audioForLens answers "should this lens write an audio track". The switch in
// the config is the ceiling; what the camera really sends decides below it.
//
// RTSP used to be a flat "no" because the pull ran with -an. It now asks for the
// track, so the answer starts as "not yet" and flips to true the moment a real
// packet arrives (audioReporter). A camera that never sends sound therefore
// never gets a declared-but-empty track — the failure mode KJ-R12-003, where a
// player shows a silent audio stream for a video-only camera.
func (r *Runtime) audioForLens(lens string) bool {
	if !r.cfg.Storage.Audio {
		return false
	}
	r.audioMu.Lock()
	known, cap := r.audioCap[lens]
	r.audioMu.Unlock()
	if known {
		return cap
	}
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Second)
	defer cancel()
	// What the camera told us in an earlier run outranks the source kind: a
	// restart used to start every RTSP lens silent until the first packet
	// arrived, which left the first segment after a restart without sound.
	if v, err := r.st.CameraAudioOfLens(ctx, lens); err == nil {
		switch v {
		case store.AudioYes:
			r.rememberAudio(lens, true)
			return true
		case store.AudioNo:
			r.rememberAudio(lens, false)
			return false
		}
	}
	src, err := r.st.CameraSourceOfLens(ctx, lens)
	if err != nil {
		r.log.Warn("recorder: audio capability unknown, keeping the global switch", "lens", lens, "err", err)
		return true
	}
	// An RTSP lens is silent until proven otherwise: the recorder opens the
	// segment before the pull has had time to deliver a packet.
	if src == store.CameraSourceRTSP {
		return false
	}
	return true
}

// cameraAudio reports the learned audio capability of a camera, for the source
// that is about to be opened.
func (r *Runtime) cameraAudio(cameraID string) int {
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Second)
	defer cancel()
	rows, err := r.st.CameraAudio(ctx, cameraID)
	if err != nil {
		return store.AudioUnknown
	}
	return rows
}

// rememberAudio caches a capability for every lens of one camera.
func (r *Runtime) rememberAudio(lens string, ok bool) {
	r.audioMu.Lock()
	r.audioCap[lens] = ok
	r.audioMu.Unlock()
}

// audioReporter returns the callback an RTSP source calls once it has decoded
// its first audio packet. Every lens of that camera learns the answer, because
// the pull is per camera and the recorder decides per lens. The answer is also
// written to cameras.audio so the next start does not repeat the guess.
func (r *Runtime) audioReporter(cameraID string, lenses []string) func(bool) {
	return func(ok bool) {
		r.audioMu.Lock()
		for _, l := range lenses {
			r.audioCap[l] = ok
		}
		r.audioMu.Unlock()
		ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
		defer cancel()
		v := store.AudioNo
		if ok {
			v = store.AudioYes
		}
		if err := r.st.SetCameraAudio(ctx, cameraID, v); err != nil {
			r.log.Warn("rtsp: could not remember the audio capability", "camera", cameraID, "err", err)
		}
		r.log.Info("rtsp: audio capability learned", "lenses", len(lenses), "audio", ok)
	}
}

// Reload reconciles the running sessions with the database.
func (r *Runtime) Reload(ctx context.Context) error {
	if r.hub == nil {
		return nil
	}
	cams, err := r.st.ListCameras(ctx)
	if err != nil {
		return err
	}
	want := make(map[string]store.Camera, len(cams))
	for _, c := range cams {
		if c.Enabled {
			want[c.ID] = c
		}
	}

	r.mu.Lock()
	for id, run := range r.cams {
		if _, ok := want[id]; ok {
			continue
		}
		delete(r.cams, id)
		r.mu.Unlock()
		r.stopCamera(run)
		r.mu.Lock()
	}
	r.mu.Unlock()

	for id, c := range want {
		r.mu.Lock()
		_, running := r.cams[id]
		r.mu.Unlock()
		if running {
			continue
		}
		if err := r.startCamera(ctx, c); err != nil {
			r.log.Error("camera failed to start", "camera", id, "err", err)
		}
	}
	return nil
}

func (r *Runtime) startCamera(ctx context.Context, c store.Camera) error {
	// RTSP cameras bypass the MIoT library entirely; everything downstream
	// (hub, recorder, motion, AI, events) only ever sees frames.
	if c.Source != store.CameraSourceRTSP && r.lib == nil {
		return errors.New("MIoT library not loaded")
	}
	lenses, err := r.st.ListLenses(ctx, c.ID)
	if err != nil {
		return err
	}
	if len(lenses) == 0 {
		return fmt.Errorf("camera %s has no lenses", c.ID)
	}

	quality := uint8(3)
	audio := r.cfg.Storage.Audio
	var lensIDs []string
	detect := make(map[string]bool, len(lenses))
	overrides := make(map[string]LensOverrides, len(lenses))
	rawSettings := make(map[string]string, len(lenses))
	states := make(map[string]DetectionState, len(lenses))
	camDet := ParseCameraDetection(c.Settings)
	for _, l := range lenses {
		lensIDs = append(lensIDs, l.ID)
		if l.Quality > 0 && uint8(l.Quality) < quality {
			quality = uint8(l.Quality)
		}
		// Apply the persisted switches in both directions. The recorder treats
		// every lens as enabled by default, so a lens stored with record=false
		// has to be disabled here or it silently resumes recording after a
		// daemon restart.
		r.rec.SetLens(l.ID, l.Record && l.Enabled)
		r.rec.SetLensMode(l.ID, r.lensRecordMode(l.RecordMode))
		ov := ParseLensOverrides(l.Settings)
		overrides[l.ID] = ov
		rawSettings[l.ID] = l.Settings
		st := ResolveDetection(r.cfg.Motion.Enabled, r.cfg.AI.Enabled, camDet, ov)
		states[l.ID] = st
		// A lens can opt out of both detectors; that also frees its decoder. AI
		// sampling still needs the decoder when motion detection is off, so the
		// two switches are resolved independently here.
		if l.Detect && l.Enabled && (st.Motion || (st.AI && r.aiDet != nil)) {
			detect[l.ID] = true
		}
	}

	channels := c.Channels
	if channels <= 0 {
		channels = 1
	}
	if channels < len(lenses) {
		channels = len(lenses)
	}

	// Every reconnect must build a fresh session: the hub closes the upstream it
	// got, and a Source that has been closed cannot be reused.
	newSource := func() hub.Upstream {
		if c.Source == store.CameraSourceRTSP {
			return rtspsource.New(rtspsource.Config{
				URL:      c.Host,
				Lens:     lensIDs[0],
				Logger:   r.log,
				OnStatus: r.setCameraStatus(c.ID),
				// The pull asks for sound; the callback is what turns the
				// recorder's answer from "RTSP, so probably not" into fact.
				// A camera already known to be silent is not asked again: the
				// extra output would cost a second demux for nothing.
				Audio:   audio && r.cameraAudio(c.ID) != store.AudioNo,
				OnAudio: r.audioReporter(c.ID, lensIDs),
			})
		}
		// A camera imported from the account often has no LAN address at all: the
		// cloud knows it is on another network. The library cannot dial that, but
		// the MISS client can go out through the relay, so "auto" means MISS when
		// there is no address to try.
		addressless := strings.TrimSpace(c.Host) == ""
		if c.Source == store.CameraSourceMiss || (c.Source == store.CameraSourceAuto && addressless) {
			if cloud := r.missCloud(); cloud != nil {
				if addressless && c.Source != store.CameraSourceMiss {
					r.log.Info("miss: camera has no lan address, using the cloud path", "camera", c.ID)
				}
				missQuality := "hd"
				if quality <= 1 {
					missQuality = "sd"
				}
				// A thin link cannot carry the full frame at all, so ask the
				// camera itself for its small profile: less relay traffic, and
				// the picture arrives instead of piling up.
				if c.LowBandwidth || addressless {
					missQuality = "sd"
				}
				// The MISS client is the only one that can move the motor, and
				// the only one that works without a LAN address. For a camera we
				// can reach on the LAN it is still the newer path, so a session
				// that never produces a frame drops back to the library.
				miss := misssource.New(misssource.Config{
					Cloud:      cloud,
					Region:     r.cfg.Xiaomi.Region,
					DID:        c.DID,
					Model:      c.Model,
					IP:         c.Host,
					Channels:   channels,
					Quality:    missQuality,
					Transport:  c.Transport,
					Audio:      audio,
					LensPrefix: c.ID,
					OnStatus:   r.setCameraStatus(c.ID),
					Log:        r.log,
				})
				if addressless {
					// Falling back to the library here would only trade the
					// client's own backoff loop for a terminal "no local ip".
					return miss
				}
				return newEngineFallback(miss, r.miotSource(c, channels, quality, audio), r.log, c.ID)
			}
			r.log.Warn("miss: no account session, using the miot library", "camera", c.ID)
		}
		return r.miotSource(c, channels, quality, audio)
	}

	id := c.ID
	r.hub.Register(id, func() (hub.Upstream, error) { return newSource(), nil })

	sub, err := r.hub.Subscribe(id)
	if err != nil {
		r.hub.Unregister(id)
		return err
	}

	run := &cameraRun{id: id, sub: sub, lenses: lensIDs, motions: make(map[string]*lensMotion), ais: make(map[string]*lensAI), done: make(chan struct{})}
	for lensID := range detect {
		ov := overrides[lensID]
		st := states[lensID]
		withAI := r.aiDet != nil && st.AI
		m := r.startMotion(lensID, withAI, st.Motion, maskOf(ov.Exclude), ov, rawSettings[lensID])
		run.motions[lensID] = m
		if m.ai != nil {
			run.ais[lensID] = m.ai
		}
	}
	r.mu.Lock()
	r.cams[id] = run
	r.mu.Unlock()

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.consume(run)
	}()
	r.log.Info("camera started", "camera", id, "did", c.DID, "channels", channels, "lenses", len(lensIDs))
	return nil
}

// setCameraStatus returns a callback that records the connection state of one
// camera. Both sources report the same codes: 4 while frames flow, 0 when the
// session ends. Alerts treat anything but 4 as offline.
func (r *Runtime) setCameraStatus(id string) func(int) {
	return func(st int) {
		r.log.Info("camera status", "camera", id, "status", st)
		r.mu.Lock()
		if r.camStatus == nil {
			r.camStatus = make(map[string]int)
		}
		r.camStatus[id] = st
		r.mu.Unlock()
	}
}

func (r *Runtime) stopCamera(c *cameraRun) {
	c.sub.Close()
	r.hub.Unregister(c.id)
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
		r.log.Warn("camera pump did not finish in time", "camera", c.id)
	}
	for _, m := range c.motions {
		r.stopMotion(m)
	}
	r.log.Info("camera stopped", "camera", c.id)
}

// consume pumps hub events into the recorder until the subscriber closes.
func (r *Runtime) consume(c *cameraRun) {
	defer close(c.done)
	known := make(map[string]bool, len(c.lenses))
	for _, id := range c.lenses {
		known[id] = true
	}
	for {
		var ev hub.Event
		select {
		case <-c.sub.Done():
			// The subscriber was closed (camera reload/stop) or the hub dropped
			// it; either way this pump is finished.
			goto done
		case ev = <-c.sub.Events():
		}
		if ev.Reset {
			// The upstream reconnected: close this camera's open segments so
			// the next keyframe starts a clean file. Only this camera's: a
			// reconnect on one camera must not cut another camera's recording.
			for _, lens := range c.lenses {
				r.rec.ResetLens(lens)
			}
			continue
		}
		// Only lenses that exist in the database are recorded; anything else
		// (a firmware that reports extra channels) is ignored instead of
		// producing orphan segments.
		if !known[ev.Frame.Lens] {
			continue
		}
		r.rec.Write(ev.Frame)
		if ev.Frame.Audio {
			// The decoder in front of motion detection only understands video.
			continue
		}
		if m := c.motions[ev.Frame.Lens]; m != nil {
			m.ext.Write(ev.Frame.Data, ev.Frame.Keyframe)
		}
	}
done:
	if err := c.sub.Err(); err != nil && !errors.Is(err, context.Canceled) {
		r.log.Warn("camera subscriber ended", "camera", c.id, "err", err)
	}
}

func (r *Runtime) persistSegment(info recorder.SegmentInfo) {
	if info.Frames == 0 || info.Bytes == 0 {
		return
	}
	lensID := info.Lens
	if !strings.Contains(lensID, "#") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	seg := store.Segment{
		LensID:    lensID,
		Path:      info.Path,
		StartMS:   info.StartMS,
		EndMS:     info.EndMS,
		Keyframes: info.KeyTimes,
		Bytes:     info.Bytes,
		Codec:     info.Codec,
		Width:     info.Width,
		Height:    info.Height,
		Closed:    info.Closed,
		Error:     info.Error,
	}
	if _, err := r.st.InsertSegment(ctx, seg); err != nil {
		r.log.Warn("segment index insert failed", "path", info.Path, "err", err)
		return
	}
	if info.Error != "" {
		// The row is still inserted: the bytes on disk are playable up to the
		// point the flush failed, and dropping the index would make the file
		// look like an orphan. But the failure must be visible next to the row.
		r.log.Warn("segment stored with a write error",
			"lens", lensID, "path", info.Path, "err", info.Error)
	}
	// Events that fired while this segment was still open can be cut now.
	go r.cutPending(info.Lens, info.StartMS, info.EndMS)
}

// SetToken stores a new MIoT access token. The library only reads the token
// when a session is opened, and re-initialising it in place is unsafe (its CS2
// threads outlive the handshake), so the process restarts instead.
func (r *Runtime) SetToken(ctx context.Context, token string) error {
	if token == "" {
		return fmt.Errorf("access token is empty")
	}
	r.mu.Lock()
	cred := credentials{
		Token: token, Refresh: r.refreshToken, Device: r.tokenDevice,
		PassToken: r.passToken, UserID: r.tokenUserID, Expires: r.tokenExpires,
	}
	r.mu.Unlock()
	r.apply(ctx, cred)
	r.restartSoon("token installed")
	return nil
}

// Stats exposes hub state for /api/system/info.
func (r *Runtime) Stats() []hub.Stats {
	if r.hub == nil {
		return nil
	}
	return r.hub.Stats()
}

// RecorderStats exposes recorder state.
func (r *Runtime) RecorderStats() []recorder.RecorderStats {
	if r.rec == nil {
		return nil
	}
	return r.rec.Stats()
}

// SetLensRecording flips the recording switch at runtime.
func (r *Runtime) SetLensRecording(lensID string, on bool) {
	if r.rec != nil {
		r.rec.SetLens(lensID, on)
	}
}

// SetLensRecordMode switches one lens between continuous and motion recording.
func (r *Runtime) SetLensRecordMode(lensID, mode string) {
	if r.rec != nil {
		r.rec.SetLensMode(lensID, r.lensRecordMode(mode))
	}
}

// lensRecordMode resolves the per-lens mode against the global default.
func (r *Runtime) lensRecordMode(lensMode string) string {
	if lensMode != "" {
		return recorder.NormalizeMode(lensMode)
	}
	return recorder.NormalizeMode(r.cfg.Storage.RecordMode)
}

// NoteMotion tells the recorder that something moved in front of a lens. Motion
// mode uses it to open and close segments.
func (r *Runtime) NoteMotion(lensID string, at time.Time) {
	if r.rec != nil {
		r.rec.NoteMotion(lensID, at)
	}
}

// ApplyConfig swaps in a new configuration and restarts every camera session so
// the detectors pick up new thresholds. Segment length is fixed when the
// recorder is built, so changing it needs a daemon restart.
func (r *Runtime) ApplyConfig(ctx context.Context, cfg config.Config) error {
	r.mu.Lock()
	r.cfg = cfg
	r.mu.Unlock()
	// Do not tear the camera sessions down and reopen them in the same process:
	// the MIoT library's CS2 threads outlive miot_camera_free(), and re-opening a
	// camera right after closing one has crashed the process (SIGSEGV inside the
	// library). A clean exit + systemd restart is slower by a second or two but
	// cannot corrupt the session state, and it picks up every setting at once —
	// including the ones that are read only at startup.
	r.restartSoon("settings changed")
	return nil
}

// retentionLoop deletes expired segments and keeps the volume under the water
// mark.
func (r *Runtime) retentionLoop() {
	defer r.wg.Done()
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	tick := 0
	reconciled := false
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
			r.enforceRetention()
			// Hourly housekeeping: the segments/events tables are churned by
			// deletes, and SQLite only reuses those pages after a checkpoint.
			tick++
			// Adopt recording files the index never learned about (a failed
			// INSERT used to leave them invisible to playback and retention).
			// First sweep waits one tick so startup is not competing with it.
			if !reconciled || tick%12 == 0 {
				reconciled = true
				rctx, rcancel := context.WithTimeout(r.ctx, 3*time.Minute)
				if _, err := r.ReconcileRecordings(rctx, false); err != nil {
					r.log.Warn("recordings reconcile failed", "err", err)
				}
				rcancel()
			}
			if tick%12 == 0 {
				// Archive before retention so a segment that is about to age out
				// still gets its copy when archive_after_days < retain_days.
				r.archiveLoopTick(r.ctx)
				ctx, cancel := context.WithTimeout(r.ctx, time.Minute)
				if err := r.st.Maintain(ctx); err != nil {
					r.log.Warn("store maintenance failed", "err", err)
				}
				// Sessions pile up every time a client logs in; expired rows are
				// dead weight and show up in the "登录设备" list.
				if n, err := r.st.DeleteExpiredTokens(ctx, time.Now().UnixMilli()); err != nil {
					r.log.Warn("token prune failed", "err", err)
				} else if n > 0 {
					r.log.Info("tokens pruned", "count", n)
				}
				cancel()
				r.sweepCache(r.ctx)
				// Events whose clip never got cut (restart, unindexed segment)
				// would otherwise stay without a downloadable slice forever.
				bctx, bcancel := context.WithTimeout(r.ctx, 2*time.Minute)
				r.backfillRecent(bctx)
				bcancel()
			}
		}
	}
}

func (r *Runtime) enforceRetention() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	r.enforceEventRetention(ctx)

	if days := r.cfg.Storage.RetainDays; days > 0 {
		cut := time.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
		segs, err := r.st.SegmentsBefore(ctx, cut, 500)
		if err != nil {
			r.log.Warn("retention query failed", "err", err)
		}
		for _, seg := range segs {
			r.removeSegment(ctx, seg)
		}
	}

	for i := 0; i < 20; i++ {
		free, total := diskFree(r.cfg.Storage.RecordingsDir)
		if total == 0 {
			return
		}
		usedPct := 100 - int(free*100/total)
		minFree := uint64(r.cfg.Storage.MinFreeGB) * 1024 * 1024 * 1024
		if usedPct < r.cfg.Storage.WaterPercent && free > minFree {
			return
		}
		segs, err := r.st.OldestSegments(ctx, 20)
		if err != nil || len(segs) == 0 {
			return
		}
		for _, seg := range segs {
			r.removeSegment(ctx, seg)
		}
	}
}

// removeSegment deletes the index row first and the file second. The other
// order leaves a row pointing at a file that is gone whenever the process dies
// in between - which is exactly the drift measured in a long-running install
// (thousands of rows, no files) - and a playback that 404s is worse than an
// invisible file the next reconcile can index again.
func (r *Runtime) removeSegment(ctx context.Context, seg store.Segment) {
	if _, err := r.st.DeleteSegment(ctx, seg.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		r.log.Warn("segment row removal failed", "id", seg.ID, "err", err)
		return
	}
	if err := os.Remove(seg.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		r.log.Warn("segment file removal failed", "path", seg.Path, "err", err)
	}
}
