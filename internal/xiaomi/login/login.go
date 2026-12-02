// Package login implements the Xiaomi QR (long-poll) login used by the web UI:
// the operator scans a QR inside kanjia, we receive the OAuth code and exchange
// it for our own access/refresh pair. Nothing leaves the process.
//
// The flow mirrors Xiaomi's official miloco SDK (plugin/authorize.py), which is
// the only sequence that reliably yields a code:
//
//	authorize(pt=0) -> longPolling/loginUrl -> operator scans -> lp returns
//	location -> cookies -> authorize(pt) -> userAuthorization -> authorize(confirmed) -> code
package login

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	clientID     = "2882303761520431603"
	redirectURI  = "https://mico.api.mijia.tech/login_redirect"
	userAgent    = "mico/docker"
	oauthHost    = "https://mico.api.mijia.tech"
	authorizeURL = "https://account.xiaomi.com/oauth2/authorize"
	userAuthURL  = "https://account.xiaomi.com/oauth2/userAuthorization"
	loginURL     = "https://account.xiaomi.com/longPolling/loginUrl"
	scopeString  = "1 3 6000"
	// ticketTTL is how long Xiaomi keeps a login ticket alive.
	ticketTTL = 295 * time.Second
	// lpTimeout bounds one long-poll round trip.
	lpTimeout = 120 * time.Second
	// stateLabel is echoed back by Xiaomi; any value works, this one is readable.
	stateLabel = "kanjia"
)

// State is the lifecycle of one login attempt.
type State string

const (
	StateWaiting State = "waiting"
	StateScanned State = "scanned"
	StateDone    State = "done"
	StateExpired State = "expired"
	StateFailed  State = "failed"
)

// Token is what we keep after a successful login.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresIn    int       `json:"expires_in"`
	ObtainedAt   time.Time `json:"obtained_at"`
	DeviceID     string    `json:"device_id"`
}

// ExpiresAt is when the access token stops working.
func (t Token) ExpiresAt() time.Time {
	if t.ExpiresIn <= 0 {
		return t.ObtainedAt.Add(72 * time.Hour)
	}
	return t.ObtainedAt.Add(time.Duration(t.ExpiresIn) * time.Second)
}

// ErrNotFound is returned when no login attempt is in flight.
var ErrNotFound = errors.New("login: no active session")

// Session is one in-flight QR login.
type Session struct {
	mu       sync.Mutex
	client   *http.Client
	deviceID string
	qrURL    string
	lp       string
	qr       []byte
	callback string
	sid      string
	expires  time.Time
	state    State
	errMsg   string
	token    *Token

	// Logf, when set, receives progress lines (no secrets beyond hosts).
	Logf func(format string, args ...any)
}

