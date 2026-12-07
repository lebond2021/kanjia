package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"kanjia/internal/store"
)

// Alert kinds. They are stored verbatim and rendered by the UI, so they are
// part of the API contract.
const (
	AlertCameraOffline = "camera_offline"
	AlertDiskLow       = "disk_low"
	AlertDiskFailing   = "disk_failing"
	AlertRecordGap     = "record_gap"
)

const (
	alertTick         = 30 * time.Second
	alertOfflineGrace = 60 * time.Second
	alertGapGrace     = 15 * time.Minute
	alertDiskFreePct  = 5.0
	alertPruneAge     = 30 * 24 * time.Hour
	alertPushTimeout  = 10 * time.Second
)

// alertWatch remembers since when a condition has been true. Without it a
// camera that drops for ten seconds would page; with it the first alert waits
// for the grace period and the recovery clears the timer.
type alertWatch struct {
	mu    sync.Mutex
	since map[string]time.Time
}

// hold reports whether the condition has held for at least d, along with the
// moment it started. bad=false clears the timer.
func (w *alertWatch) hold(key string, bad bool, d time.Duration, now time.Time) (bool, time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.since == nil {
		w.since = map[string]time.Time{}
	}
	if !bad {
		delete(w.since, key)
		return false, time.Time{}
	}
	t, ok := w.since[key]
	if !ok {
		w.since[key] = now
		t = now
	}
	return now.Sub(t) >= d, t
}

// CameraStatuses snapshots the last MIoT status code per camera id. A camera
// that never connected has no entry, which the alert loop reads as offline.
func (r *Runtime) CameraStatuses() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int, len(r.camStatus))
	for id, st := range r.camStatus {
		out[id] = st
	}
	return out
}

// Alerts lists stored alerts, newest first.
func (r *Runtime) Alerts(ctx context.Context, open bool, limit int) ([]store.Alert, error) {
	if r.st == nil {
		return nil, nil
	}
	return r.st.ListAlerts(ctx, store.AlertFilter{Open: open, Limit: limit})
}

// AckAlert marks one alert as seen.
func (r *Runtime) AckAlert(ctx context.Context, id int64) error {
	if r.st == nil {
		return store.ErrNotFound
	}
	return r.st.AckAlert(ctx, id, time.Now().UnixMilli())
}

// alertsLoop is the P0-1 watchdog: cameras, recording and disk.
func (r *Runtime) alertsLoop() {
	defer r.wg.Done()
	ctx := r.ctx
	tick := time.NewTicker(alertTick)
	defer tick.Stop()
	// Check once shortly after start: a camera that never connects should show
	// up within a minute, not after a full tick.
	first := time.NewTimer(5 * time.Second)
	defer first.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
		case <-tick.C:
		}
		if err := r.checkAlerts(ctx, time.Now()); err != nil {
			r.log.Warn("alerts: check failed", "err", err)
		}
	}
}

