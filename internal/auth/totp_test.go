package auth

import (
	"testing"
	"time"
)

// RFC 6238 appendix B vectors, trimmed to the six digits this implementation
// emits. The seed is the ASCII string "12345678901234567890".
const rfcSeed = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

func TestTOTPCodeMatchesRFCVectors(t *testing.T) {
	cases := []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
	}
	for _, c := range cases {
		got, err := TOTPCode(rfcSeed, time.Unix(c.unix, 0))
		if err != nil {
			t.Fatalf("code at %d: %v", c.unix, err)
		}
		if got != c.want {
			t.Errorf("code at %d = %s, want %s", c.unix, got, c.want)
		}
	}
}

func TestVerifyTOTPAcceptsNeighboursOnly(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cur, err := TOTPCode(rfcSeed, now)
	if err != nil {
		t.Fatalf("code: %v", err)
	}
	if !VerifyTOTP(rfcSeed, cur, now) {
		t.Fatal("current code rejected")
	}
	// One step either way is inside the skew window.
	prev, _ := TOTPCode(rfcSeed, now.Add(-TOTPPeriod*time.Second))
	next, _ := TOTPCode(rfcSeed, now.Add(TOTPPeriod*time.Second))
	if !VerifyTOTP(rfcSeed, prev, now) || !VerifyTOTP(rfcSeed, next, now) {
		t.Fatal("neighbouring step rejected")
	}
	far, _ := TOTPCode(rfcSeed, now.Add(5*TOTPPeriod*time.Second))
	if VerifyTOTP(rfcSeed, far, now) {
		t.Fatal("code five steps away accepted")
	}
	// Spaces are tolerated because people paste "123 456".
	spaced := cur[:3] + " " + cur[3:]
	if !VerifyTOTP(rfcSeed, spaced, now) {
		t.Fatal("spaced code rejected")
	}
	if VerifyTOTP(rfcSeed, "12345", now) || VerifyTOTP("not-base32!!", cur, now) {
		t.Fatal("garbage accepted")
	}
}

func TestNewTOTPSecretRoundTrip(t *testing.T) {
	s, err := NewTOTPSecret()
	if err != nil {
		t.Fatalf("secret: %v", err)
	}
	if len(s) != 32 {
		t.Fatalf("secret length = %d, want 32 base32 chars", len(s))
	}
	now := time.Now()
	code, err := TOTPCode(s, now)
	if err != nil {
		t.Fatalf("code: %v", err)
	}
	if !VerifyTOTP(s, code, now) {
		t.Fatal("fresh secret does not verify its own code")
	}
	u := TOTPURL("kanjia", "admin", s)
	if u[:15] != "otpauth://totp/" || !contains(u, "secret="+s) || !contains(u, "issuer=kanjia") {
		t.Fatalf("bad otpauth url: %s", u)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
