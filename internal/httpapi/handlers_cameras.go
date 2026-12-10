package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kanjia/internal/ai"
	"kanjia/internal/config"
	"kanjia/internal/hub"
	"kanjia/internal/recorder"
	"kanjia/internal/runtime"
	"kanjia/internal/source/rtspsource"
	"kanjia/internal/store"
	"kanjia/internal/xiaomi/login"
)

// lensPipeline resolves whether a lens should be decoding at all. The lens
// master switch (detect) and its enabled flag come first; only then do the
// three detection layers (lens 鈫?camera 鈫?global) decide motion and AI.
func lensPipeline(cfg config.Config, lens store.Lens, camSettings string) (motion, ai bool) {
	st := runtime.ResolveDetection(cfg.Motion.Enabled, cfg.AI.Enabled,
		runtime.ParseCameraDetection(camSettings), runtime.ParseLensOverrides(lens.Settings))
	on := lens.Detect && lens.Enabled
	return on && st.Motion, on && st.AI
}

// Live is the running side of the daemon (implemented by internal/runtime).
type Live interface {
	Reload(ctx context.Context) error
	RestartCamera(ctx context.Context, cameraID string)
	SetLensDetection(ctx context.Context, lensID string, motion, ai bool, settings string)
	SetLensRecording(lensID string, on bool)
	SetLensRecordMode(lensID, mode string)
	// ArchiveNow copies or moves old segments to storage.archive_dir and
	// reports what the pass did.
	ArchiveNow(ctx context.Context) (runtime.ArchiveReport, error)
	// WebRTCAnswer negotiates a low-latency viewer for one lens.
	WebRTCAnswer(ctx context.Context, lens, offer string, height int) (string, error)
	WebRTCViewers() map[string]int
	SetToken(ctx context.Context, token string) error
	SetTokenInfo(ctx context.Context, token, refresh string, expires time.Time) error
	SetRefreshToken(ctx context.Context, refresh string) error
	SetPassToken(ctx context.Context, pass string, userID int64) error
	SendTestNotification(ctx context.Context, target string) error
	ForceRefresh(ctx context.Context) (runtime.TokenStatus, error)
	StartLogin(ctx context.Context) (login.Snapshot, error)
	LoginStatus(ctx context.Context) (login.Snapshot, error)
	LoginQR() []byte
	CancelLogin()
	TokenStatus() runtime.TokenStatus
	Stats() []hub.Stats
	RecorderStats() []recorder.RecorderStats
	MotionStats() []runtime.MotionStat
	// CameraStatuses reports the last MIoT status code per camera, for alerts
	// and for /metrics.
	CameraStatuses() map[string]int
	// Disks lists the physical disks and their SMART verdict.
	Disks(ctx context.Context) []runtime.Disk
	SmartctlAvailable() bool
	// SuggestForPerson ranks unnamed candidates against one person, and
	// EnrollCandidates adds the ones the operator picked.
	SuggestForPerson(ctx context.Context, personID int64, limit int) ([]runtime.Suggestion, error)
	EnrollCandidates(ctx context.Context, personID int64, ids []int64) (int, []string)
	// LabelCandidate records the operator's verdict on one candidate: a person
	// id enrols it, 0 marks it as nobody in the library.
	LabelCandidate(ctx context.Context, candidateID, personID int64) error
	// ClusterUnknown groups unnamed candidates that look like one person, so a
	// new face can be created from a dozen crops at once.
	ClusterUnknown(ctx context.Context, minSize int, threshold float64) ([]runtime.FaceCluster, error)
	PreviewJPEG(lens string) ([]byte, error)
	AIStatus() runtime.AIStatus
	DetectPreview(ctx context.Context, lens string) ([]ai.Detection, []byte, int64, error)
	LiveMP4(ctx context.Context, lens string, w io.Writer, opt runtime.LiveOptions) error
	SetLensZones(lensID string, rects [][4]float64)
	// LensZoneMask reports the exclusion bits a running lens detector holds.
	LensZoneMask(lensID string) (uint64, bool)
	SetLensOverrides(lensID, settings string)
	EffectiveLens(settings string) (threshold float64, cooldownSec int, source string)
	HLSFile(lens, name string, p runtime.HLSProfile) (string, error)
	// ThumbStrip builds the preview band the playback timeline paints under
	// itself: N frames sampled across one span, as a single JPEG.
	ThumbStrip(ctx context.Context, spec runtime.StripSpec) (runtime.Strip, error)
	// PTZ talks to the MIoT cloud; XiaomiDevices borrows the same session to
	// list the account's cameras for the import picker.
	PTZCapabilities(ctx context.Context, lensID string) (runtime.PTZCapabilities, error)
	PTZ(ctx context.Context, lensID string, req runtime.PTZRequest) error
	XiaomiDevices(ctx context.Context) ([]runtime.XiaomiDevice, error)
	StreamPlayback(ctx context.Context, segID int64, w io.Writer, opt runtime.PlayOptions) error
	CacheUsage() (runtime.CacheUsage, error)
	PurgeCache(ctx context.Context, dryRun bool) (runtime.CachePurge, error)
	PlanExport(ctx context.Context, lens string, from, to int64) (runtime.ExportPlan, error)
	ExportMP4(ctx context.Context, lens string, from, to int64, w io.Writer) (runtime.ExportPlan, error)
	Encoder() runtime.EncoderInfo
	ApplyConfig(ctx context.Context, cfg config.Config) error
	// Face library: enrollment, a dry-run probe and the status shown in the UI.
	EnrollFace(ctx context.Context, personID int64, img []byte, source string) (store.FaceRecord, error)
	TestFace(ctx context.Context, img []byte) ([]runtime.FaceProbe, error)
	ScanEventFaces(ctx context.Context, eventID int64) (int, error)
	ScanRecentFaces(ctx context.Context, max int) (stored, scanned int, err error)
	ScanNativeFaces(ctx context.Context, hours, limit int) (runtime.NativeScanResult, error)
	RetryFaceScanFailures(ctx context.Context, hours int, reasons []string) (int64, error)
	// PauseFaceScan stops the background consumer from starting new events;
	// ResumeFaceScan lets it continue. They are the operator's brake, not a
	// cancel: the event in flight is finished so a healthy recording does not
	// spend a retry.
	PauseFaceScan()
	ResumeFaceScan()
	CancelFaceScan(ctx context.Context, hours int) (int64, error)
	RebuildFaces(ctx context.Context) (runtime.RebuildReport, error)
	// ReconcileFaceFiles surveys data/faces against every row that references
	// it. Read-only: it reports orphans and missing files, it never deletes.
	ReconcileFaceFiles(ctx context.Context) (runtime.FaceFilesReport, error)
	// AdoptFaceModelIdentity confirms that the model file on disk produced the
	// vectors that predate fingerprints.
	AdoptFaceModelIdentity(ctx context.Context) (int64, error)
	EnrollFromCandidate(ctx context.Context, candidateID, personID int64) (store.FaceRecord, error)
	CalibrateFaces(ctx context.Context) (runtime.Calibration, error)
	ReconcileRecordings(ctx context.Context, dryRun bool) (runtime.ReconcileReport, error)
	LastReconcile() *runtime.ReconcileReport
	BackfillClips(ctx context.Context, limit int, dryRun bool) (runtime.BackfillReport, error)
	// Alerts: the operational watchdog (offline cameras, disk, record gaps).
	Alerts(ctx context.Context, open bool, limit int) ([]store.Alert, error)
	AckAlert(ctx context.Context, id int64) error
	PatrolStorage(ctx context.Context, days int) (runtime.PatrolReport, error)
	FaceStatus(ctx context.Context) runtime.FaceStatus
	MediaHealth(ctx context.Context) runtime.MediaHealthReport
	ResetFaceEngine()
	// RefreshPlans re-evaluates the weekly schedules after a CRUD so the new
	// window takes effect immediately instead of on the next 30s tick.
	RefreshPlans()
	// RestartService asks systemd to bring the daemon back up. It is used after
	// a restore, where the process must reopen a database it just replaced.
	RestartService(reason string)
	// SubscribeEvents opens a stream of newly stored events and alerts for the
	// SSE endpoint. The second return value releases the subscription.
	SubscribeEvents() (<-chan runtime.EventNote, func())
	// EventStreamCount reports how many streams are open, for /metrics.
	EventStreamCount() int
}

