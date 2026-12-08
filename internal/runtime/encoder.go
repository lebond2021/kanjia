package runtime

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// vaapiDevice is the render node the H.264 path tries first. The NAS exposes one
// Intel iGPU; a second node would need a config knob, which no one has asked for.
const vaapiDevice = "/dev/dri/renderD128"

// EncoderInfo is what the UI shows under 系统状态 and what decides whether the
// transcode paths use the GPU or the CPU.
type EncoderInfo struct {
	Configured string `json:"configured"` // auto | libx264 | vaapi
	AVC        string `json:"avc_codec"`  // h264_vaapi | libx264
	VAAPI      bool   `json:"vaapi"`
	Device     string `json:"device,omitempty"`
	Error      string `json:"error,omitempty"`
}

// Encoder resolves the effective encoder once and caches it. Probing costs one
// short ffmpeg run, so it must not happen per stream.
func (r *Runtime) Encoder() EncoderInfo {
	r.encMu.Lock()
	defer r.encMu.Unlock()
	if r.encReady {
		return r.enc
	}
	r.enc = r.probeEncoder()
	r.encReady = true
	return r.enc
}

func (r *Runtime) probeEncoder() EncoderInfo {
	want := r.cfg.Stream.Encoder
	if want == "" {
		want = "auto"
	}
	info := EncoderInfo{Configured: want, AVC: "libx264"}
	if want == "libx264" {
		return info
	}
	if _, err := os.Stat(vaapiDevice); err != nil {
		info.Error = "没有 VAAPI 渲染节点 " + vaapiDevice + "，使用 CPU 编码"
		return info
	}
	if !r.ffmpegHasEncoder("h264_vaapi") {
		info.Error = "ffmpeg 没有编译 h264_vaapi，使用 CPU 编码"
		return info
	}
	// "Encoders advertised" is not the same as "this box can actually encode":
	// a missing driver or an unsupported profile only shows up on a real run, so
	// burn one 100 ms frame before trusting the GPU path.
	if err := r.probeVAAPI(); err != nil {
		info.Error = "VAAPI 试编码失败：" + err.Error() + vaapiHint(err.Error())
		return info
	}
	info.VAAPI = true
	info.AVC = "h264_vaapi"
	info.Device = vaapiDevice
	return info
}

func (r *Runtime) ffmpegHasEncoder(name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, r.cfg.FFmpegPath(), "-hide_banner", "-encoders").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), name)
}

func (r *Runtime) probeVAAPI() error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.cfg.FFmpegPath(),
		"-hide_banner", "-loglevel", "error",
		"-init_hw_device", "vaapi=va:"+vaapiDevice,
		"-f", "lavfi", "-i", "color=c=black:s=320x180:d=0.1",
		"-vf", "format=nv12,hwupload",
		"-c:v", "h264_vaapi", "-f", "null", "-")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return errWithText(msg)
	}
	return nil
}

// vaapiHint turns the two failure modes that look like a driver problem into
// something actionable. "unknown libva error" almost always means libva is
// installed but no vendor driver (iHD_drv_video.so) is, which is exactly what a
// slim container image looks like: ffmpeg pulls libva2, nothing pulls the driver.
func vaapiHint(msg string) string {
	m := strings.ToLower(msg)
	switch {
	case strings.Contains(m, "unknown libva error"), strings.Contains(m, "initialise vaapi connection"):
		return "（VA-API 驱动缺失：容器装 intel-media-va-driver，裸机装同名包）"
	case strings.Contains(m, "permission denied"), strings.Contains(m, "no such file"):
		return "（进程没有 " + vaapiDevice + " 的读写权限：把运行用户加进 video/render 组）"
	}
	return ""
}

// errWithText keeps the ffmpeg tail without importing a wrapping library.
type errWithText string

func (e errWithText) Error() string { return string(e) }

// h264Args builds the video-encoding half of an ffmpeg command line, picking the
// GPU when the probe succeeded. The caller adds input and muxing.
//
// keepSize skips scaling (live streams with no height limit).
func (r *Runtime) h264Args(height int, rate string, fps int) []string {
	enc := r.Encoder()
	if enc.VAAPI {
		args := []string{
			"-vaapi_device", vaapiDevice,
			"-vf", "format=nv12|vaapi,hwupload",
		}
		if height > 0 {
			args[len(args)-1] = "format=nv12|vaapi,hwupload,scale_vaapi=w=-1:h=" + itoa(int64(height))
		}
		args = append(args, "-c:v", "h264_vaapi", "-profile:v", "high", "-g", "30",
			"-b:v", rate, "-maxrate", rate, "-bufsize", rate)
		if fps > 0 && fps < 25 {
			args = append(args, "-r", itoa(int64(fps)))
		}
		return args
	}
	args := []string{
		"-c:v", "libx264", "-preset", "veryfast", "-tune", "zerolatency",
		"-pix_fmt", "yuv420p", "-g", "30", "-profile:v", "high", "-level", "5.0",
	}
	if height > 0 {
		// min() keeps a small source small: scaling 480p up to 480p costs bits
		// and gains nothing.
		args = append(args, "-vf", "scale=-2:'min("+itoa(int64(height))+",ih)'")
	}
	args = append(args, "-b:v", rate, "-maxrate", rate, "-bufsize", rate)
	if fps > 0 && fps < 25 {
		args = append(args, "-r", itoa(int64(fps)))
	}
	return args
}
