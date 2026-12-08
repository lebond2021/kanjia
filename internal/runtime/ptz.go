package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"kanjia/internal/source/misssource"
	"kanjia/internal/xiaomi/miotspec"
)

// PTZ is only partly available in the cloud: the MIoT spec exposes preset
// recall, calibration and the tracking switches, but not raw pan/tilt steps —
// those live on the P2P motor channel, which the camera library does not
// expose. Presets are therefore the practical way to move a camera.
const (
	ptzSiidCamera    = 2
	ptzPiidTracking  = 8
	ptzAiidCalibrate = 1
	ptzSiidFav       = 9
	ptzPiidFavArea   = 1
	ptzPiidActiveFav = 2

	// ptzCapsTTL keeps the capability probe off the hot path; presets move a few
	// times a day at most, so a stale answer costs nothing.
	ptzCapsTTL = 5 * time.Minute
)

// ErrPTZUnsupported means the camera model has no PTZ service in its spec.
var ErrPTZUnsupported = errors.New("this camera does not expose PTZ controls")

// PTZCapabilities describes what a lens can do.
type PTZCapabilities struct {
	Supported    bool   `json:"supported"`
	Preset       bool   `json:"preset"`
	Calibrate    bool   `json:"calibrate"`
	Tracking     bool   `json:"tracking"`
	Move         bool   `json:"move"`
	ActivePreset int    `json:"active_preset"`
	Reason       string `json:"reason,omitempty"`
}

// PTZRequest is one operator command.
type PTZRequest struct {
	Op        string `json:"op"`        // preset | calibrate | tracking | move
	Value     int    `json:"value"`     // preset number
	On        bool   `json:"on"`        // tracking switch
	Direction string `json:"direction"` // move: left | right | up | down | stop
	Ms        int    `json:"ms"`        // move: how long to hold, 100..2000
}

// ptzMove nudges the motor over the P2P control channel.
//
// The cloud spec has no step command, only presets, so this is the one PTZ
// action that cannot go through miotspec: it needs the MISS session the media
// stream already holds.
func (r *Runtime) ptzMove(lensID, direction string, ms int) error {
	camID := lensID
	if i := strings.IndexByte(lensID, '#'); i > 0 {
		camID = lensID[:i]
	}
	dir := strings.ToLower(strings.TrimSpace(direction))
	switch dir {
	case "left", "right", "up", "down", "stop", "calibrate":
	default:
		return fmt.Errorf("unknown direction %q", direction)
	}
	if ms <= 0 {
		ms = 300
	}
	if ms < 100 {
		ms = 100
	}
	if ms > 2000 {
		ms = 2000
	}
	if err := misssource.MoveMotor(camID, dir); err != nil {
		return err
	}
	if dir == "stop" || dir == "calibrate" {
		return nil
	}
	// Hold the button for ms, then release: the camera keeps moving until told
	// to stop, so a missed stop would leave the lens panning into its limit.
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return misssource.MoveMotor(camID, "stop")
}

func (r *Runtime) ptzSession(ctx context.Context) (*miotspec.Session, error) {
	r.ptzMu.Lock()
	defer r.ptzMu.Unlock()
	if r.ptz != nil {
		return r.ptz, nil
	}
	pass := r.passToken
	if pass == "" {
		pass = r.cfg.Xiaomi.PassToken
	}
	user := r.tokenUserID
	if user == 0 {
		user = r.cfg.Xiaomi.UserID
	}
	if pass == "" || user == 0 {
		return nil, fmt.Errorf("xiaomi account credentials are missing: %w", miotspec.ErrAuth)
	}
	s, err := miotspec.New(ctx, pass, fmt.Sprint(user))
	if err != nil {
		return nil, err
	}
	r.ptz = s
	return s, nil
}

func (r *Runtime) cameraByLens(lensID string) (did, model string, err error) {
	camID := lensID
	if i := strings.IndexByte(lensID, '#'); i > 0 {
		camID = lensID[:i]
	}
	c, err := r.st.GetCamera(context.Background(), camID)
	if err != nil {
		return "", "", err
	}
	return c.DID, c.Model, nil
}

// PTZCapabilities probes the device once and reports what works. The probe is a
// read of the preset property, which returns -4003 on models without it.
// Results are cached for ptzCapsTTL: the live page asks once per tile, and a
// cloud round trip each time made opening the grid feel slow.
func (r *Runtime) PTZCapabilities(ctx context.Context, lensID string) (PTZCapabilities, error) {
	camID := lensID
	if i := strings.IndexByte(lensID, '#'); i > 0 {
		camID = lensID[:i]
	}
	// A step command runs over the P2P control channel, not the cloud, so the
	// panel has to show up even when the cloud probe fails: that is exactly the
	// situation where a step button is the only thing that still works.
	move := misssource.HasSession(camID)

	caps, err := r.ptzCapsFor(ctx, lensID)
	caps.Move = move
	if move {
		caps.Supported = true
		if caps.Reason == ErrPTZUnsupported.Error() {
			caps.Reason = ""
		}
	}
	if err != nil && !move {
		return caps, err
	}
	return caps, nil
}