// ---------- cameras ----------

type cameraPayload struct {
	Name      string                  `json:"name"`
	Model     string                  `json:"model"`
	DID       string                  `json:"did"`
	Host      string                  `json:"host"`
	Source    string                  `json:"source"`
	Transport string                  `json:"transport"`
	// LowBandwidth is a pointer so "absent" keeps the stored value: the camera
	// dialog only sends the fields it changed.
	LowBandwidth *bool                   `json:"low_bandwidth"`
	Channels     int                     `json:"channels"`
	Enabled      *bool                   `json:"enabled"`
	Quality      int                     `json:"quality"`
	Detection    *cameraDetectionPayload `json:"detection"`
}

// cameraDetectionPayload is the camera-level detection switch block. Each
// field tracks whether it was present so an explicit JSON null can clear the
// override back to "inherit" while an absent key leaves the stored value alone.
type cameraDetectionPayload struct {
	Motion detectionValue `json:"motion"`
	AI     detectionValue `json:"ai"`
}

type detectionValue struct {
	Set   bool
	Value *bool
}

func (d *detectionValue) UnmarshalJSON(b []byte) error {
	d.Set = true
	if string(b) == "null" {
		d.Value = nil
		return nil
	}
	var v bool
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	d.Value = &v
	return nil
}