func (r *Runtime) checkAlerts(ctx context.Context, now time.Time) error {
	if r.st == nil || r.stopping.Load() {
		return nil
	}
	nowMS := now.UnixMilli()
	cams, err := r.st.ListCameras(ctx)
	if err != nil {
		return err
	}
	statuses := r.CameraStatuses()

	for _, c := range cams {
		st, seen := statuses[c.ID]
		online := seen && st == 4
		key := AlertCameraOffline + "|" + c.ID
		bad, since := r.alerts.hold(key, !online, alertOfflineGrace, now)
		if bad {
			detail := fmt.Sprintf("相机 %s 已离线 %s", c.Name, shortDur(now.Sub(since)))
			switch {
			case strings.TrimSpace(c.Host) == "":
				// The cloud had no LAN address for this camera, so no session can
				// ever start. Say that instead of "offline", which reads like a
				// cable came loose.
				detail = fmt.Sprintf("相机 %s 没有局域网地址，本机连不上（可能在别的网络）", c.Name)
			case seen:
				detail = fmt.Sprintf("相机 %s 已离线 %s（状态码 %d）", c.Name, shortDur(now.Sub(since)), st)
			default:
				detail = fmt.Sprintf("相机 %s 自启动以来没有连上", c.Name)
			}
			r.raiseAlert(ctx, store.Alert{Kind: AlertCameraOffline, Subject: c.ID, Detail: detail, LastMS: nowMS})
		} else if online {
			// Only a camera that is actually streaming clears the alert. The grace
			// window after a restart would otherwise resolve and re-raise the same
			// alert every time the process comes back.
			r.resolveAlert(ctx, AlertCameraOffline, c.ID, nowMS)
		}

		lenses, err := r.st.ListLenses(ctx, c.ID)
		if err != nil {
			return err
		}
		for _, l := range lenses {
			if !l.Record || !l.Enabled {
				r.resolveAlert(ctx, AlertRecordGap, l.ID, nowMS)
				continue
			}
			// A camera that is offline explains the gap; paging for both would
			// bury the real cause.
			end, err := r.st.LastSegmentEnd(ctx, l.ID)
			if err != nil {
				return err
			}
			bad := online && end > 0 && nowMS-end > alertGapGrace.Milliseconds()
			if active, _ := r.alerts.hold(AlertRecordGap+"|"+l.ID, bad, 0, now); active {
				detail := fmt.Sprintf("镜头 %s 已经 %s 没有录像（最后一段结束于 %s）",
					l.Name, shortDur(time.Duration(nowMS-end)*time.Millisecond),
					time.UnixMilli(end).Format("15:04:05"))
				r.raiseAlert(ctx, store.Alert{Kind: AlertRecordGap, Subject: l.ID, Detail: detail, LastMS: nowMS})
			} else {
				r.resolveAlert(ctx, AlertRecordGap, l.ID, nowMS)
			}
		}
	}

	// Disk: the recorder stops writing at the watermark, so this one has to be
	// loud. It is evaluated on the recordings volume, not on /.
	dir := r.cfg.Storage.RecordingsDir
	if dir == "" {
		dir = r.cfg.DataDir
	}
	if free, total := diskFree(dir); total > 0 {
		pct := float64(free) / float64(total) * 100
		bad, _ := r.alerts.hold("disk", pct < alertDiskFreePct, alertTick, now)
		if bad {
			detail := fmt.Sprintf("录像盘剩余 %.1f%%（可用 %.1f GB / 共 %.1f GB）",
				pct, float64(free)/1e9, float64(total)/1e9)
			r.raiseAlert(ctx, store.Alert{Kind: AlertDiskLow, Subject: "recordings", Detail: detail, LastMS: nowMS})
		} else {
			r.resolveAlert(ctx, AlertDiskLow, "recordings", nowMS)
		}
	}

	// SMART: the only warning before the recordings are gone. smartctl is
	// optional — without it this does nothing rather than crying wolf.
	failing := map[string]bool{}
	for _, d := range r.DiskHealth(ctx) {
		failing[d.Name] = true
	}
	for _, d := range r.Disks(ctx) {
		if !failing[d.Name] {
			r.resolveAlert(ctx, AlertDiskFailing, d.Name, nowMS)
			continue
		}
		if bad, _ := r.alerts.hold(AlertDiskFailing+"|"+d.Name, true, alertTick, now); bad {
			detail := fmt.Sprintf("磁盘 %s（%s）的 SMART 报故障，剩余寿命不可信，建议尽快换盘", d.Name, d.Model)
			r.raiseAlert(ctx, store.Alert{Kind: AlertDiskFailing, Subject: d.Name, Detail: detail, LastMS: nowMS})
		}
	}

	if nowMS%60000 < alertTick.Milliseconds() {
		if n, err := r.st.PruneAlerts(ctx, now.Add(-alertPruneAge).UnixMilli()); err == nil && n > 0 {
			r.log.Info("alerts: pruned", "rows", n)
		}
	}
	return nil
}

// holdBool was folded into hold; nothing else to see here.

func (r *Runtime) raiseAlert(ctx context.Context, a store.Alert) {
	saved, created, err := r.st.RaiseAlert(ctx, a)
	if err != nil {
		r.log.Warn("alerts: store raise", "kind", a.Kind, "err", err)
		return
	}
	if !created {
		return
	}
	r.log.Warn("alert raised", "kind", saved.Kind, "subject", saved.Subject, "detail", saved.Detail)
	r.publishAlert(saved)
	r.notifyAlert(ctx, saved)
}