// New starts a login attempt and renders the QR the operator has to scan.
func New(ctx context.Context, deviceID string) (*Session, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	s := &Session{
		client: &http.Client{
			Jar:     jar,
			Timeout: lpTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		deviceID: deviceID,
		state:    StateWaiting,
		expires:  time.Now().Add(ticketTTL),
	}
	if err := s.handshake(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// handshake performs the SDK's first two calls: authorize(pt=0) to learn the
// login service parameters, then longPolling/loginUrl to obtain the QR target.
func (s *Session) handshake(ctx context.Context) error {
	params := url.Values{
		"pt":             {"0"},
		"skip_confirm":   {"false"},
		"response_type":  {"code"},
		"redirect_uri":   {redirectURI},
		"client_id":      {clientID},
		"device_id":      {s.deviceID},
		"state":          {stateLabel},
		"scope":          {scopeString},
		"scope_provider": {""},
		"_locale":        {"zh_CN"},
		"_json":          {"true"},
	}
	_, body, err := s.do(ctx, http.MethodGet, authorizeURL+"?"+params.Encode(), nil, nil)
	if err != nil {
		return fmt.Errorf("authorize(pt=0): %w", err)
	}
	var auth struct {
		Data struct {
			SID         string                     `json:"sid"`
			LsrpAppName string                     `json:"lsrp_appName"`
			Callback    string                     `json:"callback"`
			Scope       map[string]json.RawMessage `json:"scope"`
			Code        string                     `json:"code"`
			Description string                     `json:"description"`
		} `json:"data"`
		Code int `json:"code"`
	}
	if err := json.Unmarshal(stripPrefix(body), &auth); err != nil {
		return fmt.Errorf("authorize(pt=0) 响应无法解析: %w", err)
	}
	if auth.Data.SID == "" {
		return fmt.Errorf("authorize(pt=0) 未返回 sid: %s", truncate(strings.TrimSpace(string(stripPrefix(body))), 160))
	}
	// Xiaomi wants the whole scope objects back, not just their keys, and the
	// documented order is ascending scope id.
	keys := make([]string, 0, len(auth.Data.Scope))
	for k := range auth.Data.Scope {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, errA := strconv.Atoi(keys[i])
		b, errB := strconv.Atoi(keys[j])
		if errA == nil && errB == nil {
			return a < b
		}
		return keys[i] < keys[j]
	})
	scopeValues := make([]json.RawMessage, 0, len(keys))
	for _, k := range keys {
		scopeValues = append(scopeValues, auth.Data.Scope[k])
	}
	scopeJSON, _ := json.Marshal(scopeValues)

	lpParams := url.Values{
		"sid":            {auth.Data.SID},
		"lsrp_appName":   {auth.Data.LsrpAppName},
		"_customDisplay": {"20"},
		"scope":          {scopeString},
		"client_id":      {clientID},
		"_locale":        {"zh_CN"},
		"callback":       {auth.Data.Callback},
		"serviceParam":   {`{"checkSafePhone":false,"checkSafeAddress":false,"lsrp_score":0.0}`},
		"showActiveX":    {"false"},
		"theme":          {""},
		"needTheme":      {"false"},
		"bizDeviceType":  {""},
		"scopes":         {string(scopeJSON)},
		"_hasLogo":       {"false"},
		"_qrsize":        {"240"},
		"_dc":            {fmt.Sprintf("%d", time.Now().UnixMilli())},
	}
	_, body, err = s.do(ctx, http.MethodGet, loginURL+"?"+lpParams.Encode(), nil, nil)
	if err != nil {
		return fmt.Errorf("longPolling/loginUrl: %w", err)
	}
	var ticket struct {
		LoginURL string `json:"loginUrl"`
		LP       string `json:"lp"`
		Code     int    `json:"code"`
		Desc     string `json:"desc"`
	}
	if err := json.Unmarshal(stripPrefix(body), &ticket); err != nil {
		return fmt.Errorf("loginUrl 响应无法解析: %w", err)
	}
	if ticket.LoginURL == "" || ticket.LP == "" {
		return fmt.Errorf("loginUrl 响应缺少字段: code=%d %s", ticket.Code, truncate(ticket.Desc, 120))
	}
	png, err := qrcode.Encode(ticket.LoginURL, qrcode.Medium, 512)
	if err != nil {
		return fmt.Errorf("生成二维码: %w", err)
	}

	s.mu.Lock()
	s.qrURL, s.lp, s.qr = ticket.LoginURL, ticket.LP, png
	s.callback = auth.Data.Callback
	s.sid = auth.Data.SID
	s.mu.Unlock()
	s.logf("ticket ready (expires in %s)", time.Until(s.expires).Truncate(time.Second))
	return nil
}

// Snapshot is the UI-facing view of an attempt.
type Snapshot struct {
	State     State  `json:"state"`
	Error     string `json:"error,omitempty"`
	QR        []byte `json:"-"`
	ExpiresAt int64  `json:"expires_at_ms"`
}

// Snapshot reads the current state.
func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{State: s.state, Error: s.errMsg, QR: s.qr, ExpiresAt: s.expires.UnixMilli()}
}

// Token returns the established credential pair.
func (s *Session) Token() (Token, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == nil {
		return Token{}, false
	}
	return *s.token, true
}

// Poll advances the attempt by one long-poll round trip. It is safe to call
// repeatedly; the runtime calls it in a loop.
func (s *Session) Poll(ctx context.Context) (Snapshot, error) {
	s.mu.Lock()
	state, lp := s.state, s.lp
	expired := time.Now().After(s.expires)
	s.mu.Unlock()
	switch state {
	case StateDone, StateFailed, StateExpired:
		return s.Snapshot(), nil
	}
	if expired {
		s.setState(StateExpired, "二维码已过期，请重新生成")
		return s.Snapshot(), nil
	}

	body, err := s.get(ctx, lp)
	if err != nil {
		return s.Snapshot(), nil // transient; the caller polls again
	}
	var res struct {
		Code     int    `json:"code"`
		Desc     string `json:"desc"`
		Location string `json:"location"`
		UserID   int64  `json:"userId"`
	}
	if err := json.Unmarshal(stripPrefix(body), &res); err != nil {
		return s.Snapshot(), nil
	}
	if res.Location == "" {
		if res.Code != 0 {
			s.setState(StateFailed, fmt.Sprintf("小米返回 code=%d %s", res.Code, res.Desc))
		}
		return s.Snapshot(), nil
	}

	s.setState(StateScanned, "")
	s.logf("scan confirmed, location=%s", hostOf(res.Location))
	// The location hands out the session cookies (/sts/oauth).
	if _, err := s.get(ctx, res.Location); err != nil {
		s.setState(StateFailed, "确认后跳转失败："+err.Error())
		return s.Snapshot(), nil
	}
	if err := s.complete(ctx, res.UserID); err != nil {
		s.setState(StateFailed, err.Error())
		return s.Snapshot(), nil
	}
	s.setState(StateDone, "")
	return s.Snapshot(), nil
}

// complete walks the last three SDK steps and exchanges the code.
func (s *Session) complete(ctx context.Context, userID int64) error {
	// Fast path: with the scan cookies in place and a device id that already
	// carries a consent record, authorize answers with the code immediately.
	quick := url.Values{
		"client_id":     {clientID},
		"response_type": {"code"},
		"redirect_uri":  {redirectURI},
		"device_id":     {s.deviceID},
		"state":         {oauthState(s.deviceID)},
		"scope":         {scopeString},
		"skip_confirm":  {"true"},
	}
	if resp, body, err := s.do(ctx, http.MethodGet, authorizeURL+"?"+quick.Encode(), nil, nil); err == nil {
		if code := codeFrom(resp, body); code != "" {
			s.logf("authorize returned a code directly")
			return s.exchange(ctx, code)
		}
		s.logf("quick authorize ended at %s", hostOf(resp.Header.Get("Location")))
	}

	params := url.Values{
		"skip_confirm":  {"false"},
		"response_type": {"code"},
		"redirect_uri":  {redirectURI},
		"state":         {oauthState(s.deviceID)},
		"client_id":     {clientID},
		"device_id":     {s.deviceID},
		"_locale":       {"zh_CN"},
		"_json":         {"true"},
	}
	resp, body, err := s.do(ctx, http.MethodGet, authorizeURL+"?"+params.Encode(), nil, nil)
	if err != nil {
		return fmt.Errorf("authorize: %w", err)
	}
	if code := codeFrom(resp, body); code != "" {
		return s.exchange(ctx, code)
	}
	var auth struct {
		Data struct {
			Pt      json.RawMessage `json:"pt"`
			Follow  string          `json:"followup"`
			ScopeID string          `json:"scope_id"`
			SSign   string          `json:"_ssign"`
		} `json:"data"`
	}
	clean := stripPrefix(body)
	if err := json.Unmarshal(clean, &auth); err != nil {
		return fmt.Errorf("consent page unparsable (HTTP %d): %s", resp.StatusCode, truncate(strings.TrimSpace(string(clean)), 400))
	}
	// pt is a consent token when Xiaomi still needs the user to approve the
	// scope; when the grant already exists it comes back as 0 / "" and the
	// confirm POST has to be skipped.
	pt := rawScalar(auth.Data.Pt)
	deviceHash := md5.Sum([]byte(s.deviceID))
	if pt != "" && pt != "0" {
		form := url.Values{
			"pt":           {pt},
			"device_id":    {hex.EncodeToString(deviceHash[:])},
			"followup":     {auth.Data.Follow},
			"scope_id":     {auth.Data.ScopeID},
			"redirect_uri": {redirectURI},
			"client_id":    {clientID},
			"_json":        {"true"},
			"_ssign":       {auth.Data.SSign},
		}
		resp, body, err = s.do(ctx, http.MethodPost, userAuthURL, strings.NewReader(form.Encode()),
			map[string]string{"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8"})
		if err != nil {
			return fmt.Errorf("userAuthorization: %w", err)
		}
		if code := codeFrom(resp, body); code != "" {
			return s.exchange(ctx, code)
		}
		s.logf("consent posted, redirect=%s", hostOf(resp.Header.Get("Location")))
	} else {
		s.logf("consent already granted (pt=%q), skipping confirm POST", pt)
	}

	// Preferred path once cookies are in place: the account service turns the
	// signed callback into a redirect that carries the code.
	if code, err := s.viaServiceLogin(ctx); err == nil {
		return s.exchange(ctx, code)
	} else {
		s.logf("serviceLogin path failed: %v", err)
	}

	base := url.Values{
		"redirect_uri":         {redirectURI},
		"client_id":            {clientID},
		"response_type":        {"code"},
		"device_id":            {s.deviceID},
		"state":                {oauthState(s.deviceID)},
		"skip_confirm":         {"False"},
		"_locale":              {"zh_CN"},
		"_from_user_authorize": {"true"},
		"confirmed":            {"true"},
	}
	if userID > 0 {
		base.Set("userId", fmt.Sprintf("%d", userID))
	}
	// Xiaomi has changed this last hop more than once; try the documented
	// parameter set first, then the same request without `scope`.
	variants := []url.Values{base, cloneValues(base)}
	variants[0].Set("scope", scopeString)
	var lastErr string
	for i, v := range variants {
		resp, body, err = s.do(ctx, http.MethodGet, authorizeURL+"?"+v.Encode(), nil, nil)
		if err != nil {
			lastErr = err.Error()
			continue
		}
		if code := codeFrom(resp, body); code != "" {
			return s.exchange(ctx, code)
		}
		if loc := resp.Header.Get("Location"); loc != "" {
			s.logf("authorize variant %d redirected to %s", i, truncate(loc, 120))
			if code, err := s.followToCode(ctx, loc); err != nil {
				lastErr = fmt.Sprintf("variant %d: %v", i, err)
			} else {
				return s.exchange(ctx, code)
			}
			continue
		}
		lastErr = fmt.Sprintf("variant %d: HTTP %d body=%s", i, resp.StatusCode,
			truncate(strings.TrimSpace(string(stripPrefix(body))), 200))
		s.logf("authorize variant %d gave no code (HTTP %d)", i, resp.StatusCode)
	}
	return fmt.Errorf("no authorization code (%s)", lastErr)
}

// viaServiceLogin uses the signed sts callback captured during the handshake:
// with the scan cookies in place, serviceLogin answers with a `location` that
// redirects to the app's redirect_uri carrying `code`.
func (s *Session) viaServiceLogin(ctx context.Context) (string, error) {
	s.mu.Lock()
	callback, sid := s.callback, s.sid
	s.mu.Unlock()
	if callback == "" {
		return "", fmt.Errorf("no callback captured")
	}
	if sid == "" {
		sid = "oauth2.0"
	}
	q := url.Values{"callback": {callback}, "sid": {sid}, "_json": {"true"}}
	_, body, err := s.do(ctx, http.MethodGet, "https://account.xiaomi.com/pass/serviceLogin?"+q.Encode(), nil, nil)
	if err != nil {
		return "", err
	}
	var out struct {
		Code     int    `json:"code"`
		Desc     string `json:"desc"`
		Location string `json:"location"`
	}
	if err := json.Unmarshal(stripPrefix(body), &out); err != nil {
		return "", fmt.Errorf("serviceLogin unparsable: %s", truncate(strings.TrimSpace(string(stripPrefix(body))), 160))
	}
	if out.Location == "" {
		return "", fmt.Errorf("serviceLogin code=%d %s", out.Code, truncate(out.Desc, 120))
	}
	s.logf("serviceLogin ok, location=%s", hostOf(out.Location))
	return s.followToCode(ctx, out.Location)
}

// followToCode walks Xiaomi's redirect chain until a `code=` shows up. The
// account service answers with 302s and, at the end, an HTML "the URL has
// moved" page, so both strategies are needed.
func (s *Session) followToCode(ctx context.Context, loc string) (string, error) {
	for hop := 0; hop < 8 && loc != ""; hop++ {
		if code := codeInURL(loc); code != "" {
			return code, nil
		}
		resp, body, err := s.do(ctx, http.MethodGet, loc, nil, nil)
		if err != nil {
			return "", err
		}
		if code := codeFrom(resp, body); code != "" {
			return code, nil
		}
		if code := codeInText(body); code != "" {
			return code, nil
		}
		next := resp.Header.Get("Location")
		if next == "" {
			next = metaRefresh(body)
		}
		if next == loc {
			return "", fmt.Errorf("redirect loop at %s", hostOf(loc))
		}
		s.logf("hop %d -> %s (%d bytes)", hop, hostOf(next), len(body))
		loc = next
	}
	return "", fmt.Errorf("redirect chain ended without a code")
}

// codeInURL extracts ?code=… from a URL that may itself be the redirect_uri.
func codeInURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Query().Get("code")
}

