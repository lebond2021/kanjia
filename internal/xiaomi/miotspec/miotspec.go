// Package miotspec talks to the MIoT spec RPC (api.io.mi.com /home/rpc/<did>).
//
// The camera library (libmiot_camera_lite.so) only exposes streaming; PTZ,
// preset recall and the tracking switches live in the cloud RPC, which needs a
// passToken-derived service token plus the account ssecurity.
package miotspec

import (
	"bytes"
	"context"
	"crypto/rc4"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	accountHost = "https://account.xiaomi.com"
	apiHost     = "https://api.io.mi.com"
	appUA       = "APP/com.xiaomi.smarthome APPV/10.0.0 (Linux; U; Android 14; zh_CN; 23116PN5BC; Build/UKQ1.230804.001)"
	deviceID    = "wb_9f3c1a7e5b2d4860"
)

// ErrAuth reports that the passToken could not produce a usable session.
var ErrAuth = errors.New("miotspec: authentication failed")

// ErrDeviceCode reports that the cloud accepted the request and the device
// answered with a non-zero business code. The device is reachable from the
// cloud's point of view, so this is neither an auth failure nor a network one;
// a caller that maps it to 500 tells the user nothing actionable.
var ErrDeviceCode = errors.New("miotspec: device error code")

// Session is a signed MIoT RPC client. It is safe for concurrent use.
type Session struct {
	client       *http.Client
	userID       string
	ssecurity    []byte
	serviceToken string
	mu           sync.Mutex
}

// New builds a session from a passToken and the numeric account id. sid stays
// xiaomiio: that is the service token the RPC endpoint accepts.
func New(ctx context.Context, passToken, userID string) (*Session, error) {
	if passToken == "" || userID == "" {
		return nil, fmt.Errorf("%w: missing passToken or user id", ErrAuth)
	}
	jar, _ := cookiejar.New(nil)
	s := &Session{
		client: &http.Client{Jar: jar, Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return http.ErrUseLastResponse
			}
			return nil
		}},
		userID: userID,
	}
	if err := s.login(ctx, passToken); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Session) login(ctx context.Context, passToken string) error {
	u := accountHost + "/pass/serviceLogin?sid=xiaomiio&_json=true"
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", appUA)
	req.Header.Set("Cookie", fmt.Sprintf("userId=%s; passToken=%s; deviceId=%s", s.userID, passToken, deviceID))
	res, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAuth, err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	var out struct {
		Code      int    `json:"code"`
		Message   string `json:"message"`
		Ssecurity string `json:"ssecurity"`
		Location  string `json:"location"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(body, []byte("&&&START&&&")), &out); err != nil {
		return fmt.Errorf("%w: %v", ErrAuth, err)
	}
	if out.Ssecurity == "" || out.Location == "" {
		return fmt.Errorf("%w: code=%d %s", ErrAuth, out.Code, out.Message)
	}
	sec, err := base64.StdEncoding.DecodeString(out.Ssecurity)
	if err != nil {
		return fmt.Errorf("%w: ssecurity decode: %v", ErrAuth, err)
	}
	s.ssecurity = sec

	// The STS hop mints the serviceToken; it 403s without a deviceId cookie.
	lreq, err := http.NewRequestWithContext(ctx, "GET", out.Location, nil)
	if err != nil {
		return err
	}
	lreq.Header.Set("User-Agent", appUA)
	lreq.Header.Set("Cookie", "deviceId="+deviceID)
	lres, err := s.client.Do(lreq)
	if err != nil {
		return fmt.Errorf("%w: sts: %v", ErrAuth, err)
	}
	io.Copy(io.Discard, lres.Body)
	lres.Body.Close()
	if lres.StatusCode != 200 {
		return fmt.Errorf("%w: sts http %d", ErrAuth, lres.StatusCode)
	}
	for _, host := range []string{accountHost, "https://sts.api.io.mi.com", apiHost} {
		pu, _ := url.Parse(host)
		for _, c := range s.client.Jar.Cookies(pu) {
			if c.Name == "serviceToken" && c.Value != "" {
				s.serviceToken = c.Value
			}
		}
	}
	if s.serviceToken == "" {
		return fmt.Errorf("%w: no serviceToken", ErrAuth)
	}
	return nil
}

// Call performs one signed RPC and returns the decrypted payload.
func (s *Session) Call(ctx context.Context, did, method string, params any) (json.RawMessage, error) {
	payload, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		return nil, err
	}
	return s.send(ctx, "/home/rpc/"+did, payload)
}

// Post performs one signed POST to an app path and returns the decrypted body.
// The list endpoints (device_list, home_list, room_list) take a bare JSON
// object instead of the {method,params} envelope the RPC path wants.
func (s *Session) Post(ctx context.Context, path string, data any) (json.RawMessage, error) {
	payload, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return s.send(ctx, path, payload)
}

func (s *Session) send(ctx context.Context, path string, payload []byte) (json.RawMessage, error) {
	s.mu.Lock()
	sec, token := s.ssecurity, s.serviceToken
	s.mu.Unlock()
	if token == "" {
		return nil, ErrAuth
	}
	form, sn := sign(sec, path, string(payload))
	req, err := http.NewRequestWithContext(ctx, "POST", apiHost+"/app"+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", appUA)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", fmt.Sprintf("userId=%s; serviceToken=%s; deviceId=%s", s.userID, token, deviceID))
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("miotspec: http %d: %s", res.StatusCode, strings.TrimSpace(string(raw)))
	}
	dec, err := base64.StdEncoding.DecodeString(string(raw))
	if err != nil {
		// Some errors come back as plain JSON.
		return json.RawMessage(raw), nil
	}
	plain, err := rc4crypt(sn, dec)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(plain), nil
}

// Prop is one property in a get_properties/set_properties call.
type Prop struct {
	Did   string `json:"did"`
	Siid  int    `json:"siid"`
	Piid  int    `json:"piid"`
	Value any    `json:"value,omitempty"`
}

// Result is one entry of the RPC result array.
type Result struct {
	Code  int             `json:"code"`
	Siid  int             `json:"siid"`
	Piid  int             `json:"piid"`
	Value json.RawMessage `json:"value"`
}

// Get reads properties.
func (s *Session) Get(ctx context.Context, did string, props []Prop) ([]Result, error) {
	return s.results(ctx, did, "get_properties", props)
}

// Set writes properties.
func (s *Session) Set(ctx context.Context, did string, props []Prop) ([]Result, error) {
	return s.results(ctx, did, "set_properties", props)
}

// Action invokes a device action.
func (s *Session) Action(ctx context.Context, did string, siid, aiid int, in []any) ([]Result, error) {
	if in == nil {
		in = []any{}
	}
	return s.results(ctx, did, "action", []map[string]any{{"did": did, "siid": siid, "aiid": aiid, "in": in}})
}

func (s *Session) results(ctx context.Context, did, method string, params any) ([]Result, error) {
	raw, err := s.Call(ctx, did, method, params)
	if err != nil {
		return nil, err
	}
	var out struct {
		Code   int      `json:"code"`
		Result []Result `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("miotspec: %v: %s", err, string(raw))
	}
	if out.Code != 0 {
		// The cloud answered, and the answer was "no". That is not a transport
		// failure: the device may be offline, the property may not exist, or the
		// account may lack the permission. Callers need to tell it apart from a
		// network error so the HTTP layer can answer with something better than
		// 500 (KJ-R07-004).
		return nil, fmt.Errorf("%w: code %d: %s", ErrDeviceCode, out.Code, string(raw))
	}
	return out.Result, nil
}

