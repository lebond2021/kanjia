package runtime

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"kanjia/internal/config"
	"kanjia/internal/mqttbridge"
	mail "kanjia/internal/notify"
	"kanjia/internal/store"
	"kanjia/internal/version"
)

// notifyPayload is the JSON body posted to the webhook.
type notifyPayload struct {
	ID         int64           `json:"id"`
	Lens       string          `json:"lens"`
	Camera     string          `json:"camera"`
	Type       string          `json:"type"`
	Score      float64         `json:"score"`
	HasPerson  bool            `json:"has_person"`
	StartMS    int64           `json:"start_ms"`
	EndMS      int64           `json:"end_ms"`
	Detections json.RawMessage `json:"detections,omitempty"`
	ThumbURL   string          `json:"thumb_url,omitempty"`
	ClipURL    string          `json:"clip_url,omitempty"`
}

// shouldNotify applies the alerting policy. It is deliberately pure so the
// rules (type filter, score floor, quiet hours) can be tested without a Runtime.
//
// A rejected event is never a rejected recording: the segments and the event
// row are written before this runs.
func shouldNotify(ev store.Event, n config.Notify, now time.Time) (bool, string) {
	if !n.Enabled {
		return false, "通知已关闭"
	}
	if !n.AcceptsType(ev.Type) {
		return false, "类型不在推送范围：" + ev.Type
	}
	if n.MinScore > 0 && ev.Score < n.MinScore {
		return false, "分数低于推送阈值"
	}
	if n.InQuiet(now) {
		return false, "静默时段"
	}
	return true, ""
}

// reserveNotifySlot enforces the per-lens cooldown. It returns true when this
// event is allowed to alert, and records the time when it is.
func (r *Runtime) reserveNotifySlot(lens string, cooldown time.Duration, now time.Time) bool {
	if cooldown <= 0 {
		return true
	}
	r.notifyMu.Lock()
	defer r.notifyMu.Unlock()
	if r.notifyLast == nil {
		r.notifyLast = make(map[string]time.Time)
	}
	if last, ok := r.notifyLast[lens]; ok && now.Sub(last) < cooldown {
		return false
	}
	r.notifyLast[lens] = now
	// Opportunistic prune keeps the map from tracking dead lenses forever.
	if len(r.notifyLast) > 64 {
		for k, v := range r.notifyLast {
			if now.Sub(v) > 24*time.Hour {
				delete(r.notifyLast, k)
			}
		}
	}
	return true
}

// mailer builds the SMTP client from the current config.
func (r *Runtime) mailer() mail.Mailer {
	n := r.cfg.Notify
	return mail.Mailer{
		Host:        n.SMTPHost,
		Port:        n.SMTPPort,
		User:        n.SMTPUser,
		Pass:        n.SMTPPass,
		From:        n.SMTPFrom,
		To:          n.SMTPTo,
		ImplicitTLS: n.SMTPTLS,
	}
}