// codeInText finds a code embedded in an HTML/JS hop (front-end redirect pages
// sometimes carry it as text instead of a Location header).
func codeInText(body []byte) string {
	s := string(body)
	for _, marker := range []string{"code=", "code%3D"} {
		i := 0
		for {
			j := strings.Index(s[i:], marker)
			if j < 0 {
				break
			}
			rest := s[i+j+len(marker):]
			end := strings.IndexAny(rest, "&#\"'<> ")
			if end < 0 {
				end = len(rest)
			}
			candidate := rest[:end]
			if looksLikeCode(candidate) {
				return candidate
			}
			i += j + len(marker)
		}
	}
	return ""
}

// looksLikeCode rejects status numbers and stray words.
func looksLikeCode(s string) bool {
	if len(s) < 8 || len(s) > 200 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// metaRefresh pulls the target out of <meta http-equiv="refresh" content="0;url=…">.
func metaRefresh(body []byte) string {
	s := string(body)
	i := strings.Index(strings.ToLower(s), "http-equiv=\"refresh\"")
	if i < 0 {
		return ""
	}
	j := strings.Index(s[i:], "url=")
	if j < 0 {
		return ""
	}
	rest := s[i+j+4:]
	rest = strings.TrimLeft(rest, "'\" ")
	if k := strings.IndexAny(rest, "\"'>"); k >= 0 {
		rest = rest[:k]
	}
	return strings.TrimSpace(rest)
}

func cloneValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for k, vs := range v {
		cp := make([]string, len(vs))
		copy(cp, vs)
		out[k] = cp
	}
	return out
}

