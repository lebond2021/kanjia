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
	LastError    string `json:"last_error,omitempty"`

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
	WaitingKey bool  `json:"waiting_keyframe"`
	Mode      string `json:"mode"`
	LastError string `json:"last_error,omitempty"`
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
			h.LastError = hs.lastError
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
	lastError    string
}
