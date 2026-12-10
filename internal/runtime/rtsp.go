package runtime

import (
	"errors"
	"strings"
	"time"

	"kanjia/internal/media"
	"kanjia/internal/rtspserver"
)

// rtspOpenTimeout bounds how long DESCRIBE waits for a keyframe (the camera
// GOP is ~3.4s, so 8s covers a slow upstream).
const rtspOpenTimeout = 8 * time.Second

// OpenLens hands a live lens to the RTSP server. The returned stream starts at
// the first keyframe, so the client can decode immediately.
func (r *Runtime) OpenLens(lens string) (*rtspserver.Stream, error) {
	cam := lens
	if i := strings.Index(lens, "#"); i > 0 {
		cam = lens[:i]
	}
	if r.hub == nil {
		return nil, errors.New("runtime: not started")
	}
	sub, err := r.hub.SubscribeViewerNoReseed(cam, lens)
	if err != nil {
		return nil, err
	}

	var first media.Frame
	var params [][]byte
	deadline := time.NewTimer(rtspOpenTimeout)
	defer deadline.Stop()

loop:
	for {
		select {
		case ev, ok := <-sub.Events():
			if !ok {
				sub.Close()
				return nil, errors.New("runtime: stream ended")
			}
			if ev.Frame.Audio || ev.Reset || ev.Frame.Lens != lens {
				continue
			}
			first = ev.Frame
			if first.Keyframe {
				params = media.ParamSets(first.Codec, first.Data)
				break loop
			}
		case <-deadline.C:
			sub.Close()
			return nil, errors.New("runtime: no keyframe from camera")
		}
	}

	out := make(chan media.Frame, 64)
	out <- first
	lastPTS := first.PTS
	go func() {
		defer close(out)
		for {
			select {
			case ev, ok := <-sub.Events():
				if !ok {
					return
				}
				if ev.Frame.Audio || ev.Reset || ev.Frame.Lens != lens {
					continue
				}
				// The GOP replay and the live dispatch can hand out the same
				// frame; drop the duplicate so clients see one AU per PTS.
				if ev.Frame.PTS == lastPTS {
					continue
				}
				lastPTS = ev.Frame.PTS
				select {
				case out <- ev.Frame:
				default: // client too slow: drop instead of stalling the hub
				}
			}
		}
	}()

	return &rtspserver.Stream{
		Codec:  first.Codec,
		Params: params,
		Frames: out,
		Close:  sub.Close,
	}, nil
}
