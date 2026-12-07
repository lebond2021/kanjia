package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"kanjia/internal/config"
	"kanjia/internal/runtime"
	"kanjia/internal/store"
)

// schedulePayload is the wire form of a weekly plan window. Days is a
// Monday-first bitmask (1 = Monday … 64 = Sunday).
type schedulePayload struct {
	ID       int64  `json:"id,omitempty"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Days     int    `json:"days"`
	StartMin int    `json:"start_min"`
	EndMin   int    `json:"end_min"`
	LensID   string `json:"lens_id"`
	Motion   bool   `json:"motion"`
	AI       bool   `json:"ai"`
	Notify   bool   `json:"notify"`
}

func scheduleFromPayload(p schedulePayload) store.Schedule {
	return store.Schedule{
		ID: p.ID, Name: strings.TrimSpace(p.Name), Enabled: p.Enabled, Days: p.Days,
		StartMin: p.StartMin, EndMin: p.EndMin, LensID: strings.TrimSpace(p.LensID),
		Motion: p.Motion, AI: p.AI, Notify: p.Notify,
	}
}

func (s *Server) validateSchedule(w http.ResponseWriter, p schedulePayload) bool {
	fail := func(field, msg string) bool {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "invalid_schedule", "fields": []config.FieldError{{Field: field, Message: msg}},
		})
		return false
	}
	if strings.TrimSpace(p.Name) == "" {
		return fail("name", "计划名称不能为空")
	}
	if p.Days == 0 || p.Days&^127 != 0 {
		return fail("days", "至少选择一天（位掩码 1–127，周一为第 0 位）")
	}
	if p.StartMin < 0 || p.StartMin > 1439 || p.EndMin < 0 || p.EndMin > 1439 {
		return fail("start_min", "时间必须在 00:00–23:59 之间")
	}
	if p.StartMin == p.EndMin {
		return fail("end_min", "开始与结束时间不能相同")
	}
	if p.LensID != "" {
		if _, err := s.d.Store.GetLens(context.Background(), p.LensID); err != nil {
			return fail("lens_id", "镜头不存在："+p.LensID)
		}
	}
	return true
}

func (s *Server) refreshPlans() {
	if s.d.Live != nil {
		s.d.Live.RefreshPlans()
	}
}

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	rows, err := s.d.Store.ListSchedules(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "store", "message": err.Error()})
		return
	}
	if rows == nil {
		rows = []store.Schedule{}
	}
	now := nowTime()
	active := make([]bool, len(rows))
	for i, sc := range rows {
		active[i] = runtime.ScheduleActive(sc, now)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedules": rows, "active": active, "now_ms": now.UnixMilli()})
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	var p schedulePayload
	if err := decodeJSON(w, r, &p); err != nil {
		writeErr(w, err)
		return
	}
	if !s.validateSchedule(w, p) {
		return
	}
	sc, err := s.d.Store.CreateSchedule(r.Context(), scheduleFromPayload(p))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_schedule", "message": err.Error()})
		return
	}
	s.refreshPlans()
	_ = s.d.Store.Audit(r.Context(), "admin", "schedule.create", sc.Name, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedule": sc})
}

// schedulePatch is a partial update: only the fields present in the JSON body
// are applied, so the UI can flip `enabled` without resending the window.
type schedulePatch struct {
	Name     *string `json:"name"`
	Enabled  *bool   `json:"enabled"`
	Days     *int    `json:"days"`
	StartMin *int    `json:"start_min"`
	EndMin   *int    `json:"end_min"`
	LensID   *string `json:"lens_id"`
	Motion   *bool   `json:"motion"`
	AI       *bool   `json:"ai"`
	Notify   *bool   `json:"notify"`
}

func (p schedulePatch) apply(sc store.Schedule) schedulePayload {
	out := schedulePayload{
		ID: sc.ID, Name: sc.Name, Enabled: sc.Enabled, Days: sc.Days,
		StartMin: sc.StartMin, EndMin: sc.EndMin, LensID: sc.LensID,
		Motion: sc.Motion, AI: sc.AI, Notify: sc.Notify,
	}
	if p.Name != nil {
		out.Name = *p.Name
	}
	if p.Enabled != nil {
		out.Enabled = *p.Enabled
	}
	if p.Days != nil {
		out.Days = *p.Days
	}
	if p.StartMin != nil {
		out.StartMin = *p.StartMin
	}
	if p.EndMin != nil {
		out.EndMin = *p.EndMin
	}
	if p.LensID != nil {
		out.LensID = *p.LensID
	}
	if p.Motion != nil {
		out.Motion = *p.Motion
	}
	if p.AI != nil {
		out.AI = *p.AI
	}
	if p.Notify != nil {
		out.Notify = *p.Notify
	}
	return out
}

func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var patch schedulePatch
	if err := decodeJSON(w, r, &patch); err != nil {
		writeErr(w, err)
		return
	}
	cur, err := s.d.Store.GetSchedule(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "计划不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "store", "message": err.Error()})
		return
	}
	p := patch.apply(cur)
	p.ID = id
	if !s.validateSchedule(w, p) {
		return
	}
	sc, err := s.d.Store.UpdateSchedule(r.Context(), scheduleFromPayload(p))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "计划不存在"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_schedule", "message": err.Error()})
		return
	}
	s.refreshPlans()
	_ = s.d.Store.Audit(r.Context(), "admin", "schedule.update", sc.Name, clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "schedule": sc})
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.d.Store.DeleteSchedule(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "计划不存在"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "store", "message": err.Error()})
		return
	}
	s.refreshPlans()
	_ = s.d.Store.Audit(r.Context(), "admin", "schedule.delete", "id="+r.PathValue("id"), clientIP(r, s.d.Cfg.HTTP.TrustProxy))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// planStates exposes the schedules verdict per running lens, so the UI can show
// "此刻生效中" without polling every lens separately.
func (s *Server) handlePlanStates(w http.ResponseWriter, r *http.Request) {
	rows, err := s.d.Store.ListSchedules(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "store", "message": err.Error()})
		return
	}
	now := nowTime()
	out := make([]map[string]any, 0, len(rows))
	for _, sc := range rows {
		out = append(out, map[string]any{
			"id": sc.ID, "name": sc.Name, "lens_id": sc.LensID,
			"active":    runtime.ScheduleActive(sc, now),
			"days_text": runtime.DayLabels(sc.Days),
			"window":    clockText(sc.StartMin) + "–" + clockText(sc.EndMin),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "now_ms": now.UnixMilli(), "plans": out})
}

func nowTime() time.Time { return time.Now() }

func clockText(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }
