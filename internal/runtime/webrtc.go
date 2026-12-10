package runtime

import (
	"context"
	"errors"
	"strings"

	"kanjia/internal/media"
	"kanjia/internal/whep"
)

// webrtcSessions is created lazily so a box that never uses WebRTC never pays
// for the peer-connection machinery.
func (r *Runtime) webRTC() *whep.Sessions {
	r.wrtcOnce.Do(func() {
		r.wrtc = whep.New(whep.Config{
			Logger: r.log,
			FFmpeg: r.cfg.FFmpegPath(),
			Audio:  r.cfg.Storage.Audio,
			TranscodeArgs: func(height int) []string {
				// WebRTC needs a profile browsers accept. "main" is the safe
				// middle ground: high profile is not supported everywhere in
				// WebRTC decoders even when it plays fine in MSE.
				if height <= 0 {
					height = 720
				}
				args := r.h264Args(height, "1500k", 0)
				for i, a := range args {
					if a == "high" {
						args[i] = "main"
					}
				}
				// No B-frames: RTP carries decode order, and a reordered stream
				// shows up as a grey smear in the browser instead of a picture.
				return append(args, "-bf", "0")
			},
		})
	})
	return r.wrtc
}

// WebRTCAnswer negotiates one viewer for a lens and keeps pushing frames until
// the browser hangs up.
func (r *Runtime) WebRTCAnswer(ctx context.Context, lens, offer string, height int) (string, error) {
	if _, _, ok := strings.Cut(lens, "#"); !ok {
		return "", errors.New("webrtc: lens must look like <camera>#<channel>")
	}
	return r.webRTC().Answer(ctx, lens, height, lensFrames{r: r, lens: lens}, offer)
}

// WebRTCViewers reports how many WebRTC viewers are attached per lens.
func (r *Runtime) WebRTCViewers() map[string]int {
	if r.wrtc == nil {
		return nil
	}
	return r.wrtc.Active()
}

// lensFrames adapts a hub subscription to what the WebRTC pump expects: the
// stream starts on a keyframe and carries no reset markers.
type lensFrames struct {
	r    *Runtime
	lens string
}

func (l lensFrames) Frames(ctx context.Context) (<-chan media.Frame, func(), error) {
	camID, _, _ := strings.Cut(l.lens, "#")
	sub, err := l.r.hub.SubscribeViewerNoReseed(camID, l.lens)
	if err != nil {
		return nil, nil, err
	}
	out := make(chan media.Frame, 256)
	go func() {
		defer close(out)
		// Drop everything before the first keyframe that carries parameter
		// sets: a decoder cannot join a GOP midway.
		started := false
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-sub.Events():
				if !ok {
					return
				}
				if ev.Reset || len(ev.Frame.Data) == 0 {
					continue
				}
				if ev.Frame.Audio {
					// Sound only joins once there is a picture to sync to, and
					// never applies backpressure: a stalled viewer costs a
					// packet, not the video.
					if started {
						select {
						case out <- ev.Frame:
						default:
						}
					}
					continue
				}
				if !started {
					if !ev.Frame.Keyframe || !ev.Frame.HasParams {
						continue
					}
					started = true
				}
				select {
				case out <- ev.Frame:
				case <-ctx.Done():
					return
				default:
					// A stalled viewer must not grow the buffer forever; the
					// next keyframe gets it back in sync.
					if ev.Frame.Keyframe {
						select {
						case out <- ev.Frame:
						default:
						}
					}
				}
			}
		}
	}()
	return out, sub.Close, nil
}
