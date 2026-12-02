// Package notify sends alert mail over SMTP without pulling in a third-party
// dependency.
//
// The device this runs on has no mail relay next to it and the SMTP settings
// already existed in the config, so the only missing piece was a sender. Both
// submission styles are supported because providers differ: port 465 expects
// implicit TLS from the first byte, 587/25 start in the clear and upgrade with
// STARTTLS.
package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// Message is one alert mail. Image, when set, is attached inline and referenced
// from HTML as cid:<ImageName> so the thumbnail renders without any network
// fetch (the NAS is not reachable from the internet).
type Message struct {
	Subject   string
	Text      string
	HTML      string
	ImageName string
	Image     []byte
}

// Mailer holds the submission parameters.
type Mailer struct {
	Host        string
	Port        int
	User        string
	Pass        string
	From        string
	To          string // comma-separated
	ImplicitTLS bool   // port 465 style
	Timeout     time.Duration
}

// Configured reports whether enough fields are present to attempt a send.
func (m Mailer) Configured() bool {
	return strings.TrimSpace(m.Host) != "" && strings.TrimSpace(m.From) != "" && strings.TrimSpace(m.To) != ""
}

// Send delivers the message. Errors carry the SMTP stage so the settings page
// can tell "wrong password" apart from "host unreachable".
func (m Mailer) Send(ctx context.Context, msg Message) error {
	if !m.Configured() {
		return fmt.Errorf("邮件通知未配置：需要 SMTP 服务器、发件人和收件人")
	}
	port := m.Port
	if port == 0 {
		port = 587
	}
	timeout := m.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	dialer := &net.Dialer{Timeout: timeout}
	addr := net.JoinHostPort(m.Host, strconv.Itoa(port))
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("连接 SMTP 服务器失败：%w", err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	if m.ImplicitTLS {
		tc := tls.Client(conn, &tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12})
		if err := tc.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("TLS 握手失败：%w", err)
		}
		conn = tc
	}

	c, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		return fmt.Errorf("SMTP 握手失败：%w", err)
	}
	defer c.Close()

	if !m.ImplicitTLS {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: m.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("STARTTLS 失败：%w", err)
			}
		}
	}
	if m.User != "" {
		auth := smtp.PlainAuth("", m.User, m.Pass, m.Host)
		if err := c.Auth(auth); err != nil {
			return fmt.Errorf("SMTP 认证失败：%w", err)
		}
	}
	if err := c.Mail(m.From); err != nil {
		return fmt.Errorf("发件人被拒绝：%w", err)
	}
	rcpts := splitAddrs(m.To)
	if len(rcpts) == 0 {
		return fmt.Errorf("收件人为空")
	}
	for _, rc := range rcpts {
		if err := c.Rcpt(rc); err != nil {
			return fmt.Errorf("收件人 %s 被拒绝：%w", rc, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA 失败：%w", err)
	}
	if _, err := w.Write(buildMessage(m.From, rcpts, msg)); err != nil {
		return fmt.Errorf("写入邮件内容失败：%w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("提交邮件失败：%w", err)
	}
	return c.Quit()
}

// buildMessage assembles the RFC 5322 bytes. Non-ASCII subjects are encoded
// because a raw UTF-8 Subject line is rejected by some relays.
func buildMessage(from string, to []string, msg Message) []byte {
	boundary := randomHex(12)
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(to, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", encodeHeader(msg.Subject))
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\n")
	if len(msg.Image) > 0 && msg.ImageName != "" {
		alt := boundary + "-alt"
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", boundary)
		fmt.Fprintf(&b, "--%s\r\nContent-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary, alt)
		writeAlternative(&b, alt, msg)
		fmt.Fprintf(&b, "--%s\r\n", boundary)
		fmt.Fprintf(&b, "Content-Type: image/jpeg; name=%q\r\n", msg.ImageName)
		b.WriteString("Content-Transfer-Encoding: base64\r\n")
		fmt.Fprintf(&b, "Content-ID: <cid:%s>\r\n", msg.ImageName)
		fmt.Fprintf(&b, "Content-Disposition: inline; filename=%q\r\n\r\n", msg.ImageName)
		b.WriteString(wrapBase64(msg.Image))
		fmt.Fprintf(&b, "\r\n--%s--\r\n", boundary)
		return b.Bytes()
	}
	alt := boundary
	fmt.Fprintf(&b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", alt)
	writeAlternative(&b, alt, msg)
	fmt.Fprintf(&b, "--%s--\r\n", alt)
	return b.Bytes()
}

func writeAlternative(b *bytes.Buffer, boundary string, msg Message) {
	text := msg.Text
	if text == "" {
		text = msg.Subject
	}
	fmt.Fprintf(b, "--%s\r\n", boundary)
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	b.WriteString(wrapBase64([]byte(text)))
	b.WriteString("\r\n")
	if msg.HTML != "" {
		fmt.Fprintf(b, "--%s\r\n", boundary)
		b.WriteString("Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		b.WriteString(wrapBase64([]byte(msg.HTML)))
		b.WriteString("\r\n")
	}
}

func wrapBase64(src []byte) string {
	enc := base64.StdEncoding.EncodeToString(src)
	var b strings.Builder
	for len(enc) > 76 {
		b.WriteString(enc[:76])
		b.WriteString("\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc)
	return b.String()
}

// encodeHeader base64-encodes any header value that is not plain ASCII.
func encodeHeader(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	for _, r := range s {
		if r > 127 {
			return mime.BEncoding.Encode("utf-8", s)
		}
	}
	return s
}

func splitAddrs(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "kanjia-boundary"
	}
	return hex.EncodeToString(buf)
}