func (r *Runtime) resolveAlert(ctx context.Context, kind, subject string, atMS int64) {
	closed, err := r.st.ResolveAlert(ctx, kind, subject, atMS)
	if err != nil {
		r.log.Warn("alerts: store resolve", "kind", kind, "err", err)
		return
	}
	if closed {
		r.log.Info("alert resolved", "kind", kind, "subject", subject)
	}
}

// notifyAlert pushes a new alert to the channels that are configured. Alert
// pushes deliberately ignore the event filters (type, score, quiet hours): an
// offline camera at 03:00 is exactly what the operator wants to hear about.
func (r *Runtime) notifyAlert(ctx context.Context, a store.Alert) {
	n := r.cfg.Notify
	if !n.Enabled {
		return
	}
	title := "看家提醒 · " + AlertKindLabel(a.Kind)
	body := a.Detail
	if a.Subject != "" {
		body += "\n对象：" + a.Subject
	}
	body += "\n时间：" + time.UnixMilli(a.LastMS).Format("2006-01-02 15:04:05")

	ctx, cancel := context.WithTimeout(ctx, alertPushTimeout)
	defer cancel()

	if u := strings.TrimSpace(n.NtfyURL); u != "" {
		if err := pushNtfy(ctx, u, n.NtfyToken, title, body, a.Kind); err != nil {
			r.log.Warn("alerts: ntfy failed", "err", err)
		}
	}
	if n.TelegramToken != "" && n.TelegramChatID != "" {
		if err := pushTelegram(ctx, n.TelegramToken, n.TelegramChatID, title+"\n"+body); err != nil {
			r.log.Warn("alerts: telegram failed", "err", err)
		}
	}
	if u := strings.TrimSpace(n.WebhookURL); u != "" {
		payload, _ := json.Marshal(map[string]any{
			"type": "alert", "kind": a.Kind, "subject": a.Subject,
			"detail": a.Detail, "at_ms": a.LastMS, "title": title,
		})
		if err := r.postWebhook(u, payload); err != nil {
			r.log.Warn("alerts: webhook failed", "err", err)
		}
	}
}

// AlertKindLabel maps a stored kind to the Chinese label the UI shows.
func AlertKindLabel(kind string) string {
	switch kind {
	case AlertCameraOffline:
		return "相机离线"
	case AlertDiskLow:
		return "磁盘空间不足"
	case AlertDiskFailing:
		return "磁盘即将故障"
	case AlertRecordGap:
		return "录像中断"
	default:
		return kind
	}
}

// pushNtfy posts to an ntfy topic. ntfy takes the message as the raw body and
// the metadata in headers, which is why this is not JSON.
func pushNtfy(ctx context.Context, endpoint, token, title, body, kind string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", encodeHeader(title))
	req.Header.Set("Tags", alertTags(kind))
	req.Header.Set("Priority", alertPriority(kind))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return doPush(req)
}

func pushTelegram(ctx context.Context, token, chatID, text string) error {
	form := url.Values{}
	form.Set("chat_id", chatID)
	form.Set("text", text)
	form.Set("disable_web_page_preview", "true")
	u := "https://api.telegram.org/bot" + token + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return doPush(req)
}

func doPush(req *http.Request) error {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 {
		return nil
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("push %s: %s", resp.Status, strings.TrimSpace(string(msg)))
}

// encodeHeader keeps non-ASCII titles from breaking net/http's header writer.
func encodeHeader(s string) string {
	return url.PathEscape(s)
}

func alertPriority(kind string) string {
	if kind == AlertDiskLow {
		return "urgent"
	}
	return "high"
}

func alertTags(kind string) string {
	switch kind {
	case AlertCameraOffline:
		return "camera,offline"
	case AlertDiskLow:
		return "floppy_disk,warning"
	default:
		return "warning"
	}
}

// shortDur renders a duration the way a person reads it: "3 分 20 秒".
func shortDur(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分 %d 秒", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d 小时 %d 分", int(d.Hours()), int(d.Minutes())%60)
}