// mergeCameraDetection rewrites only the detect.motion/detect.ai keys of a
// camera settings blob, keeping every other key intact. A null value deletes
// the key so the lens inherits the global setting again.
func mergeCameraDetection(settings string, d *cameraDetectionPayload) string {
	if d == nil {
		return settings
	}
	root := map[string]json.RawMessage{}
	if strings.TrimSpace(settings) != "" {
		_ = json.Unmarshal([]byte(settings), &root)
	}
	if root == nil {
		root = map[string]json.RawMessage{}
	}
	detect := map[string]json.RawMessage{}
	if v, ok := root["detect"]; ok {
		_ = json.Unmarshal(v, &detect)
	}
	if detect == nil {
		detect = map[string]json.RawMessage{}
	}
	apply := func(key string, dv detectionValue) {
		if !dv.Set {
			return
		}
		if dv.Value == nil {
			delete(detect, key)
			return
		}
		b, _ := json.Marshal(*dv.Value)
		detect[key] = b
	}
	apply("motion", d.Motion)
	apply("ai", d.AI)
	if len(detect) == 0 {
		delete(root, "detect")
	} else {
		b, _ := json.Marshal(detect)
		root["detect"] = b
	}
	out, _ := json.Marshal(root)
	return string(out)
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *Server) handleListCameras(w http.ResponseWriter, r *http.Request) {
	cams, err := s.d.Store.ListCameras(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	lenses, err := s.d.Store.ListLenses(r.Context(), "")
	if err != nil {
		writeErr(w, err)
		return
	}
	byCam := make(map[string][]store.Lens, len(cams))
	for _, l := range lenses {
		byCam[l.CameraID] = append(byCam[l.CameraID], l)
	}
	type item struct {
		store.Camera
		Lenses []store.Lens `json:"lenses"`
	}
	out := make([]item, 0, len(cams))
	for _, c := range cams {
		out = append(out, item{Camera: c, Lenses: byCam[c.ID]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": out, "live": s.liveStats()})
}

func (s *Server) liveStats() []hub.Stats {
	if s.d.Live == nil {
		return nil
	}
	return s.d.Live.Stats()
}

func (s *Server) handleCreateCamera(w http.ResponseWriter, r *http.Request) {
	var p cameraPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(p.Name) == "" {
		writeErr(w, errBadRequest("name is required"))
		return
	}
	rtsp := p.Source == store.CameraSourceRTSP
	var probe rtspsource.Info
	if rtsp {
		url := strings.TrimSpace(p.Host)
		if !strings.HasPrefix(url, "rtsp://") && !strings.HasPrefix(url, "rtsps://") {
			writeErr(w, errBadRequest("host must be an rtsp:// or rtsps:// URL"))
			return
		}
		// Probing here is the difference between "added" and "added and works":
		// a typo in the path or a wrong pass shows up now, with a reason,
		// instead of an endless reconnect loop in the log.
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		info, err := rtspsource.Probe(ctx, "ffprobe", url)
		cancel()
		if err != nil {
			writeErr(w, errBadRequest("cannot open this stream: "+err.Error()))
			return
		}
		probe = info
		p.Host = url
		p.Channels = 1
		p.DID = ""
	} else if strings.TrimSpace(p.DID) == "" {
		writeErr(w, errBadRequest("name and did are required"))
		return
	}
	if p.Channels <= 0 {
		p.Channels = 1
	}
	if p.Channels > 4 {
		writeErr(w, errBadRequest("channels must be 1..4"))
		return
	}
	enabled := true
	if p.Enabled != nil {
		enabled = *p.Enabled
	}
	quality := p.Quality
	if quality <= 0 || quality > 3 {
		quality = 3
	}

	cam := store.Camera{
		ID:           newID(),
		Name:         p.Name,
		Model:        p.Model,
		DID:          p.DID,
		Host:         p.Host,
		Source:       p.Source,
		Transport:    p.Transport,
		LowBandwidth: p.LowBandwidth != nil && *p.LowBandwidth,
		Channels:     p.Channels,
		Enabled:      enabled,
	}
	if p.Detection != nil {
		cam.Settings = mergeCameraDetection("", p.Detection)
	}
	if err := s.d.Store.PutCamera(r.Context(), cam); err != nil {
		writeErr(w, err)
		return
	}
	for ch := 1; ch <= p.Channels; ch++ {
		lens := store.Lens{
			ID:       fmt.Sprintf("%s#%d", cam.ID, ch),
			CameraID: cam.ID,
			Channel:  ch,
			Role:     roleFor(ch),
			Name:     fmt.Sprintf("%s 闀滃ご%d", p.Name, ch),
			Quality:  quality,
			Record:   true,
			Detect:   true,
			Enabled:  true,
		}
		if err := s.d.Store.PutLens(r.Context(), lens); err != nil {
			writeErr(w, err)
			return
		}
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "camera.create", cam.ID+" "+cam.Name, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	s.reload(r.Context())
	if rtsp {
		// Hand back what the probe saw so the caller can confirm it is the
		// stream it meant to add (wrong channel, wrong resolution).
		writeJSON(w, http.StatusCreated, map[string]any{
			"camera": cam,
			"stream": map[string]any{
				"codec":  probe.Codec.String(),
				"width":  probe.Width,
				"height": probe.Height,
				"fps":    probe.FPS,
			},
		})
		return
	}
	writeJSON(w, http.StatusCreated, cam)
}

func roleFor(ch int) string {
	if ch <= 1 {
		return "main"
	}
	return "sub"
}

func (s *Server) handleUpdateCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cam, err := s.d.Store.GetCamera(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	var p cameraPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if p.Name != "" {
		cam.Name = p.Name
	}
	if p.Model != "" {
		cam.Model = p.Model
	}
	if p.DID != "" {
		cam.DID = p.DID
	}
	if p.Host != "" {
		cam.Host = p.Host
	}
	srcChanged := p.Source != "" && p.Source != cam.Source
	if p.Source != "" {
		cam.Source = p.Source
	}
	if p.Transport != "" {
		switch p.Transport {
		case store.CameraTransportAuto, store.CameraTransportLAN, store.CameraTransportWAN:
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "bad_transport",
				"message": "transport must be auto, lan or wan",
			})
			return
		}
		if p.Transport != cam.Transport {
			srcChanged = true
			cam.Transport = p.Transport
		}
	}
	if p.LowBandwidth != nil {
		// Only affects what the live pipeline does on the next viewer, so the
		// session does not have to be rebuilt.
		cam.LowBandwidth = *p.LowBandwidth
	}
	if p.Enabled != nil {
		cam.Enabled = *p.Enabled
	}
	if p.Detection != nil {
		cam.Settings = mergeCameraDetection(cam.Settings, p.Detection)
	}
	if err := s.d.Store.PutCamera(r.Context(), cam); err != nil {
		writeErr(w, err)
		return
	}
	if p.Detection != nil && s.d.Live != nil {
		// Camera-level detect switches resolve per lens (lens 鈫?camera 鈫?global)
		// and are applied by swapping each lens pipeline, not by restarting the
		// camera session.
		if lenses, err := s.d.Store.ListLenses(r.Context(), cam.ID); err == nil {
			for _, l := range lenses {
				motion, ai := lensPipeline(s.d.Cfg, l, cam.Settings)
				s.d.Live.SetLensDetection(r.Context(), l.ID, motion, ai, l.Settings)
			}
		}
	}
	// Quality is a per-lens streaming tier: apply it to every lens and restart
	// the camera so the upstream session picks the new tier up.
	if p.Quality >= 1 && p.Quality <= 3 {
		lenses, err := s.d.Store.ListLenses(r.Context(), cam.ID)
		if err != nil {
			writeErr(w, err)
			return
		}
		for _, l := range lenses {
			if err := s.d.Store.UpdateLensQuality(r.Context(), l.ID, p.Quality); err != nil {
				writeErr(w, err)
				return
			}
		}
		if s.d.Live != nil && cam.Enabled {
			s.d.Live.RestartCamera(r.Context(), cam.ID)
		}
	}
	// The source and the transport decide the whole upstream stack (miot library
	// / MISS / RTSP, LAN or cloud relay), so they cannot be applied in place: the
	// camera session has to be rebuilt.
	if srcChanged && s.d.Live != nil && cam.Enabled {
		s.d.Live.RestartCamera(r.Context(), cam.ID)
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "camera.update", cam.ID, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	s.reload(r.Context())
	writeJSON(w, http.StatusOK, cam)
}

func (s *Server) handleDeleteCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetCamera(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	// The lens ids have to be read before the camera row goes away: the cascade
	// takes the lenses with it, and with them the only way to find the alerts
	// they left open.
	lenses, err := s.d.Store.ListLenses(r.Context(), id)
	if err != nil {
		// A failed read is not evidence that the camera has no lenses, so the
		// delete still goes ahead; only the lens cleanup below is skipped.
		s.d.Log.Warn("camera: list lenses before delete", "camera", id, "err", err)
		lenses = nil
	}
	if err := s.d.Store.DeleteCamera(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	s.resolveDeletedSubjectAlerts(r.Context(), id, lenses)
	_ = s.d.Store.Audit(r.Context(), "admin", "camera.delete", id, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	s.reload(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// resolveDeletedSubjectAlerts closes the alerts a deleted camera can never clear
// on its own: its camera_offline alert, and the record_gap alert of every lens it
// owned. The alert loop only walks cameras that still exist, so without this an
// open row stays open forever (KJ-R09-002).
//
// The note says the subject was deleted because that is what happened: a delete
// is neither "temporarily offline" nor "the read failed", and neither of those
// would be true in the history this leaves behind.
func (s *Server) resolveDeletedSubjectAlerts(ctx context.Context, cameraID string, lenses []store.Lens) {
	nowMS := time.Now().UnixMilli()
	const note = "subject_deleted"
	rows, err := s.d.Store.ResolveAlertsForSubject(ctx, runtime.AlertCameraOffline, cameraID, nowMS, note)
	if err != nil {
		s.d.Log.Warn("camera: resolve offline alert", "camera", cameraID, "err", err)
	}
	for _, l := range lenses {
		n, err := s.d.Store.ResolveAlertsForSubject(ctx, runtime.AlertRecordGap, l.ID, nowMS, note)
		if err != nil {
			s.d.Log.Warn("camera: resolve lens alert", "lens", l.ID, "err", err)
			continue
		}
		rows += n
	}
	if rows > 0 {
		s.d.Log.Info("camera: closed alerts for deleted subject",
			"camera", cameraID, "lenses", len(lenses), "rows", rows, "note", note)
	}
}

func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	if err := s.reloadErr(r.Context()); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "live": s.liveStats()})
}

func (s *Server) reload(ctx context.Context) {
	_ = s.reloadErr(ctx)
}

func (s *Server) reloadErr(ctx context.Context) error {
	if s.d.Live == nil {
		return nil
	}
	return s.d.Live.Reload(ctx)
}

// ---------- lenses ----------

type lensPatch struct {
	Record     *bool   `json:"record"`
	RecordMode *string `json:"record_mode"`
	Detect     *bool   `json:"detect"`
	Enabled    *bool   `json:"enabled"`
	Name       string  `json:"name"`
	Quality    *int    `json:"quality"`
}

func (s *Server) handlePatchLens(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lens, err := s.d.Store.GetLens(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	var p lensPatch
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if p.Name != "" {
		lens.Name = p.Name
	}
	if p.Quality != nil && *p.Quality > 0 && *p.Quality <= 3 {
		lens.Quality = *p.Quality
	}
	if p.RecordMode != nil {
		if !recorder.ValidMode(*p.RecordMode) {
			writeErr(w, errBadRequest("record_mode 必须是 continuous 或 motion"))
			return
		}
		lens.RecordMode = *p.RecordMode
		if err := s.d.Store.SetLensRecordMode(r.Context(), id, *p.RecordMode); err != nil {
			writeErr(w, err)
			return
		}
		if s.d.Live != nil {
			s.d.Live.SetLensRecordMode(id, *p.RecordMode)
		}
	}
	if err := s.d.Store.SetLensFlags(r.Context(), id, p.Record, p.Detect); err != nil {
		writeErr(w, err)
		return
	}
	// SetLensFlags writes straight to the row, so mirror the change onto the
	// struct we loaded; otherwise the detection block below resolves the old
	// flag and the toggle lands one request late.
	if p.Record != nil {
		lens.Record = *p.Record
	}
	if p.Detect != nil {
		lens.Detect = *p.Detect
	}
	if p.Enabled != nil {
		lens.Enabled = *p.Enabled
	}
	if p.Name != "" || p.Quality != nil || p.Enabled != nil {
		if err := s.d.Store.PutLens(r.Context(), lens); err != nil {
			writeErr(w, err)
			return
		}
	}
	if p.Record != nil && s.d.Live != nil {
		s.d.Live.SetLensRecording(id, *p.Record)
	}
	if s.d.Live != nil {
		if p.Detect != nil {
			// Detection only rebuilds the lens pipeline; the camera session keeps
			// running, because closing and reopening a MIoT session in-process
			// crashes the library.
			cam, err := s.d.Store.GetCamera(r.Context(), lens.CameraID)
			if err == nil {
				motion, ai := lensPipeline(s.d.Cfg, lens, cam.Settings)
				s.d.Live.SetLensDetection(r.Context(), lens.ID, motion, ai, lens.Settings)
			}
		}
		if p.Enabled != nil || p.Quality != nil {
			// The stream tier and the enabled flag live inside the camera session.
			if camID, _, ok := strings.Cut(id, "#"); ok {
				s.d.Live.RestartCamera(r.Context(), camID)
			}
		}
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "lens.update", id, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	updated, err := s.d.Store.GetLens(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// ---------- xiaomi credentials ----------

type tokenPayload struct {
	Token        string `json:"token"`
	RefreshToken string `json:"refresh_token"`
	PassToken    string `json:"pass_token"`
	UserID       int64  `json:"user_id"`
	ExpiresIn    int    `json:"expires_in"`
}

func (s *Server) handleSetToken(w http.ResponseWriter, r *http.Request) {
	var p tokenPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if len(p.PassToken) >= 20 {
		// Account-level login: mint our own chain without asking the operator to
		// scan anything. The passToken is the cookie micam already uses.
		if s.d.Live == nil {
			writeErr(w, errBadRequest("runtime is not available"))
			return
		}
		if err := s.d.Live.SetPassToken(r.Context(), p.PassToken, p.UserID); err != nil {
			writeErr(w, errBadRequest(err.Error()))
			return
		}
		_ = s.d.Store.Audit(r.Context(), "admin", "xiaomi.pass_token", "minted", clientIP(r, s.d.Cfg.HTTP.TrustProxy))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "minted": true})
		return
	}
	if len(p.Token) < 20 && len(p.RefreshToken) < 20 {
		writeErr(w, errBadRequest("token looks too short"))
		return
	}
	if len(p.Token) < 20 && s.d.Live != nil {
		// Refresh-token-only update: exchange it right away so the operator gets
		// immediate feedback instead of waiting for the 30-minute check.
		if err := s.d.Live.SetRefreshToken(r.Context(), p.RefreshToken); err != nil {
			writeErr(w, errBadRequest(err.Error()))
			return
		}
		_ = s.d.Store.Audit(r.Context(), "admin", "xiaomi.refresh_token", "updated", clientIP(r, s.d.Cfg.HTTP.TrustProxy))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "refreshed": true})
		return
	}
	expires := time.Time{}
	if p.ExpiresIn > 0 {
		expires = time.Now().Add(time.Duration(p.ExpiresIn) * time.Second)
	}
	if s.d.Live != nil {
		if err := s.d.Live.SetTokenInfo(r.Context(), p.Token, p.RefreshToken, expires); err != nil {
			writeErr(w, err)
			return
		}
	} else if err := s.d.Store.SetSetting(r.Context(), "xiaomi.token", p.Token); err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "xiaomi.token", "updated", clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleTokenStatus reports credential health (expiry, refresh availability).
func (s *Server) handleTokenStatus(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeJSON(w, http.StatusOK, runtime.TokenStatus{})
		return
	}
	writeJSON(w, http.StatusOK, s.d.Live.TokenStatus())
}

// handleTokenRefresh forces one renewal round-trip so an operator can prove the
// stored refresh token is still alive.
func (s *Server) handleTokenRefresh(w http.ResponseWriter, r *http.Request) {
	if s.d.Live == nil {
		writeErr(w, errBadRequest("runtime is not available"))
		return
	}
	st, err := s.d.Live.ForceRefresh(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "xiaomi.refresh", "ok", clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
}

// ---------- recordings ----------

func (s *Server) handleListRecordings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	segs, err := s.d.Store.ListSegments(r.Context(), store.SegmentRange{
		LensID: q.Get("lens"), FromMS: from, ToMS: to, Limit: limit,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"segments": segs})
}

type span struct {
	StartMS int64 `json:"start_ms"`
	EndMS   int64 `json:"end_ms"`
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	segs, err := s.d.Store.ListSegments(r.Context(), store.SegmentRange{
		LensID: q.Get("lens"), FromMS: from, ToMS: to, Limit: limit,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	// segments come newest first; merge gaps smaller than five minutes
	const mergeGap = 5 * 60 * 1000
	spans := make([]span, 0, len(segs))
	for i := len(segs) - 1; i >= 0; i-- {
		seg := segs[i]
		if n := len(spans); n > 0 && seg.StartMS-spans[n-1].EndMS <= mergeGap {
			if seg.EndMS > spans[n-1].EndMS {
				spans[n-1].EndMS = seg.EndMS
			}
			continue
		}
		spans = append(spans, span{StartMS: seg.StartMS, EndMS: seg.EndMS})
	}
	writeJSON(w, http.StatusOK, map[string]any{"spans": spans, "segments": len(segs)})
}

func (s *Server) handleDeleteRecording(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, errBadRequest("bad segment id"))
		return
	}
	path, err := s.d.Store.DeleteSegment(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := removeFile(path); err != nil {
		s.d.Log.Warn("segment file removal failed", "path", path, "err", err)
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "segment.delete", path, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleBulkDeleteRecordings(w http.ResponseWriter, r *http.Request) {
	var p struct {
		IDs []int64 `json:"ids"`
	}
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if len(p.IDs) == 0 {
		writeErr(w, errBadRequest("ids is required"))
		return
	}
	if len(p.IDs) > 200 {
		writeErr(w, errBadRequest("at most 200 ids per request"))
		return
	}
	deleted := 0
	failed := 0
	for _, id := range p.IDs {
		path, err := s.d.Store.DeleteSegment(r.Context(), id)
		if err != nil {
			failed++
			continue
		}
		if err := removeFile(path); err != nil {
			s.d.Log.Warn("segment file removal failed", "path", path, "err", err)
		}
		deleted++
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "segment.delete", fmt.Sprintf("bulk %d", deleted), clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted, "failed": failed})
}

func (s *Server) handleSegmentStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.Store.SegmentUsage(r.Context(), r.URL.Query().Get("lens"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
