package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kanjia/internal/version"
)

// handleMetrics renders a Prometheus text exposition (format 0.0.4).
//
// It sits behind the same authentication as every other route: a scraper sends
// the session bearer token or an API key, so enabling scraping does not widen
// the attack surface. The point of the endpoint is not dashboards for their own
// sake -- it is that "the camera has been offline for an hour" should be
// visible to a monitor without polling the UI.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var b strings.Builder

	metric := func(name, help, typ string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
	}
	val := func(v float64) string {
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	nowMS := time.Now().UnixMilli()

	info := version.Get()
	metric("kanjia_build_info", "Build identity of the running daemon.", "gauge")
	fmt.Fprintf(&b, "kanjia_build_info{version=\"%s\",commit=\"%s\",go=\"%s\"} 1\n",
		labelEsc(info.Version), labelEsc(info.Commit), labelEsc(info.Go))

	metric("kanjia_uptime_seconds", "Seconds since the process started.", "gauge")
	fmt.Fprintf(&b, "kanjia_uptime_seconds %s\n", val(time.Since(s.d.Started).Seconds()))

	// The runtime is optional in tests; when it is absent the process-level
	// metrics below still render, which is enough to prove the endpoint works.
	if live := s.d.Live; live != nil {
		// Cameras report MIoT status codes; 4 means streaming. Anything else is a
		// camera that is not delivering frames, which is exactly what an alert is
		// about.
		if st := live.CameraStatuses(); len(st) > 0 {
			metric("kanjia_camera_status", "MIoT status code per camera (4 = streaming).", "gauge")
			for _, id := range sortedKeys(st) {
				fmt.Fprintf(&b, "kanjia_camera_status{camera=\"%s\"} %d\n", labelEsc(id), st[id])
			}
		}

		if rows := live.MotionStats(); len(rows) > 0 {
			metric("kanjia_motion_frames_total", "Frames sampled by the motion detector.", "counter")
			for _, m := range rows {
				fmt.Fprintf(&b, "kanjia_motion_frames_total{lens=\"%s\"} %d\n", labelEsc(m.Lens), m.Frames)
			}
			metric("kanjia_motion_events_total", "Motion events produced.", "counter")
			for _, m := range rows {
				fmt.Fprintf(&b, "kanjia_motion_events_total{lens=\"%s\"} %d\n", labelEsc(m.Lens), m.Events)
			}
			metric("kanjia_motion_score", "Share of unmasked cells that changed on the last sample.", "gauge")
			for _, m := range rows {
				fmt.Fprintf(&b, "kanjia_motion_score{lens=\"%s\"} %s\n", labelEsc(m.Lens), val(m.LastScore))
			}
			metric("kanjia_motion_changed_cells", "Cells that changed on the last sample (out of 256).", "gauge")
			for _, m := range rows {
				fmt.Fprintf(&b, "kanjia_motion_changed_cells{lens=\"%s\"} %d\n", labelEsc(m.Lens), m.LastChanged)
			}
		}

		if rows := live.AIStatus().Lenses; len(rows) > 0 {
			metric("kanjia_ai_frames_total", "Frames offered to the detector.", "counter")
			for _, a := range rows {
				fmt.Fprintf(&b, "kanjia_ai_frames_total{lens=\"%s\"} %d\n", labelEsc(a.Lens), a.Frames)
			}
			metric("kanjia_ai_events_total", "AI events produced.", "counter")
			for _, a := range rows {
				fmt.Fprintf(&b, "kanjia_ai_events_total{lens=\"%s\"} %d\n", labelEsc(a.Lens), a.Events)
			}
			metric("kanjia_ai_skipped_still_total", "Frames skipped before inference because nothing moved.", "counter")
			for _, a := range rows {
				fmt.Fprintf(&b, "kanjia_ai_skipped_still_total{lens=\"%s\"} %d\n", labelEsc(a.Lens), a.SkippedStill)
			}
			metric("kanjia_ai_dropped_static_total", "Detections dropped as a fixed scene object.", "counter")
			for _, a := range rows {
				fmt.Fprintf(&b, "kanjia_ai_dropped_static_total{lens=\"%s\"} %d\n", labelEsc(a.Lens), a.DroppedStatic)
			}
			metric("kanjia_ai_dropped_still_total", "Detections dropped because no motion was under the box.", "counter")
			for _, a := range rows {
				fmt.Fprintf(&b, "kanjia_ai_dropped_still_total{lens=\"%s\"} %d\n", labelEsc(a.Lens), a.DroppedStill)
			}
			metric("kanjia_ai_dropped_transient_total", "Detections dropped because they lasted a single frame.", "counter")
			for _, a := range rows {
				fmt.Fprintf(&b, "kanjia_ai_dropped_transient_total{lens=\"%s\"} %d\n", labelEsc(a.Lens), a.DroppedTransient)
			}
			metric("kanjia_ai_latency_ms", "Inference time of the last frame.", "gauge")
			for _, a := range rows {
				fmt.Fprintf(&b, "kanjia_ai_latency_ms{lens=\"%s\"} %d\n", labelEsc(a.Lens), a.LatencyMS)
			}
		}

		if rows := live.RecorderStats(); len(rows) > 0 {
			metric("kanjia_recorder_segments_total", "Segments written since start.", "counter")
			for _, r := range rows {
				fmt.Fprintf(&b, "kanjia_recorder_segments_total{lens=\"%s\"} %d\n", labelEsc(r.Lens), r.Segments)
			}
			metric("kanjia_recorder_bytes", "Bytes written since start.", "counter")
			for _, r := range rows {
				fmt.Fprintf(&b, "kanjia_recorder_bytes{lens=\"%s\"} %d\n", labelEsc(r.Lens), r.Bytes)
			}
			metric("kanjia_recorder_dropped_total", "Frames dropped by the recorder.", "counter")
			for _, r := range rows {
				fmt.Fprintf(&b, "kanjia_recorder_dropped_total{lens=\"%s\"} %d\n", labelEsc(r.Lens), r.Dropped)
			}
			metric("kanjia_recorder_open", "Whether a segment is currently being written.", "gauge")
			for _, r := range rows {
				if r.Open {
					fmt.Fprintf(&b, "kanjia_recorder_open{lens=\"%s\"} 1\n", labelEsc(r.Lens))
				} else {
					fmt.Fprintf(&b, "kanjia_recorder_open{lens=\"%s\"} 0\n", labelEsc(r.Lens))
				}
			}
			// Waiting for a keyframe is not the same as recording: the file is
			// open and nothing is being written into it. It is the state that
			// stayed invisible for 38 minutes.
			metric("kanjia_recorder_waiting_keyframe", "The recorder is holding frames until a keyframe arrives.", "gauge")
			for _, r := range rows {
				if r.WaitingKey {
					fmt.Fprintf(&b, "kanjia_recorder_waiting_keyframe{lens=\"%s\"} 1\n", labelEsc(r.Lens))
				} else {
					fmt.Fprintf(&b, "kanjia_recorder_waiting_keyframe{lens=\"%s\"} 0\n", labelEsc(r.Lens))
				}
			}
			metric("kanjia_recorder_segment_errors_total", "Segments whose flush or close failed.", "counter")
			for _, r := range rows {
				fmt.Fprintf(&b, "kanjia_recorder_segment_errors_total{lens=\"%s\"} %d\n", labelEsc(r.Lens), r.SegErrors)
			}
			// The index only learns about a segment when it closes, so "last end"
			// cannot answer "is it recording now". This can.
			metric("kanjia_recorder_last_write_age_seconds", "Seconds since a frame last reached the open segment (-1 = no segment open).", "gauge")
			for _, r := range rows {
				age := int64(-1)
				if r.Open && r.LastWriteMS > 0 {
					age = (nowMS - r.LastWriteMS) / 1000
				}
				fmt.Fprintf(&b, "kanjia_recorder_last_write_age_seconds{lens=\"%s\"} %d\n", labelEsc(r.Lens), age)
			}
			// A viewer that never goes away means a transcode is running for nobody.
			if v := live.WebRTCViewers(); len(v) > 0 {
				metric("kanjia_webrtc_viewers", "WebRTC viewers attached, by lens.", "gauge")
				for _, lens := range sortedKeys(v) {
					fmt.Fprintf(&b, "kanjia_webrtc_viewers{lens=\"%s\"} %d\n", labelEsc(lens), v[lens])
				}
			}
		}

		// "Online" is a status code from the camera SDK; it says nothing about
		// whether frames are arriving, whether an IDR is among them, or whether
		// anyone is consuming them. These metrics answer those questions so a
		// silent stall is visible without a login.
		if rep := live.MediaHealth(ctx); len(rep.Cameras) > 0 {
			metric("kanjia_hub_keyframe_age_seconds", "Seconds since the last keyframe of a camera session.", "gauge")
			for _, c := range rep.Cameras {
				if c.LastKeyMS == 0 {
					continue
				}
				fmt.Fprintf(&b, "kanjia_hub_keyframe_age_seconds{camera=\"%s\"} %s\n",
					labelEsc(c.ID), val(float64(c.KeyframeAgeMS)/1000))
			}
			metric("kanjia_hub_record_consumers", "Recording/AI consumers attached to a camera (1 = attended).", "gauge")
			for _, c := range rep.Cameras {
				fmt.Fprintf(&b, "kanjia_hub_record_consumers{camera=\"%s\"} %d\n", labelEsc(c.ID), c.RecordSubs)
			}
			metric("kanjia_hub_viewers", "Display consumers attached to a camera.", "gauge")
			for _, c := range rep.Cameras {
				fmt.Fprintf(&b, "kanjia_hub_viewers{camera=\"%s\"} %d\n", labelEsc(c.ID), c.Viewers)
			}
			metric("kanjia_hub_viewers_stalled", "Viewers waiting for a keyframe. They never restart the camera.", "gauge")
			for _, c := range rep.Cameras {
				fmt.Fprintf(&b, "kanjia_hub_viewers_stalled{camera=\"%s\"} %d\n", labelEsc(c.ID), c.ViewersStalled)
			}
			metric("kanjia_hub_viewers_expired", "Viewers the hub closed because no keyframe arrived in time (they reconnect).", "counter")
			for _, c := range rep.Cameras {
				fmt.Fprintf(&b, "kanjia_hub_viewers_expired{camera=\"%s\"} %d\n", labelEsc(c.ID), c.ViewersExpired)
			}
			metric("kanjia_hub_down_ms", "Measured outage before the current session, in milliseconds (-1 = not measured).", "gauge")
			for _, c := range rep.Cameras {
				fmt.Fprintf(&b, "kanjia_hub_down_ms{camera=\"%s\"} %d\n", labelEsc(c.ID), c.DownMS)
			}
			metric("kanjia_hub_outage_ms", "Whole outage chain that ended when this session produced its first frame, in milliseconds (-1 = not measured).", "gauge")
			for _, c := range rep.Cameras {
				fmt.Fprintf(&b, "kanjia_hub_outage_ms{camera=\"%s\"} %d\n", labelEsc(c.ID), c.OutageMS)
			}
		}
	}

	// Log volume. A warn counter that keeps climbing is the cheapest "something
	// is wrong" signal there is, and the same numbers feed GET /api/logs.
	if sink := s.d.Logs; sink != nil {
		if counts := sink.Counts(); len(counts) > 0 {
			metric("kanjia_log_entries_total", "Log lines recorded since start, by level.", "counter")
			for _, lv := range []string{"debug", "info", "warn", "error"} {
				fmt.Fprintf(&b, "kanjia_log_entries_total{level=\"%s\"} %d\n", lv, counts[lv])
			}
		}
	}

	// Open event streams. Zero while the phone is asleep, one to four when
	// someone is watching; a number stuck at the cap means a client died
	// without closing its socket.
	if s.d.Live != nil {
		metric("kanjia_event_streams", "Open SSE streams to /api/events/stream.", "gauge")
		fmt.Fprintf(&b, "kanjia_event_streams %d\n", s.d.Live.EventStreamCount())
	}

	// Storage: free space is the signal the disk_low alert watches, so it needs
	// to be scrapeable rather than only visible in the settings page.
	if sum := s.buildStorageSummary(ctx); sum.Recordings.Path != "" {
		metric("kanjia_storage_total_bytes", "Total size of a storage root.", "gauge")
		fmt.Fprintf(&b, "kanjia_storage_total_bytes{path=\"recordings\"} %d\n", sum.Recordings.TotalByte)
		metric("kanjia_storage_free_bytes", "Free space on a storage root.", "gauge")
		fmt.Fprintf(&b, "kanjia_storage_free_bytes{path=\"recordings\"} %d\n", sum.Recordings.FreeByte)
		metric("kanjia_recordings_bytes", "Bytes of recording indexed in the database.", "gauge")
		fmt.Fprintf(&b, "kanjia_recordings_bytes %d\n", sum.Bytes)
		metric("kanjia_recordings_segments", "Recording segments indexed in the database.", "gauge")
		fmt.Fprintf(&b, "kanjia_recordings_segments %d\n", sum.Count)
	}

	if n, err := s.d.Store.CountOpenAlerts(ctx); err == nil {
		metric("kanjia_alerts_open", "Alerts that are still unresolved.", "gauge")
		fmt.Fprintf(&b, "kanjia_alerts_open %d\n", n)
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// labelEsc escapes a label value per the exposition format: backslash, double
// quote and newline. Anything else (including UTF-8) passes through.
func labelEsc(s string) string {
	if !strings.ContainsAny(s, "\\\"\n") {
		return s
	}
	r := strings.NewReplacer("\\", `\\`, "\"", `\"`, "\n", `\n`)
	return r.Replace(s)
}

// sortedKeys keeps the output stable so diffs between two scrapes only show
// real changes.
func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
