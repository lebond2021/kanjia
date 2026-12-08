package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"kanjia/internal/media"
	"kanjia/internal/source/misssource"
)

// pauseCamera stops one camera's upstream and returns a function that brings it
// back.
//
// SD playback needs the camera to itself: a two-lens model already holds both
// of its connections, and the third one is refused ("cs2: closed by peer"). So
// the only honest way to watch the card is to step aside for the duration and
// put the camera back afterwards.
func (r *Runtime) pauseCamera(ctx context.Context, cameraID string) func() {
	_ = ctx
	r.mu.Lock()
	run, ok := r.cams[cameraID]
	if ok {
		delete(r.cams, cameraID)
	}
	r.mu.Unlock()

	if ok && run != nil {
		r.log.Info("sd: pausing camera for playback", "camera", cameraID)
		r.stopCamera(run)
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			// A second playback may already have put the camera back: restarting
			// it twice would leave two live sources fighting over one camera.
			r.mu.Lock()
			_, running := r.cams[cameraID]
			r.mu.Unlock()
			if running {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			c, err := r.st.GetCamera(ctx, cameraID)
			if err != nil || !c.Enabled {
				return
			}
			if err := r.startCamera(ctx, c); err != nil {
				r.log.Warn("sd: camera did not come back", "camera", cameraID, "err", err)
				return
			}
			r.log.Info("sd: camera resumed", "camera", cameraID)
		})
	}
}

// SDPlay streams a stretch of the camera's SD card as fragmented MP4.
//
// from is a unix second; speed is 1, 4 or 16. The stream ends when the viewer
// leaves or the card's index runs out, whichever comes first.
func (r *Runtime) SDPlay(ctx context.Context, lens string, from int64, speed int, w io.Writer, onAudio func(bool), transcode bool) error {
	camID, chText, ok := strings.Cut(lens, "#")
	if !ok {
		return errors.New("sd: lens must look like <camera>#<channel>")
	}
	ch, err := strconv.Atoi(chText)
	if err != nil || ch < 1 {
		return fmt.Errorf("sd: bad channel %q", chText)
	}
	if speed <= 0 {
		speed = 1
	}
	switch speed {
	case 1, 4, 16:
	default:
		return fmt.Errorf("sd: speed must be 1, 4 or 16")
	}
	cam, err := r.st.GetCamera(ctx, camID)
	if err != nil {
		return err
	}
	cloud := r.missCloud()
	if cloud == nil {
		return errors.New("sd: no account session for playback")
	}

	resume := r.pauseCamera(ctx, camID)
	defer resume()

	// The camera needs a moment to tear down the old session before it will
	// accept a new one; asking immediately lands on "cs2: closed by peer".
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(1500 * time.Millisecond):
	}

	play, err := misssource.PlaybackStream(ctx, misssource.PlaybackConfig{
		Cloud:   cloud,
		Region:  r.cfg.Xiaomi.Region,
		DID:     cam.DID,
		Model:   cam.Model,
		IP:      cam.Host,
		Channel: ch - 1,
		Audio:   r.cfg.Storage.Audio,
		From:    from,
		Speed:   speed,
		Lens:    lens,
		Log:     r.log,
	})
	if err != nil {
		return err
	}
	defer play.Close()

	// Take the first keyframe plus whatever audio came with it. Starting a copy
	// muxer on a P-frame gives a file that no player will open.
	var first media.Frame
	var audioFirst []media.Frame
	deadline := time.After(15 * time.Second)
wait:
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return errors.New("sd: no keyframe from the camera within 15s")
		case f, ok := <-play.Frames():
			if !ok {
				return errors.New("sd: playback ended before the first keyframe")
			}
			if f.Audio {
				if len(audioFirst) < 50 {
					audioFirst = append(audioFirst, f)
				}
				continue
			}
			if !f.Keyframe || len(f.Data) == 0 {
				continue
			}
			first = f
			break wait
		}
	}

	srcCodec := "hevc"
	if first.Codec == media.CodecH264 {
		srcCodec = "h264"
	}
	haveAudio := len(audioFirst) > 0

	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", srcCodec, "-i", "pipe:0",
	}
	if haveAudio {
		args = append(args, "-f", "ogg", "-i", "pipe:3")
	}
	if transcode {
		// Most browsers ship without an HEVC decoder and the card stores HEVC, so
		// a browser that cannot play it asks for a re-encode instead of a copy.
		args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-crf", "23",
			"-vf", "scale=-2:min(720\\,ih)", "-g", "48")
	} else {
		args = append(args, "-c", "copy")
	}
	if haveAudio {
		args = append(args, "-map", "0:v:0", "-map", "1:a:0",
			"-c:a", "aac", "-b:a", "64k", "-ar", "48000", "-ac", "1")
	} else {
		args = append(args, "-an")
	}
	args = append(args, "-f", "mp4",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"pipe:1")

	cmd := exec.CommandContext(ctx, r.cfg.FFmpegPath(), args...)
	var feed *audioFeed
	if haveAudio {
		feed, err = newAudioFeed(uint32(time.Now().UnixNano()), r.log, lens)
		if err != nil {
			return err
		}
		cmd.ExtraFiles = []*os.File{feed.r}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		if feed != nil {
			feed.close()
		}
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		if feed != nil {
			feed.close()
		}
		return err
	}
	tail := &liveErrTail{}
	cmd.Stderr = tail
	if err := cmd.Start(); err != nil {
		if feed != nil {
			feed.close()
		}
		return err
	}
	if onAudio != nil {
		onAudio(haveAudio)
	}
	defer func() {
		_ = stdin.Close()
		werr := cmd.Wait()
		if msg := strings.TrimSpace(tail.String()); msg != "" || werr != nil {
			r.log.Warn("sd: ffmpeg output", "lens", lens, "err", werr, "msg", msg)
		}
	}()
	if feed != nil {
		_ = feed.r.Close()
		defer feed.close()
	}

	copyDone := make(chan struct{})
	go func() {
		defer close(copyDone)
		_, _ = io.Copy(w, stdout)
	}()

	if feed != nil {
		for _, f := range audioFirst {
			feed.push(f)
		}
	}
	if _, err := stdin.Write(first.Data); err != nil {
		return nil
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-copyDone:
			return nil
		case f, ok := <-play.Frames():
			if !ok {
				return nil
			}
			if f.Audio {
				if feed != nil {
					feed.push(f)
				}
				continue
			}
			if len(f.Data) == 0 {
				continue
			}
			if _, err := stdin.Write(f.Data); err != nil {
				return nil
			}
		}
	}
}
