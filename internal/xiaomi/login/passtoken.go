package login

// passToken login: the account-level cookie micam already holds can mint a
// fresh OAuth pair without any user interaction. Xiaomi accepts this only when
// the request carries the *same* device_id that was granted consent earlier
// (consent is remembered per client+device), which is why we walk a list of
// candidate device ids instead of inventing a new one.

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const serviceLoginURL = "https://account.xiaomi.com/pass/serviceLogin"

// Minted is a credential pair together with the device identity it belongs to.
// The device id must be reused verbatim when the refresh token is exchanged,
// otherwise Xiaomi answers 96009.
type Minted struct {
	Token    Token
	DeviceID string
}

// MintWithPassToken trades an account passToken for our own access/refresh
// pair. deviceIDs is tried in order; the first one that already carries a
// consent record wins.
func MintWithPassToken(ctx context.Context, timeout time.Duration, passToken string, userID int64, deviceIDs ...string) (Minted, error) {
	if strings.TrimSpace(passToken) == "" {
		return Minted{}, fmt.Errorf("login: empty pass token")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return Minted{}, err
	}
	c := &http.Client{
		Jar:     jar,
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	host, _ := url.Parse("https://account.xiaomi.com/")
	jar.SetCookies(host, []*http.Cookie{
		{Name: "passToken", Value: passToken, Domain: ".xiaomi.com", Path: "/"},
		{Name: "userId", Value: strconv.FormatInt(userID, 10), Domain: ".xiaomi.com", Path: "/"},
	})

	loc, err := serviceLogin(ctx, c)
	if err != nil {
		return Minted{}, err
	}
	if _, _, err := do(ctx, c, http.MethodGet, loc, nil, nil); err != nil {
		return Minted{}, fmt.Errorf("login: sts hop: %w", err)
	}

	var lastErr error
	for _, device := range deviceIDs {
		device = strings.TrimSpace(device)
		if device == "" {
			continue
		}
		code, err := authorizeCode(ctx, c, device, userID)
		if err != nil {
			lastErr = err
			continue
		}
		tok, err := exchangeCode(ctx, c, code, device)
		if err != nil {
			lastErr = err
			continue
		}
		tok.DeviceID = device
		return Minted{Token: tok, DeviceID: device}, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("login: no device id candidates")
	}
	return Minted{}, lastErr
}

// serviceLogin starts an oauth2.0 session and returns the STS hop that plants
// the serviceToken cookie.
func serviceLogin(ctx context.Context, c *http.Client) (string, error) {
	u := serviceLoginURL + "?sid=oauth2.0&_json=true"
	_, body, err := do(ctx, c, http.MethodGet, u, nil, nil)
	if err != nil {
		return "", fmt.Errorf("login: serviceLogin: %w", err)
	}
	var out struct {
		Code     int    `json:"code"`
		Message  string `json:"message"`
		Location string `json:"location"`
	}
	if err := json.Unmarshal(stripPrefix(body), &out); err != nil {
		return "", fmt.Errorf("login: serviceLogin decode: %w", err)
	}
	if out.Location == "" {
		return "", fmt.Errorf("login: serviceLogin rejected code=%d msg=%s", out.Code, out.Message)
	}
	return out.Location, nil
}

// authorizeCode walks the authorize endpoint until a redirect carries ?code=.
func authorizeCode(ctx context.Context, c *http.Client, device string, userID int64) (string, error) {
	sum := sha1.Sum([]byte("d=" + device))
	state := hex.EncodeToString(sum[:])
	base := url.Values{
		"client_id":     {clientID},
		"response_type": {"code"},
		"redirect_uri":  {redirectURI},
		"device_id":     {device},
		"state":         {state},
		"scope":         {scopeString},
		"skip_confirm":  {"true"},
	}
	attempts := []url.Values{cloneValues(base)}
	confirm := cloneValues(base)
	confirm.Set("skip_confirm", "false")
	confirm.Set("_from_user_authorize", "true")
	confirm.Set("confirmed", "true")
	confirm.Set("userId", strconv.FormatInt(userID, 10))
	attempts = append(attempts, confirm)

	var lastErr error
	for i, q := range attempts {
		resp, body, err := do(ctx, c, http.MethodGet, authorizeURL+"?"+q.Encode(), nil, nil)
		if err != nil {
			lastErr = err
			continue
		}
		if code := codeInURL(resp.Header.Get("Location")); code != "" {
			return code, nil
		}
		if code := codeFrom(resp, body); code != "" {
			return code, nil
		}
		lastErr = fmt.Errorf("login: authorize attempt %d ended at %s without a code",
			i, hostOf(resp.Header.Get("Location")))
	}
	return "", lastErr
}

// exchangeCode turns an OAuth code into a token pair.
func exchangeCode(ctx context.Context, c *http.Client, code, device string) (Token, error) {
	payload, err := json.Marshal(map[string]string{
		"client_id":    clientID,
		"redirect_uri": redirectURI,
		"code":         code,
		"device_id":    device,
	})
	if err != nil {
		return Token{}, err
	}
	q := url.Values{}
	q.Set("data", string(payload))
	u := oauthHost + "/app/v2/mico/oauth/get_token?" + q.Encode()
	_, body, err := do(ctx, c, http.MethodGet, u, nil, map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	})
	if err != nil {
		return Token{}, fmt.Errorf("login: token exchange: %w", err)
	}
	var out struct {
		Code   int    `json:"code"`
		Msg    string `json:"message"`
		Result struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    int    `json:"expires_in"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Token{}, fmt.Errorf("login: token decode: %w", err)
	}
	if out.Code != 0 || out.Result.AccessToken == "" {
		return Token{}, fmt.Errorf("login: token rejected code=%d msg=%s", out.Code, truncate(out.Msg, 160))
	}
	return Token{
		AccessToken:  out.Result.AccessToken,
		RefreshToken: out.Result.RefreshToken,
		ExpiresIn:    out.Result.ExpiresIn,
		ObtainedAt:   time.Now(),
		DeviceID:     device,
	}, nil
}

// do performs one request with the session cookies and returns the response.
func do(ctx context.Context, c *http.Client, method, target string, body any, headers map[string]string) (*http.Response, []byte, error) {
	var reader *strings.Reader
	switch v := body.(type) {
	case nil:
		reader = strings.NewReader("")
	case string:
		reader = strings.NewReader(v)
	case []byte:
		reader = strings.NewReader(string(v))
	default:
		return nil, nil, fmt.Errorf("login: unsupported body type %T", body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			break
		}
		if len(buf) > 1<<20 {
			break
		}
	}
	return resp, buf, nil
}
