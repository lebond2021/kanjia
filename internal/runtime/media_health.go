package runtime

import (
	"context"
	"time"

	"kanjia/internal/recorder"
)

// MediaHealth is what the operator page needs to answer one question per camera:
// is this camera actually delivering video, and if not, at which stage did it
// stop? The old status was a single int that said "online" as soon as a session
// existed, which is exactly the case where the picture is black.
type MediaHealth struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Source    string `json:"source"`
	Transport string `json:"transport"`
	Enabled   bool   `json:"enabled"`
	Online    bool   `json:"online"`

	Codec        string `json:"codec,omitempty"`
	Running      bool   `json:"running"`
	Stalled      bool   `json:"stalled"`
	Subs         int    `json:"subs"`
	Frames       int64  `json:"frames"`
	Resets       int64  `json:"resets"`
	Reconnects   int64  `json:"reconnects"`
	Drops        int64  `json:"drops"`
	LastFrameMS  int64  `json:"last_frame_ms"`
	LastKeyMS    int64  `json:"last_key_ms"`
	FirstFrameMS int64  `json:"first_frame_ms"`
	// FirstKeyMS is how long the current session took to deliver its first
	// keyframe. Frames arriving without one means the link is back but the
	// picture is not: recording and viewers still wait. -1 when not yet seen.
	FirstKeyMS int64  `json:"first_key_ms"`
	LastError  string `json:"last_error,omitempty"`

	// RecordSubs is 1 while the recording/AI consumer is attached; Viewers is
	// the number of display consumers. They are reported apart because only a
	// starved record consumer can restart the camera.
	RecordSubs     int   `json:"record_subs"`
	Viewers        int   `json:"viewers"`
	ViewersStalled int   `json:"viewers_stalled"`
	ViewerWaitMS   int64 `json:"viewer_wait_ms"`
	// ViewersExpired counts viewers the hub closed because no keyframe arrived
	// inside its bound. It is the honest answer to "did anyone watch and get
	// nothing?" - a viewer that reconnects on its own leaves no other trace.
	ViewersExpired int64 `json:"viewers_expired"`
	// KeyframeAgeMS answers "frames arrive, but is an IDR among them?". A
	// camera that stops sending IDRs looks healthy on every frame counter and
	// silently starves any consumer that missed one.
	KeyframeAgeMS int64 `json:"keyframe_age_ms"`
	// DownMS is the measured outage before the current session: previous
	// session's last frame to this one's first. -1 when never measured. It
	// replaces guessing an interruption from a byte counter.
	DownMS int64 `json:"down_ms"`
	// OutageMS is the whole outage chain that ended when this session produced
	// its first frame, so it can be compared with a recording gap. DownMS only
	// covers the last hop of a chain that may have taken six attempts.
	OutageMS int64 `json:"outage_ms"`

	Lenses []LensHealth `json:"lenses"`
}

// LensHealth is the recording side of one lens. A camera can be perfectly online
// and still record nothing, which is what KJ-R04-001 looked like from outside.
type LensHealth struct {
	Lens      string `json:"lens"`
	Recording bool   `json:"recording"`
	Open      bool   `json:"open"`
	Bytes     int64  `json:"bytes"`
	Segments  int64  `json:"segments"`
	SegErrors int64  `json:"segment_errors"`
	Dropped   int64  `json:"dropped"`
	LastEndMS int64  `json:"last_end_ms"`
	// LastWriteMS is when a frame last reached the open segment. It is the only
	// field that says "recording right now" while the index still points at the
	// previous, closed segment.
	LastWriteMS int64  `json:"last_write_ms"`
	// LastVideoMS is when a *picture* last reached the open segment. Audio keeps
	// arriving after a camera loses its video, so LastWriteMS alone can call a
	// blind camera "recording" - the UI must read this one (KJ-R12-003).
	LastVideoMS int64  `json:"last_video_ms"`
	WaitingKey  bool   `json:"waiting_keyframe"`
	Mode        string `json:"mode"`
	LastError   string `json:"last_error,omitempty"`
}

// StorageHealth says whether the recordings volume is still the one the previous
// segments went to.
type StorageHealth struct {
	Root   string `json:"root"`
	Volume string `json:"volume,omitempty"`
	OK     bool   `json:"ok"`
	Why    string `json:"why,omitempty"`
}

// MediaHealthReport is the whole picture, one snapshot.
type MediaHealthReport struct {
	AtMS    int64         `json:"at_ms"`
	Storage StorageHealth `json:"storage"`
	Cameras []MediaHealth `json:"cameras"`
}

