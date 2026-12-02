package config

import (
	"strings"
	"testing"
	"time"
)

func at(h, m int) time.Time {
	return time.Date(2026, 12, 1, h, m, 0, 0, time.Local)
}

func TestNotifyInQuiet(t *testing.T) {
	cases := []struct {
		name  string
		start string
		end   string
		when  time.Time
		want  bool
	}{
		{"empty window never silences", "", "", at(23, 0), false},
		{"wraps midnight inside", "22:00", "07:00", at(23, 30), true},
		{"wraps midnight early morning", "22:00", "07:00", at(6, 59), true},
		{"wraps midnight midday", "22:00", "07:00", at(12, 0), false},
		{"wraps midnight exact start", "22:00", "07:00", at(22, 0), true},
		{"wraps midnight exact end", "22:00", "07:00", at(7, 0), false},
		{"same day inside", "09:00", "17:00", at(10, 30), true},
		{"same day outside", "09:00", "17:00", at(18, 0), false},
		{"malformed start is ignored", "25:00", "07:00", at(23, 0), false},
		{"equal bounds do not silence", "07:00", "07:00", at(7, 0), false},
	}
	for _, c := range cases {
		n := Notify{QuietStart: c.start, QuietEnd: c.end}
		if got := n.InQuiet(c.when); got != c.want {
			t.Errorf("%s: InQuiet(%s) = %v, want %v", c.name, c.when.Format("15:04"), got, c.want)
		}
	}
}

func TestNotifyAcceptsType(t *testing.T) {
	all := Notify{}
	if !all.AcceptsType("person") || !all.AcceptsType("motion") {
		t.Fatal("an empty type filter must accept every type")
	}
	some := Notify{Types: []string{"person", "vehicle"}}
	if !some.AcceptsType("person") {
		t.Error("person should be accepted")
	}
	if some.AcceptsType("pet") {
		t.Error("pet should be filtered out")
	}
}

func TestNormalizeTypes(t *testing.T) {
	got := normalizeTypes([]string{" Person ", "person", "PET", "bogus", ""})
	want := []string{"person", "pet"}
	if len(got) != len(want) {
		t.Fatalf("normalizeTypes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("normalizeTypes = %v, want %v", got, want)
		}
	}
	if normalizeTypes([]string{"bogus"}) != nil {
		t.Error("an all-invalid list should collapse to nil")
	}
}

// validConfig returns a Default config rooted in a temp dir so Validate can run
// without touching the real data directory.
func validConfig(t *testing.T) Config {
	t.Helper()
	cfg := Default()
	cfg.DataDir = t.TempDir()
	cfg.finalize()
	return cfg
}

func TestValidateNotifyFields(t *testing.T) {
	base := validConfig(t)
	if err := base.Validate(); err != nil {
		t.Fatalf("baseline config must validate: %v", err)
	}

	cases := []struct {
		name  string
		apply func(*Config)
		field string
	}{
		{"score too high", func(c *Config) { c.Notify.MinScore = 1.5 }, "notify_min_score"},
		{"cooldown negative", func(c *Config) { c.Notify.CooldownSec = -1 }, "notify_cooldown_sec"},
		{"unknown type", func(c *Config) { c.Notify.Types = []string{"alien"} }, "notify_types"},
		{"quiet without end", func(c *Config) { c.Notify.QuietStart = "22:00"; c.Notify.QuietEnd = "" }, "notify_quiet"},
		{"bad clock", func(c *Config) { c.Notify.QuietStart = "22:70"; c.Notify.QuietEnd = "07:00" }, "notify_quiet"},
		{"mail without host", func(c *Config) {
			c.Notify.MailEnabled = true
			c.Notify.SMTPHost = ""
			c.Notify.SMTPFrom = "kanjia@example.com"
			c.Notify.SMTPTo = "ops@example.com"
		}, "smtp_host"},
		{"mail without recipients", func(c *Config) {
			c.Notify.MailEnabled = true
			c.Notify.SMTPHost = "smtp.example.com"
			c.Notify.SMTPFrom = "kanjia@example.com"
			c.Notify.SMTPTo = ""
		}, "收件人"},
	}
	for _, c := range cases {
		cfg := base
		c.apply(&cfg)
		err := cfg.Validate()
		if err == nil {
			t.Errorf("%s: expected a validation error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: error %q does not mention %s", c.name, err, c.field)
		}
	}
}

func TestFinalizeEncoder(t *testing.T) {
	cfg := Default()
	cfg.DataDir = t.TempDir()
	cfg.Stream.Encoder = ""
	cfg.finalize()
	if cfg.Stream.Encoder != "auto" {
		t.Errorf("empty encoder = %q, want auto", cfg.Stream.Encoder)
	}

	cfg2 := Default()
	cfg2.DataDir = t.TempDir()
	cfg2.Stream.Encoder = "nvenc"
	cfg2.finalize()
	if err := cfg2.Validate(); err == nil {
		t.Error("an unknown encoder must be rejected")
	}
}
