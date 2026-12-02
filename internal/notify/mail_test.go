package notify

import (
	"strings"
	"testing"
)

func TestMailerConfigured(t *testing.T) {
	if (Mailer{}).Configured() {
		t.Error("empty mailer must not be configured")
	}
	if !(Mailer{Host: "smtp.example.com", From: "a@b.c", To: "d@e.f"}).Configured() {
		t.Error("host+from+to is enough")
	}
	if (Mailer{Host: "smtp.example.com", From: "a@b.c"}).Configured() {
		t.Error("missing recipients must not count as configured")
	}
}

func TestEncodeHeaderUTF8(t *testing.T) {
	got := encodeHeader("[kanjia] 新事件 · 检测到有人")
	if !strings.HasPrefix(got, "=?utf-8?") {
		t.Fatalf("non-ASCII subject not encoded: %q", got)
	}
	if plain := encodeHeader("[kanjia] motion"); plain != "[kanjia] motion" {
		t.Fatalf("ASCII subject was re-encoded: %q", plain)
	}
	if h := encodeHeader("a\r\nb"); strings.ContainsAny(h, "\r\n") {
		t.Fatalf("header injection not stripped: %q", h)
	}
}

func TestSplitAddrs(t *testing.T) {
	got := splitAddrs(" a@b.c , ,d@e.f ")
	if len(got) != 2 || got[0] != "a@b.c" || got[1] != "d@e.f" {
		t.Fatalf("splitAddrs = %#v", got)
	}
}

func TestBuildMessagePlain(t *testing.T) {
	raw := string(buildMessage("kanjia@example.com", []string{"ops@example.com"}, Message{
		Subject: "hello",
		Text:    "plain body",
		HTML:    "<p>html body</p>",
	}))
	for _, want := range []string{
		"From: kanjia@example.com\r\n",
		"To: ops@example.com\r\n",
		"Subject: hello\r\n",
		"MIME-Version: 1.0\r\n",
		"multipart/alternative",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Type: text/html; charset=utf-8",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("message missing %q", want)
		}
	}
	if strings.Contains(raw, "multipart/mixed") {
		t.Error("a message without an image should not be multipart/mixed")
	}
}

func TestBuildMessageInlineImage(t *testing.T) {
	raw := string(buildMessage("kanjia@example.com", []string{"ops@example.com"}, Message{
		Subject:   "with thumb",
		Text:      "text",
		HTML:      `<img src="cid:thumb.jpg">`,
		ImageName: "thumb.jpg",
		Image:     []byte("jpegbytes"),
	}))
	for _, want := range []string{
		"multipart/mixed",
		"Content-Type: image/jpeg; name=\"thumb.jpg\"",
		"Content-ID: <cid:thumb.jpg>",
		"Content-Disposition: inline; filename=\"thumb.jpg\"",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("message missing %q", want)
		}
	}
}

func TestWrapBase64Lines(t *testing.T) {
	out := wrapBase64(make([]byte, 300))
	for _, line := range strings.Split(out, "\r\n") {
		if len(line) > 76 {
			t.Fatalf("line longer than 76 chars: %d", len(line))
		}
	}
}