// rawScalar turns a JSON value that may be a string or a number into a plain
// string ("0" stays "0", `"abc"` becomes abc).
func rawScalar(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	s := strings.TrimSpace(string(raw))
	if s == "null" {
		return ""
	}
	if len(s) >= 2 && s[0] == '"' {
		var out string
		if err := json.Unmarshal(raw, &out); err == nil {
			return out
		}
	}
	return s
}

func (s *Session) exchange(ctx context.Context, code string) error {
	payload, _ := json.Marshal(map[string]string{
		"code": code, "client_id": clientID, "device_id": s.deviceID, "redirect_uri": redirectURI,
	})
	target := oauthHost + "/app/v2/mico/oauth/get_token?data=" + url.QueryEscape(string(payload))
	_, body, err := s.do(ctx, http.MethodGet, target, nil,
		map[string]string{"content-type": "application/x-www-form-urlencoded"})
	if err != nil {
		return fmt.Errorf("换取 token: %w", err)
	}
	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Result  struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    int    `json:"expires_in"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return fmt.Errorf("解析 token 响应: %w", err)
	}
	if out.Code != 0 || out.Result.AccessToken == "" {
		return fmt.Errorf("小米拒绝换取 token: code=%d %s", out.Code, truncate(out.Message, 120))
	}
	s.mu.Lock()
	s.token = &Token{
		AccessToken:  out.Result.AccessToken,
		RefreshToken: out.Result.RefreshToken,
		ExpiresIn:    out.Result.ExpiresIn,
		ObtainedAt:   time.Now(),
		DeviceID:     s.deviceID,
	}
	s.mu.Unlock()
	s.logf("token exchanged (refresh=%v)", out.Result.RefreshToken != "")
	return nil
}

func (s *Session) setState(st State, msg string) {
	s.mu.Lock()
	prev := s.state
	s.state, s.errMsg = st, msg
	s.mu.Unlock()
	if prev != st {
		s.logf("state %s -> %s %s", prev, st, msg)
	}
}

func (s *Session) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

func (s *Session) get(ctx context.Context, target string) ([]byte, error) {
	_, body, err := s.do(ctx, http.MethodGet, target, nil, nil)
	return body, err
}

func (s *Session) do(ctx context.Context, method, target string, body io.Reader, headers map[string]string) (
	*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp, nil, err
	}
	if resp.StatusCode >= 400 {
		return resp, data, fmt.Errorf("HTTP %d from %s", resp.StatusCode, hostOf(target))
	}
	return resp, data, nil
}

// stripPrefix removes the `&&&START&&&` guard Xiaomi puts in front of JSON.
func stripPrefix(body []byte) []byte {
	if i := strings.Index(string(body), "&&&START&&&"); i >= 0 {
		return body[i+len("&&&START&&&"):]
	}
	return body
}

// codeFrom looks for an OAuth code in the redirect target or in a JSON body.
func codeFrom(resp *http.Response, body []byte) string {
	if loc := resp.Header.Get("Location"); loc != "" {
		if u, err := url.Parse(loc); err == nil {
			if c := u.Query().Get("code"); c != "" {
				return c
			}
		}
	}
	var out struct {
		Code any `json:"code"`
	}
	if err := json.Unmarshal(stripPrefix(body), &out); err == nil {
		if s, ok := out.Code.(string); ok && s != "" {
			return s
		}
		if _, ok := out.Code.(float64); ok {
			// Numeric `code` in these payloads is a status field, not a code.
			return ""
		}
	}
	if loc := resp.Header.Get("Location"); loc != "" {
		if i := strings.Index(loc, "code="); i >= 0 {
			rest := loc[i+5:]
			if j := strings.IndexAny(rest, "&#"); j >= 0 {
				rest = rest[:j]
			}
			return rest
		}
	}
	return ""
}

// oauthState is the value Xiaomi expects for ?state=: SHA-1 of "d=" + device_id.
// Anything else makes the consent lookup miss and the request is bounced to the
// front-end confirmation page.
func oauthState(deviceID string) string {
	sum := sha1.Sum([]byte("d=" + deviceID))
	return hex.EncodeToString(sum[:])
}

// DeviceID derives a stable pseudo device identity from the data directory, so
// each installation looks like one device to Xiaomi across restarts.
func DeviceID(seed string) string {
	sum := md5.Sum([]byte("kanjia:" + seed))
	return "kanjia-" + hex.EncodeToString(sum[:])[:20]
}

func hostOf(raw string) string {
	if raw == "" {
		return "-"
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