func (r *Runtime) ptzCapsFor(ctx context.Context, lensID string) (PTZCapabilities, error) {
	did, _, err := r.cameraByLens(lensID)
	if err != nil {
		return PTZCapabilities{}, err
	}
	if c, ok := r.cachedPTZ(did); ok {
		return c, nil
	}
	s, err := r.ptzSession(ctx)
	if err != nil {
		return PTZCapabilities{}, err
	}
	caps := PTZCapabilities{}
	res, err := s.Get(ctx, did, []miotspec.Prop{
		{Did: did, Siid: ptzSiidFav, Piid: ptzPiidActiveFav},
		{Did: did, Siid: ptzSiidCamera, Piid: ptzPiidTracking},
	})
	if err != nil {
		return caps, err
	}
	for _, item := range res {
		if item.Code != 0 {
			continue
		}
		switch {
		case item.Siid == ptzSiidFav && item.Piid == ptzPiidActiveFav:
			caps.Preset = true
			var n int
			if json.Unmarshal(item.Value, &n) == nil {
				caps.ActivePreset = n
			}
		case item.Siid == ptzSiidCamera && item.Piid == ptzPiidTracking:
			caps.Tracking = true
		}
	}
	if !caps.Preset && !caps.Tracking {
		caps.Reason = ErrPTZUnsupported.Error()
		r.storePTZ(did, caps)
		return caps, nil
	}
	caps.Supported = true
	// Calibration exists on models that also have the preset service.
	caps.Calibrate = caps.Preset
	r.storePTZ(did, caps)
	return caps, nil
}

type ptzCapsEntry struct {
	caps PTZCapabilities
	at   time.Time
}

func (r *Runtime) cachedPTZ(did string) (PTZCapabilities, bool) {
	r.ptzCapsMu.Lock()
	defer r.ptzCapsMu.Unlock()
	e, ok := r.ptzCaps[did]
	if !ok || time.Since(e.at) > ptzCapsTTL {
		return PTZCapabilities{}, false
	}
	return e.caps, true
}

func (r *Runtime) storePTZ(did string, caps PTZCapabilities) {
	r.ptzCapsMu.Lock()
	if r.ptzCaps == nil {
		r.ptzCaps = make(map[string]ptzCapsEntry)
	}
	r.ptzCaps[did] = ptzCapsEntry{caps: caps, at: time.Now()}
	r.ptzCapsMu.Unlock()
}

// PTZ applies one command.
func (r *Runtime) PTZ(ctx context.Context, lensID string, req PTZRequest) error {
	// A step command never touches the cloud, so it must not wait on the
	// account session: that is what makes it work when the RPC path is down.
	if req.Op == "move" {
		return r.ptzMove(lensID, req.Direction, req.Ms)
	}
	did, _, err := r.cameraByLens(lensID)
	if err != nil {
		return err
	}
	s, err := r.ptzSession(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	switch req.Op {
	case "preset":
		if req.Value < 0 || req.Value > 64 {
			return fmt.Errorf("preset must be between 0 and 64")
		}
		res, err := s.Set(ctx, did, []miotspec.Prop{{Did: did, Siid: ptzSiidFav, Piid: ptzPiidActiveFav, Value: req.Value}})
		if err != nil {
			return err
		}
		if err := firstErr(res); err != nil {
			return err
		}
		if c, ok := r.cachedPTZ(did); ok {
			c.ActivePreset = req.Value
			r.storePTZ(did, c)
		}
		return nil
	case "calibrate":
		res, err := s.Action(ctx, did, ptzSiidCamera, ptzAiidCalibrate, nil)
		if err != nil {
			return err
		}
		return firstErr(res)
	case "tracking":
		res, err := s.Set(ctx, did, []miotspec.Prop{{Did: did, Siid: ptzSiidCamera, Piid: ptzPiidTracking, Value: req.On}})
		if err != nil {
			return err
		}
		return firstErr(res)
	default:
		return fmt.Errorf("unknown ptz op %q", req.Op)
	}
}

func firstErr(res []miotspec.Result) error {
	for _, r := range res {
		if r.Code != 0 {
			return fmt.Errorf("device returned code %d (siid=%d piid=%d)", r.Code, r.Siid, r.Piid)
		}
	}
	return nil
}
