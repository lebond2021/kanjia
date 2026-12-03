package httpapi

import (
	"encoding/json"
	"fmt"
	"math/bits"
	"net/http"
	"strconv"
	"time"

	"kanjia/internal/rules"
	"kanjia/internal/runtime"
	"kanjia/internal/store"
)

// zonesPayload is the exclude-rectangle set of one lens. Rectangles are given
// as [x, y, w, h] in 0..1 frame fractions.
type zonesPayload struct {
	Exclude [][4]float64 `json:"exclude"`
}

// lensMotionBlock is the per-lens detection override.
type lensMotionBlock struct {
	Enabled     *bool    `json:"enabled,omitempty"`
	Threshold   *float64 `json:"threshold,omitempty"`
	CooldownSec *int     `json:"cooldown_sec,omitempty"`
}

type lensAIBlock struct {
	Enabled *bool `json:"enabled,omitempty"`
}

// lensSettingsPayload is the whole per-lens settings blob the UI edits.
type lensSettingsPayload struct {
	Exclude [][4]float64    `json:"exclude"`
	Motion  lensMotionBlock `json:"motion"`
	AI      lensAIBlock     `json:"ai"`
}

// handleGetLensSettings returns the stored overrides plus the values that are
// actually in force, so the UI can say "继承全局" instead of guessing.
func (s *Server) handleGetLensSettings(w http.ResponseWriter, r *http.Request) {
	lens, err := s.d.Store.GetLens(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := lensSettingsPayload{Exclude: [][4]float64{}}
	if lens.Settings != "" {
		var p lensSettingsPayload
		if json.Unmarshal([]byte(lens.Settings), &p) == nil {
			if p.Exclude != nil {
				out.Exclude = p.Exclude
			}
			out.Motion = p.Motion
			out.AI = p.AI
		}
	}
	threshold := s.d.Cfg.Motion.Threshold
	cooldown := s.d.Cfg.Motion.CooldownSec
	source := "global"
	if s.d.Live != nil {
		threshold, cooldown, source = s.d.Live.EffectiveLens(lens.Settings)
	}
	// Detection switches resolve lens -> camera -> global; the UI shows all
	// three levels so "继承" is never a guess.
	camDet := runtime.CameraDetection{}
	if cam, err := s.d.Store.GetCamera(r.Context(), lens.CameraID); err == nil {
		camDet = runtime.ParseCameraDetection(cam.Settings)
	}
	st := runtime.ResolveDetection(s.d.Cfg.Motion.Enabled, s.d.Cfg.AI.Enabled, camDet, runtime.ParseLensOverrides(lens.Settings))
	writeJSON(w, http.StatusOK, map[string]any{
		"lens_id":   lens.ID,
		"camera_id": lens.CameraID,
		"settings":  out,
		"effective": map[string]any{"threshold": threshold, "cooldown_sec": cooldown, "source": source},
		"detection": st,
		"camera":    camDet.Detect,
		"global":    map[string]any{"motion": s.d.Cfg.Motion.Enabled, "ai": s.d.Cfg.AI.Enabled},
	})
}

// handlePutLensSettings stores the blob, validates the ranges, and applies the
// change to the running detector immediately.
func (s *Server) handlePutLensSettings(w http.ResponseWriter, r *http.Request) {
	lens, err := s.d.Store.GetLens(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	var p lensSettingsPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if len(p.Exclude) > 8 {
		writeErr(w, errBadRequest("最多 8 个排除区"))
		return
	}
	for _, rc := range p.Exclude {
		for _, v := range rc {
			if v < 0 || v > 1 {
				writeErr(w, errBadRequest("排除区坐标必须在 0..1 之间"))
				return
			}
		}
		if rc[2] <= 0 || rc[3] <= 0 {
			writeErr(w, errBadRequest("排除区宽高必须大于 0"))
			return
		}
		if rc[0]+rc[2] > 1.0 || rc[1]+rc[3] > 1.0 {
			writeErr(w, errBadRequest("排除区超出画面范围"))
			return
		}
	}
	if p.Motion.Threshold != nil {
		if v := *p.Motion.Threshold; v < 0.002 || v > 0.5 {
			writeErr(w, &apiError{Status: http.StatusBadRequest, Code: "invalid_setting",
				Msg: "motion.threshold 必须在 0.002 到 0.50 之间"})
			return
		}
	}
	if p.Motion.CooldownSec != nil {
		if v := *p.Motion.CooldownSec; v < 0 || v > 3600 {
			writeErr(w, &apiError{Status: http.StatusBadRequest, Code: "invalid_setting",
				Msg: "motion.cooldown_sec 必须在 0 到 3600 之间"})
			return
		}
	}

	// Keep unknown keys in the blob; replace only the blocks we own.
	blob := map[string]json.RawMessage{}
	if lens.Settings != "" {
		_ = json.Unmarshal([]byte(lens.Settings), &blob)
	}
	ex, _ := json.Marshal(p.Exclude)
	blob["exclude"] = ex
	mo, _ := json.Marshal(p.Motion)
	blob["motion"] = mo
	aiBlob, _ := json.Marshal(p.AI)
	blob["ai"] = aiBlob
	merged, err := json.Marshal(blob)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Store.UpdateLensSettings(r.Context(), lens.ID, string(merged)); err != nil {
		writeErr(w, err)
		return
	}
	if s.d.Live != nil {
		s.d.Live.SetLensOverrides(lens.ID, string(merged))
		// Threshold, cooldown and zone edits are applied live above. Switching a
		// detector on or off changes whether the decode pipeline should exist at
		// all, which is done by swapping the lens pipeline — the camera session
		// stays up (reopening a MIoT session in-process crashes the library).
		if p.Motion.Enabled != nil || p.AI.Enabled != nil {
			cam, err := s.d.Store.GetCamera(r.Context(), lens.CameraID)
			if err == nil {
				updated := lens
				updated.Settings = string(merged)
				motion, ai := lensPipeline(s.d.Cfg, updated, cam.Settings)
				s.d.Live.SetLensDetection(r.Context(), lens.ID, motion, ai, string(merged))
			}
		}
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "lens.settings", lens.ID, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": p})
}

// handleGetZones keeps the old, narrower shape working.
func (s *Server) handleGetZones(w http.ResponseWriter, r *http.Request) {
	lens, err := s.d.Store.GetLens(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := zonesPayload{Exclude: [][4]float64{}}
	if lens.Settings != "" {
		var p zonesPayload
		if json.Unmarshal([]byte(lens.Settings), &p) == nil && p.Exclude != nil {
			out.Exclude = p.Exclude
		}
	}
	// Report the mask the detector is actually using, not just what is stored:
	// "the zone is saved but not applied" was a real failure mode and it is
	// invisible from the UI otherwise.
	resp := map[string]any{"ok": true, "exclude": out.Exclude}
	if s.d.Live != nil {
		if mask, applied := s.d.Live.LensZoneMask(lens.ID); applied {
			resp["applied"] = true
			resp["mask_bits"] = fmt.Sprintf("%016x", mask)
			resp["masked_cells"] = bits.OnesCount64(mask)
		} else {
			resp["applied"] = false
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutZones(w http.ResponseWriter, r *http.Request) {
	lens, err := s.d.Store.GetLens(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	var p zonesPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if len(p.Exclude) > 8 {
		writeErr(w, errBadRequest("at most 8 exclusion zones"))
		return
	}
	for _, rc := range p.Exclude {
		for _, v := range rc {
			if v < 0 || v > 1 {
				writeErr(w, errBadRequest("zone coordinates must be within 0..1"))
				return
			}
		}
		if rc[2] <= 0 || rc[3] <= 0 {
			writeErr(w, errBadRequest("zone width and height must be positive"))
			return
		}
		if rc[0]+rc[2] > 1.0 || rc[1]+rc[3] > 1.0 {
			writeErr(w, errBadRequest("zone exceeds frame bounds"))
			return
		}
	}

	// Keep whatever else lives in the settings blob, replace only "exclude".
	blob := map[string]json.RawMessage{}
	if lens.Settings != "" {
		_ = json.Unmarshal([]byte(lens.Settings), &blob)
	}
	raw, err := json.Marshal(p.Exclude)
	if err != nil {
		writeErr(w, err)
		return
	}
	blob["exclude"] = raw
	merged, err := json.Marshal(blob)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Store.UpdateLensSettings(r.Context(), lens.ID, string(merged)); err != nil {
		writeErr(w, err)
		return
	}
	if s.d.Live != nil {
		s.d.Live.SetLensZones(lens.ID, p.Exclude)
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "lens.zones", lens.ID, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "exclude": p.Exclude})
}

// rulesPayload is the region-rule set of one lens. The engine that consumes it
// lives in internal/rules; the API only stores and validates.
type rulesPayload struct {
	Rules []rules.Rule `json:"rules"`
}

const maxLensRules = 16

func (s *Server) handleGetLensRules(w http.ResponseWriter, r *http.Request) {
	lens, err := s.d.Store.GetLens(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	rs, perr := rules.Parse(lens.Settings)
	if perr != nil {
		// Stored rules that no longer validate must not look like "no rules".
		writeErr(w, &apiError{Status: http.StatusInternalServerError, Code: "invalid_rules",
			Msg: "已保存的区域规则无法解析：" + perr.Error()})
		return
	}
	if rs == nil {
		rs = []rules.Rule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"lens_id":    lens.ID,
		"rules":      rs,
		"count":      len(rs),
		"kinds":      []string{rules.KindInclude, rules.KindLine, rules.KindDwell},
		"directions": []string{"any", "in", "out"},
	})
}

func (s *Server) handlePutLensRules(w http.ResponseWriter, r *http.Request) {
	lens, err := s.d.Store.GetLens(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	var p rulesPayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if len(p.Rules) > maxLensRules {
		writeErr(w, errBadRequest(fmt.Sprintf("最多 %d 条区域规则", maxLensRules)))
		return
	}
	// Validate by round-tripping through the parser, so the API and the runtime
	// engine agree on what a valid rule is.
	raw, err := json.Marshal(p.Rules)
	if err != nil {
		writeErr(w, err)
		return
	}
	if _, perr := rules.Parse(`{"rules":` + string(raw) + `}`); perr != nil {
		writeErr(w, errBadRequest("区域规则不合法："+perr.Error()))
		return
	}

	blob := map[string]json.RawMessage{}
	if lens.Settings != "" {
		_ = json.Unmarshal([]byte(lens.Settings), &blob)
	}
	blob["rules"] = raw
	merged, err := json.Marshal(blob)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Store.UpdateLensSettings(r.Context(), lens.ID, string(merged)); err != nil {
		writeErr(w, err)
		return
	}
	if s.d.Live != nil {
		s.d.Live.SetLensOverrides(lens.ID, string(merged))
	}
	_ = s.d.Store.Audit(r.Context(), "admin", "lens.rules", lens.ID, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(p.Rules), "rules": p.Rules})
}

// handleSeries returns an hourly (or custom bucket) event histogram.
func (s *Server) handleSeries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	to := parseInt64Or(q.Get("to"), time.Now().UnixMilli())
	from := parseInt64Or(q.Get("from"), to-24*3600_000)
	bucket := int64(3600_000)
	switch q.Get("bucket") {
	case "15m":
		bucket = 900_000
	case "hour", "":
		bucket = 3600_000
	case "day":
		bucket = 86400_000
	default:
		writeErr(w, errBadRequest("bucket must be 15m, hour or day"))
		return
	}
	points, err := s.d.Store.EventSeries(r.Context(), from, to, bucket, q.Get("lens"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if points == nil {
		points = []store.SeriesPoint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from_ms": from,
		"to_ms":   to,
		"bucket":  bucket,
		"points":  points,
	})
}

func parseInt64Or(s string, fallback int64) int64 {
	if v, err := strconv.ParseInt(s, 10, 64); err == nil && v > 0 {
		return v
	}
	return fallback
}