// --- signing ---------------------------------------------------------------

func sign(ssecurity []byte, path, data string) (url.Values, []byte) {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[:8], uint64(time.Now().UnixNano()))
	binary.BigEndian.PutUint32(nonce[8:], uint32(time.Now().Unix()/60))
	h := sha256.New()
	h.Write(ssecurity)
	h.Write(nonce)
	sn := h.Sum(nil)

	form := url.Values{"data": {data}}
	form.Set("rc4_hash__", signature("POST", path, form, sn))
	for _, k := range []string{"data", "rc4_hash__"} {
		ct, _ := rc4crypt(sn, []byte(form.Get(k)))
		form.Set(k, base64.StdEncoding.EncodeToString(ct))
	}
	form.Set("signature", signature("POST", path, form, sn))
	form.Set("_nonce", base64.StdEncoding.EncodeToString(nonce))
	return form, sn
}

func signature(method, path string, values url.Values, sn []byte) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := method + "&" + path
	for _, k := range keys {
		s += "&" + k + "=" + values.Get(k)
	}
	s += "&" + base64.StdEncoding.EncodeToString(sn)
	sum := sha1.Sum([]byte(s))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// rc4crypt drops the first 1024 keystream bytes, as Xiaomi's client does.
func rc4crypt(key, data []byte) ([]byte, error) {
	c, err := rc4.NewCipher(key)
	if err != nil {
		return nil, err
	}
	drop := make([]byte, 1024)
	c.XORKeyStream(drop, drop)
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out, nil
}
