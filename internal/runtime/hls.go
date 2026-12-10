package runtime

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"kanjia/internal/media"
)

// hlsSession is one ffmpeg remuxer feeding an on-disk fMP4 HLS playlist. The
// stream is copied, never re-encoded: the only reason this exists is that iOS
// and Home Assistant want HLS instead of a bare progressive fMP4.
type hlsSession struct {
	lens   string
	dir    string
	cancel context.CancelFunc
	last   atomic.Int64
	done   chan struct{}
}

// HLSProfile says what ffmpeg should do with the stream. The zero value copies
// the source through, which is what a browser with HEVC support wants; a
// transcode profile re-encodes to H.264 at a fixed height, for phones and TV
// boxes whose decoder cannot take four 1440p HEVC streams at once.
type HLSProfile struct {
	Codec  string // "" or "copy"; "h264" to transcode
	Height int    // output height for h264, ignored when copying
}

func (p HLSProfile) key() string {
	if p.Codec == "" || p.Codec == "copy" {
		return ""
	}
	h := p.Height
	if h <= 0 {
		h = 720
	}
	return p.Codec + "-" + itoa(int64(h))
}

// suffix is appended to the per-lens cache directory so the copy and the
// transcoded variant never share files.
func (p HLSProfile) suffix() string {
	if k := p.key(); k == "" {
		return ""
	}
	return "-" + p.key()
}

func (p HLSProfile) transcode() bool { return p.key() != "" }

