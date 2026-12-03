package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP (RFC 6238) with the parameters every authenticator app defaults to:
// SHA-1, 6 digits, 30-second steps. TOTPSkew is how many neighbouring steps are
// accepted, which absorbs phone/host clock drift without widening the window
// enough to be replayable.
const (
	TOTPPeriod  = 30
	TOTPSkew    = 1
	totpDigits  = 6
	totpKeySize = 20
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// ErrTOTPRequired means the password was right and the code is still missing.
// It is deliberately separate from a wrong password so the UI can ask for the
// second factor instead of showing "密码错误".
var ErrTOTPRequired = errors.New("auth: totp code required")

// ErrTOTPInvalid means the password was right and the code was wrong.
var ErrTOTPInvalid = errors.New("auth: wrong totp code")

// NewTOTPSecret returns a fresh 160-bit seed in base32, the shape authenticator
// apps expect when you type it in by hand.
func NewTOTPSecret() (string, error) {
	buf := make([]byte, totpKeySize)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return b32.EncodeToString(buf), nil
}

// TOTPCode returns the 6-digit code valid at t.
func TOTPCode(secret string, t time.Time) (string, error) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	return codeAt(key, t.Unix()/TOTPPeriod), nil
}

// VerifyTOTP accepts the code for the current step and its two neighbours.
func VerifyTOTP(secret, code string, now time.Time) bool {
	code = strings.Join(strings.Fields(code), "")
	if len(code) != totpDigits {
		return false
	}
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return false
	}
	step := now.Unix() / TOTPPeriod
	for d := int64(-TOTPSkew); d <= TOTPSkew; d++ {
		want := codeAt(key, step+d)
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return true
		}
	}
	return false
}

// TOTPURL builds the otpauth:// URI the UI shows (and turns into a QR code).
func TOTPURL(issuer, account, secret string) string {
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + q.Encode()
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	s := strings.ToUpper(strings.Join(strings.Fields(secret), ""))
	s = strings.TrimRight(s, "=")
	key, err := b32.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("auth: bad totp secret: %w", err)
	}
	if len(key) < 10 {
		return nil, errors.New("auth: totp secret is too short")
	}
	return key, nil
}

// codeAt is the RFC 6238 truncation: HMAC-SHA1 over the counter, then the low
// 31 bits of a dynamic offset, modulo 10^6.
func codeAt(key []byte, step int64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := (uint32(sum[off])&0x7f)<<24 |
		uint32(sum[off+1])<<16 |
		uint32(sum[off+2])<<8 |
		uint32(sum[off+3])
	return fmt.Sprintf("%0*d", totpDigits, v%1_000_000)
}