// MediaHealth gathers the live view of every camera. It is read-only and cheap:
// one hub snapshot, one recorder snapshot, the camera table.
func (r *Runtime) MediaHealth(ctx context.Context) MediaHealthReport {
	rep := MediaHealthReport{AtMS: time.Now().UnixMilli()}
	root, vol, why, ok := r.storageStatus()
	rep.Storage = StorageHealth{Root: root, Volume: vol, OK: ok, Why: why}

	cams, err := r.st.ListCameras(ctx)
	if err != nil {
		r.log.Warn("media health: cannot list cameras", "err", err)
		return rep
	}

	byID := make(map[string]mediaHubStats, 8)
	if r.hub != nil {
		for _, st := range r.hub.Stats() {
			byID[st.ID] = mediaHubStats{
				codec: st.Codec, running: st.Running, stalled: st.Stalled, subs: st.Subs,
				frames: st.Frames, resets: st.Resets, reconnects: st.Reconnects, drops: st.Drops,
				lastFrameMS: st.LastFrameMS, lastKeyMS: st.LastKeyMS,
				firstFrameMS: st.FirstFrameMS, lastError: st.LastError,
				firstKeyMS: st.FirstKeyMS,
				recordSubs: st.RecordSubs, viewers: st.Viewers,
				viewersStalled: st.ViewersStalled, viewerWaitMS: st.ViewerWaitMS,
				viewersExpired: st.ViewersExpired,
				downMS:         st.DownMS, outageMS: st.OutageMS,
			}
		}
	}

	recs := make(map[string]recorder.RecorderStats, 8)
	if r.rec != nil {
		for _, st := range r.rec.Stats() {
			recs[st.Lens] = st
		}
	}

	for _, c := range cams {
		h := MediaHealth{
			ID: c.ID, Name: c.Name, Source: c.Source, Transport: c.Transport, Enabled: c.Enabled,
		}
		r.mu.Lock()
		h.Online = r.camStatus[c.ID] == 4
		r.mu.Unlock()

		if hs, ok := byID[c.ID]; ok {
			h.Codec = hs.codec
			h.Running = hs.running
			h.Stalled = hs.stalled
			h.Subs = hs.subs
			h.Frames = hs.frames
			h.Resets = hs.resets
			h.Reconnects = hs.reconnects
			h.Drops = hs.drops
			h.LastFrameMS = hs.lastFrameMS
			h.LastKeyMS = hs.lastKeyMS
			h.FirstFrameMS = hs.firstFrameMS
			h.FirstKeyMS = hs.firstKeyMS
			h.LastError = hs.lastError
			h.RecordSubs = hs.recordSubs
			h.Viewers = hs.viewers
			h.ViewersStalled = hs.viewersStalled
			h.ViewerWaitMS = hs.viewerWaitMS
			h.ViewersExpired = hs.viewersExpired
			if hs.lastKeyMS > 0 {
				h.KeyframeAgeMS = rep.AtMS - hs.lastKeyMS
			}
			h.DownMS = hs.downMS
			h.OutageMS = hs.outageMS
		}

		lenses, err := r.st.ListLenses(ctx, c.ID)
		if err == nil {
			for _, l := range lenses {
				lh := LensHealth{Lens: l.ID}
				if st, ok := recs[l.ID]; ok {
					lh.Recording = true
					lh.Open = st.Open
					lh.Bytes = st.Bytes
					lh.Segments = st.Segments
					lh.SegErrors = st.SegErrors
					lh.Dropped = st.Dropped
					lh.LastEndMS = st.LastEndMS
					lh.LastWriteMS = st.LastWriteMS
					lh.LastVideoMS = st.LastVideoMS
					lh.WaitingKey = st.WaitingKey
					lh.Mode = st.Mode
					lh.LastError = st.LastError
				}
				h.Lenses = append(h.Lenses, lh)
			}
		}
		rep.Cameras = append(rep.Cameras, h)
	}
	return rep
}

type mediaHubStats struct {
	codec        string
	running      bool
	stalled      bool
	subs         int
	frames       int64
	resets       int64
	reconnects   int64
	drops        int64
	lastFrameMS  int64
	lastKeyMS    int64
	firstFrameMS int64
	firstKeyMS   int64
	lastError    string

	recordSubs     int
	viewers        int
	viewersStalled int
	viewersExpired int64
	outageMS       int64
	viewerWaitMS   int64
	downMS         int64
}