// HLSFile makes sure the playlist for one lens and profile exists and returns
// the absolute path of a file inside its directory. Only the whitelisted names
// produced by ffmpeg are served.
func (r *Runtime) HLSFile(lens, name string, p HLSProfile) (string, error) {
	if !validHLSName(name) {
		return "", fmt.Errorf("invalid hls file name")
	}
	s, err := r.ensureHLS(lens, p)
	if err != nil {
		return "", err
	}
	s.last.Store(time.Now().UnixMilli())
	path := filepath.Join(s.dir, name)
	if name != "index.m3u8" {
		return path, nil
	}
	// wait for the playlist to be written by ffmpeg
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		s.last.Store(time.Now().UnixMilli())
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			return path, nil
		}
		select {
		case <-s.done:
			return "", fmt.Errorf("hls: stream ended before the playlist was written")
		case <-time.After(120 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("hls: playlist not ready")
}

func validHLSName(name string) bool {
	if name == "index.m3u8" || name == "init.mp4" {
		return true
	}
	if !strings.HasPrefix(name, "seg") || !strings.HasSuffix(name, ".m4s") {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (r *Runtime) ensureHLS(lens string, p HLSProfile) (*hlsSession, error) {
	cam, _, ok := cutLens(lens)
	if !ok {
		return nil, fmt.Errorf("bad lens %q", lens)
	}
	key := lens + "|" + p.key()
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	if r.hls == nil {
		r.hls = make(map[string]*hlsSession)
	}
	if s, ok := r.hls[key]; ok {
		return s, nil
	}
	dir := filepath.Join(r.cfg.Storage.CacheDir, "hls", sanitizeLens(lens)+p.suffix())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	for _, f := range []string{"index.m3u8", "init.mp4"} {
		_ = os.Remove(filepath.Join(dir, f))
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "seg*.m4s"))
	for _, m := range matches {
		_ = os.Remove(m)
	}

	sub, err := r.hub.SubscribeViewerNoReseed(cam, lens)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	s := &hlsSession{lens: lens, dir: dir, cancel: cancel, done: make(chan struct{})}
	s.last.Store(time.Now().UnixMilli())

	// peek the first keyframe to learn the codec, then hand that same frame to
	// ffmpeg so the muxer does not have to wait for the next keyframe.
	var codec media.Codec
	var first []byte
peek:
	for {
		select {
		case ev, ok := <-sub.Events():
			if !ok {
				sub.Close()
				cancel()
				return nil, fmt.Errorf("hls: no frames")
			}
			if ev.Frame.Audio || ev.Reset || len(ev.Frame.Data) == 0 || !ev.Frame.Keyframe {
				continue
			}
			codec = ev.Frame.Codec
			first = ev.Frame.Data
			break peek
		case <-time.After(15 * time.Second):
			sub.Close()
			cancel()
			return nil, fmt.Errorf("hls: no keyframe within 15s")
		case <-ctx.Done():
			sub.Close()
			cancel()
			return nil, ctx.Err()
		}
	}

	segSec := r.cfg.HLS.SegmentSec
	if segSec <= 0 {
		segSec = 2
	}
	listSize := r.cfg.HLS.ListSize
	if listSize <= 0 {
		listSize = 6
	}
	var audioFirst, pending []media.Frame
	haveAudio := false
	if r.cfg.Storage.Audio {
		audioFirst, pending, haveAudio = collectAudio(ctx, sub, 500*time.Millisecond, 50)
	}
	args := hlsArgs(p, codec, dir, segSec, listSize, haveAudio)
	cmd := exec.CommandContext(ctx, r.cfg.FFmpegPath(), args...)
	var feed *audioFeed
	if haveAudio {
		feed, err = newAudioFeed(uint32(time.Now().UnixNano()), r.log, lens)
		if err != nil {
			sub.Close()
			cancel()
			return nil, err
		}
		cmd.ExtraFiles = []*os.File{feed.r}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		if feed != nil {
			feed.close()
		}
		sub.Close()
		cancel()
		return nil, err
	}
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		if feed != nil {
			feed.close()
		}
		sub.Close()
		cancel()
		return nil, fmt.Errorf("hls: ffmpeg: %w", err)
	}
	if feed != nil {
		_ = feed.r.Close() // ffmpeg holds the duplicate
		for _, f := range audioFirst {
			feed.push(f)
		}
	}
	r.log.Debug("hls: ffmpeg starting", "lens", lens, "profile", p.key(),
		"audio", haveAudio, "args", strings.Join(args, " "))

	go func() {
		defer close(s.done)
		defer sub.Close()
		defer cancel()
		defer func() {
			if msg := strings.TrimSpace(errBuf.String()); msg != "" {
				r.log.Warn("hls: ffmpeg output", "lens", lens, "msg", msg)
			}
		}()
		var wrote int
		defer func() {
			r.log.Info("hls: ffmpeg exited", "lens", lens, "profile", p.key(),
				"frames", wrote, "err", cmd.Wait())
		}()
		defer stdin.Close()
		if feed != nil {
			defer feed.close()
		}
		writeVideo := func(b []byte) bool {
			start := time.Now()
			_, err := stdin.Write(b)
			if d := time.Since(start); d > 2*time.Second {
				r.log.Warn("hls: slow stdin", "lens", lens, "profile", p.key(),
					"took", d.Round(time.Millisecond).String(), "frames", wrote)
			}
			if err != nil {
				r.log.Warn("hls: write failed", "lens", lens, "frames", wrote, "err", err)
				return false
			}
			wrote++
			return true
		}
		if len(first) > 0 {
			writeVideo(first)
		}
		for _, f := range pending {
			writeVideo(f.Data)
		}
		progress := time.NewTicker(10 * time.Second)
		defer progress.Stop()
		var audioPushed int
		for {
			select {
			case <-ctx.Done():
				return
			case <-progress.C:
				r.log.Info("hls: progress", "lens", lens, "profile", p.key(),
					"frames", wrote, "audio", audioPushed)
			case ev, ok := <-sub.Events():
				if !ok {
					r.log.Info("hls: subscription ended", "lens", lens, "frames", wrote)
					return
				}
				if ev.Frame.Audio {
					if feed != nil {
						feed.push(ev.Frame)
						audioPushed++
					}
					continue
				}
				if ev.Reset {
					// The upstream restarted, possibly with another codec; this
					// ffmpeg cannot switch, so the session ends and the next
					// playlist request builds a fresh one.
					r.log.Info("hls: upstream reset, closing the session", "lens", lens, "profile", p.key())
					return
				}
				if ev.Frame.Lens != lens {
					continue
				}
				if !writeVideo(ev.Frame.Data) {
					return
				}
			}
		}
	}()

	r.hls[key] = s
	r.log.Info("hls: session started", "lens", lens, "profile", p.key(), "codec", codec.String())
	return s, nil
}

// HLSVariant is one rung of the transcode ladder: what the master playlist
// advertises and what the encoder is allowed to spend.
type HLSVariant struct {
	Height int
	Width  int
	Kbps   int
}

// HLSVariants is the ladder players may switch between. Widths assume 16:9,
// which every camera here is; the encoder only pins the height and lets the
// source aspect decide the rest.
var HLSVariants = []HLSVariant{
	{Height: 480, Width: 854, Kbps: 900},
	{Height: 720, Width: 1280, Kbps: 2000},
	{Height: 1080, Width: 1920, Kbps: 4000},
}

// HLSVariantFor returns the ladder rung for a height, or the closest one below
// it so a hand-written height still gets a sane bitrate.
func HLSVariantFor(height int) HLSVariant {
	best := HLSVariants[0]
	for _, v := range HLSVariants {
		if v.Height <= height {
			best = v
		}
	}
	return best
}

// hlsArgs builds the ffmpeg command line. Copying keeps the source untouched;
// transcoding pins H.264 main at the requested height so a phone can decode
// four tiles without touching its HEVC decoder.
func hlsArgs(p HLSProfile, codec media.Codec, dir string, segSec, listSize int, audio bool) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-fflags", "nobuffer", "-flags", "low_delay",
		"-f", codecArg(codec), "-i", "pipe:0",
	}
	if audio {
		args = append(args, "-f", "ogg", "-i", "pipe:3")
	}
	if p.transcode() {
		h := p.Height
		if h <= 0 {
			h = 720
		}
		v := HLSVariantFor(h)
		args = append(args,
			"-vf", "scale=-2:"+itoa(int64(h)),
			"-c:v", "libx264", "-preset", "veryfast", "-profile:v", "main",
			"-pix_fmt", "yuv420p",
			"-g", "50", "-keyint_min", "50", "-sc_threshold", "0",
			"-force_key_frames", "expr:gte(t,n_forced*2)",
			"-b:v", itoa(int64(v.Kbps))+"k",
			"-maxrate", itoa(int64(v.Kbps+v.Kbps/4))+"k",
			"-bufsize", itoa(int64(v.Kbps*2))+"k",
			"-tag:v", "avc1",
		)
	} else {
		tag := "avc1"
		if codec == media.CodecH265 {
			tag = "hvc1" // Safari only plays HEVC when the sample entry is hvc1
		}
		args = append(args, "-c", "copy", "-tag:v", tag)
	}
	if audio {
		// Opus in HLS is not a thing players accept; AAC is the intersection.
		args = append(args, "-map", "0:v:0", "-map", "1:a:0",
			"-c:a", "aac", "-b:a", "64k", "-ar", "48000", "-ac", "1")
	} else {
		args = append(args, "-an")
	}
	return append(args,
		"-f", "hls", "-hls_time", itoa(int64(segSec)), "-hls_list_size", itoa(int64(listSize)),
		"-hls_flags", "delete_segments+independent_segments+omit_endlist",
		"-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", filepath.Join(dir, "seg%d.m4s"),
		filepath.Join(dir, "index.m3u8"),
	)
}

// hlsSweeper stops sessions nobody has fetched for 30 seconds.
func (r *Runtime) hlsSweeper() {
	defer r.wg.Done()
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.ctx.Done():
			r.closeAllHLS()
			return
		case <-t.C:
			now := time.Now().UnixMilli()
			idle := int64(r.cfg.HLS.IdleSec) * 1000
			if idle <= 0 {
				idle = 30_000
			}
			r.hlsMu.Lock()
			for key, s := range r.hls {
				if now-s.last.Load() > idle {
					r.log.Info("hls: idle session closed", "session", key)
					s.cancel()
					delete(r.hls, key)
				}
			}
			r.hlsMu.Unlock()
		}
	}
}

func (r *Runtime) closeAllHLS() {
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	for lens, s := range r.hls {
		s.cancel()
		delete(r.hls, lens)
	}
}

func codecArg(c media.Codec) string {
	switch c {
	case media.CodecH265:
		return "hevc"
	case media.CodecH264:
		return "h264"
	}
	return "hevc"
}

// HLSViewers reports how many lenses currently have an HLS session.
func (r *Runtime) HLSViewers() int {
	r.hlsMu.Lock()
	defer r.hlsMu.Unlock()
	return len(r.hls)
}