// sendMail delivers one event by mail with the same backoff as the webhook.
func (r *Runtime) sendMail(ev store.Event, cam string) {
	m := r.mailer()
	if !m.Configured() {
		return
	}
	subject := fmt.Sprintf("[kanjia] 新事件 · %s · %s", typeLabelCN(ev.Type), time.UnixMilli(ev.StartMS).Format("01-02 15:04"))
	text := fmt.Sprintf("类型：%s\n镜头：%s\n时间：%s\n分数：%.2f\n事件 ID：%d\n",
		typeLabelCN(ev.Type), ev.LensID, time.UnixMilli(ev.StartMS).Format("2006-01-02 15:04:05"), ev.Score, ev.ID)
	html := fmt.Sprintf(`<div style="font:14px/1.6 -apple-system,Segoe UI,sans-serif;color:#1f2328">
<p style="font-size:15px;margin:0 0 10px"><b>%s</b> · %s</p>
<table cellpadding="0" cellspacing="0" style="border-collapse:collapse">
<tr><td style="padding:2px 12px 2px 0;color:#57606a">镜头</td><td>%s</td></tr>
<tr><td style="padding:2px 12px 2px 0;color:#57606a">时间</td><td>%s</td></tr>
<tr><td style="padding:2px 12px 2px 0;color:#57606a">分数</td><td>%.2f</td></tr>
</table>`,
		typeLabelCN(ev.Type), htmlEscape(cam), htmlEscape(ev.LensID),
		time.UnixMilli(ev.StartMS).Format("2006-01-02 15:04:05"), ev.Score)

	msg := mail.Message{Subject: subject, Text: text, HTML: html}
	if ev.ThumbPath != "" {
		if b, err := os.ReadFile(ev.ThumbPath); err == nil {
			msg.Image, msg.ImageName = b, "thumb.jpg"
			msg.HTML = strings.Replace(msg.HTML, "</table>",
				`</table><p style="margin:12px 0 0"><img src="cid:thumb.jpg" style="max-width:480px;border-radius:8px"></p>`, 1)
		}
	}

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		for i, d := range []time.Duration{0, time.Second, 3 * time.Second} {
			if d > 0 {
				select {
				case <-r.ctx.Done():
					return
				case <-time.After(d):
				}
			}
			ctx, cancel := context.WithTimeout(r.ctx, 15*time.Second)
			err := m.Send(ctx, msg)
			cancel()
			if err == nil {
				r.log.Debug("notify: mail delivered", "event", ev.ID)
				return
			}
			r.log.Warn("notify: mail failed", "attempt", i+1, "err", err)
		}
	}()
}

func typeLabelCN(t string) string {
	switch t {
	case "person":
		return "检测到有人"
	case "vehicle":
		return "检测到车辆"
	case "pet":
		return "检测到宠物"
	case "motion":
		return "画面有移动"
	case "line":
		return "有目标越线"
	case "dwell":
		return "目标在区域内停留"
	default:
		return "新事件"
	}
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

// notifyEvent fans one event out to the MQTT bridge, the configured webhook and
// the mail recipient. Alerting must never block recording, so the network parts
// run in their own goroutines.
func (r *Runtime) notifyEvent(ev store.Event) {
	cam, _, _ := cutLens(ev.LensID)

	if ok, why := shouldNotify(ev, r.cfg.Notify, time.Now()); !ok {
		r.log.Debug("notify: suppressed", "event", ev.ID, "reason", why)
		return
	}
	if !r.planNotify(ev.LensID) {
		r.log.Debug("notify: suppressed", "event", ev.ID, "reason", "计划外时段")
		return
	}
	if !r.reserveNotifySlot(ev.LensID, time.Duration(r.cfg.Notify.CooldownSec)*time.Second, time.Now()) {
		r.log.Debug("notify: suppressed", "event", ev.ID, "reason", "冷却中")
		return
	}

	if r.mq != nil {
		var snap []byte
		if ev.ThumbPath != "" {
			if b, err := os.ReadFile(ev.ThumbPath); err == nil {
				snap = b
			}
		}
		r.mq.PublishEvent(mqttbridge.Event{
			ID:        ev.ID,
			Lens:      ev.LensID,
			Camera:    cam,
			Type:      ev.Type,
			Score:     ev.Score,
			HasPerson: ev.HasPerson,
			StartMS:   ev.StartMS,
			EndMS:     ev.EndMS,
			ThumbPath: ev.ThumbPath,
		}, snap)
	}

	if r.cfg.Notify.MailEnabled {
		r.sendMail(ev, cam)
	}

	url := r.cfg.Notify.WebhookURL
	if url == "" {
		return
	}
	payload := notifyPayload{
		ID:        ev.ID,
		Lens:      ev.LensID,
		Camera:    cam,
		Type:      ev.Type,
		Score:     ev.Score,
		HasPerson: ev.HasPerson,
		StartMS:   ev.StartMS,
		EndMS:     ev.EndMS,
	}
	if ev.Detections != "" {
		payload.Detections = json.RawMessage(ev.Detections)
	}
	if ev.ThumbPath != "" {
		payload.ThumbURL = "/api/events/" + itoa(ev.ID) + "/thumb"
	}
	if ev.ClipPath != "" {
		payload.ClipURL = "/api/events/" + itoa(ev.ID) + "/clip"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		delays := []time.Duration{0, time.Second, 3 * time.Second}
		for i, d := range delays {
			if d > 0 {
				select {
				case <-r.ctx.Done():
					return
				case <-time.After(d):
				}
			}
			if err := r.postWebhook(url, body); err != nil {
				r.log.Warn("notify: webhook failed", "attempt", i+1, "err", err)
				continue
			}
			r.log.Debug("notify: webhook delivered", "event", ev.ID)
			return
		}
	}()
}

func (r *Runtime) postWebhook(url string, body []byte) error {
	ctx, cancel := context.WithTimeout(r.ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "kanjia/"+version.String())
	if secret := r.cfg.Notify.WebhookSecret; secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		req.Header.Set("X-Kanjia-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &statusError{code: resp.StatusCode}
	}
	return nil
}

// SendTestNotification pushes one synthetic event down the requested channel.
// Operators wire a webhook or an MQTT broker once and then have no way to tell
// whether it actually works until a real person walks past, so expose a probe.
func (r *Runtime) SendTestNotification(ctx context.Context, target string) error {
	lens := ""
	if ls, err := r.st.ListLenses(ctx, ""); err == nil && len(ls) > 0 {
		lens = ls[0].ID
	}
	cam, _, _ := cutLens(lens)
	now := time.Now()
	p := notifyPayload{
		Lens:    lens,
		Camera:  cam,
		Type:    "motion",
		Score:   0.5,
		StartMS: now.Add(-2 * time.Second).UnixMilli(),
		EndMS:   now.UnixMilli(),
	}
	switch target {
	case "mqtt":
		if r.mq == nil {
			return errNoChannel("MQTT 未启用（设置里打开后需重启 kanjiad）")
		}
		if !r.mq.Online() {
			return errNoChannel("MQTT 已启用但尚未连上 broker")
		}
		r.mq.PublishEvent(mqttbridge.Event{
			ID:      0,
			Lens:    lens,
			Camera:  cam,
			Type:    "motion",
			Score:   p.Score,
			StartMS: p.StartMS,
			EndMS:   p.EndMS,
		}, nil)
		return nil
	case "mail":
		m := r.mailer()
		if !m.Configured() {
			return errNoChannel("还没有配置 SMTP 服务器 / 发件人 / 收件人")
		}
		return m.Send(ctx, mail.Message{
			Subject: "[kanjia] 测试邮件",
			Text:    "这是一封来自 kanjia 的测试邮件：收到它说明 SMTP 配置正确。",
			HTML:    `<p>这是一封来自 <b>kanjia</b> 的测试邮件：收到它说明 SMTP 配置正确。</p>`,
		})
	case "", "webhook":
		url := r.cfg.Notify.WebhookURL
		if url == "" {
			return errNoChannel("还没有配置 Webhook URL")
		}
		body, err := json.Marshal(p)
		if err != nil {
			return err
		}
		return r.postWebhook(url, body)
	}
	return errNoChannel("未知的通知通道：" + target)
}

func errNoChannel(msg string) error { return &channelError{msg} }

type channelError struct{ msg string }

func (e *channelError) Error() string { return e.msg }

type statusError struct{ code int }

func (e *statusError) Error() string { return "unexpected status " + itoa(int64(e.code)) }

// cutLens splits "<camera>#<channel>" into its two halves.
func cutLens(lens string) (string, string, bool) {
	for i := len(lens) - 1; i >= 0; i-- {
		if lens[i] == '#' {
			return lens[:i], lens[i+1:], true
		}
	}
	return lens, "", false
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
