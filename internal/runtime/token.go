package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"kanjia/internal/xiaomi/login"
	"kanjia/internal/xiaomi/miloco"
)

const (
	settingToken       = "xiaomi.token"
	settingRefresh     = "xiaomi.refresh_token"
	settingTokenExpiry = "xiaomi.token_expires"
	settingDevice      = "xiaomi.device_id"
	settingPassToken   = "xiaomi.pass_token"
	settingUserID      = "xiaomi.user_id"

	// refreshWindow is how much access-token lifetime must remain before the
	// supervisor bothers to mint a new one. The token lasts 72h, so 12h leaves
	// plenty of retries if Xiaomi is unreachable for a while.
	refreshWindow = 12 * time.Hour
	// tokenCheckInterval is how often the supervisor looks at the clock.
	tokenCheckInterval = 30 * time.Minute
	// consentDevice is the device identity Xiaomi Miloco used on this account.
	// Consent is remembered per client+device, so reusing it is what makes an
	// unattended passToken login possible.
	consentDevice = "mico.238f5e90def1552cb51846a80ae67325"
)

// TokenStatus is what /api/system/xiaomi reports.
type TokenStatus struct {
	HasToken     bool   `json:"has_token"`
	HasRefresh   bool   `json:"has_refresh"`
	HasPassToken bool   `json:"has_pass_token"`
	DeviceID     string `json:"device_id,omitempty"`
	ExpiresAtMS  int64  `json:"expires_at_ms"`
	RemainingSec int64  `json:"remaining_sec"`
	LastRefresh  int64  `json:"last_refresh_ms"`
	LastError    string `json:"last_error,omitempty"`
}

// credentials is the persisted login state.
type credentials struct {
	Token     string
	Refresh   string
	Device    string
	PassToken string
	UserID    int64
	Expires   time.Time
}

// loadCredentials reads the persisted set, falling back to the config file.
func (r *Runtime) loadCredentials(ctx context.Context) credentials {
	cred := credentials{Token: r.cfg.Xiaomi.Token, Device: r.cfg.Xiaomi.DeviceID}
	if v, ok, err := r.st.Setting(ctx, settingToken); err == nil && ok && v != "" {
		cred.Token = v
	}
	if v, ok, err := r.st.Setting(ctx, settingRefresh); err == nil && ok {
		cred.Refresh = v
	}
	if v, ok, err := r.st.Setting(ctx, settingDevice); err == nil && ok && v != "" {
		cred.Device = v
	}
	if v, ok, err := r.st.Setting(ctx, settingPassToken); err == nil && ok {
		cred.PassToken = v
	}
	if v, ok, err := r.st.Setting(ctx, settingUserID); err == nil && ok && v != "" {
		var id int64
		if _, err := fmt.Sscanf(v, "%d", &id); err == nil {
			cred.UserID = id
		}
	}
	if v, ok, err := r.st.Setting(ctx, settingTokenExpiry); err == nil && ok && v != "" {
		var sec int64
		if _, err := fmt.Sscanf(v, "%d", &sec); err == nil && sec > 0 {
			cred.Expires = time.Unix(sec, 0)
		}
	}
	return cred
}

// saveCredentials writes the set so a restart keeps working.
func (r *Runtime) saveCredentials(ctx context.Context, cred credentials) {
	set := func(key, value string) {
		if err := r.st.SetSetting(ctx, key, value); err != nil {
			r.log.Warn("xiaomi: persist failed", "key", key, "err", err)
		}
	}
	if cred.Token != "" {
		set(settingToken, cred.Token)
	}
	if cred.Refresh != "" {
		set(settingRefresh, cred.Refresh)
	}
	if cred.Device != "" {
		set(settingDevice, cred.Device)
	}
	if cred.PassToken != "" {
		set(settingPassToken, cred.PassToken)
	}
	if cred.UserID > 0 {
		set(settingUserID, fmt.Sprintf("%d", cred.UserID))
	}
	if !cred.Expires.IsZero() {
		set(settingTokenExpiry, fmt.Sprintf("%d", cred.Expires.Unix()))
	}
}

// deviceCandidates lists the identities to try when minting a new pair. Order
// matters: the stored one keeps the refresh chain stable, the consent one is
// what an unattended login can actually use.
func (r *Runtime) deviceCandidates(stored string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 4)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	add(stored)
	add(r.cfg.Xiaomi.DeviceID)
	add(consentDevice)
	if len(out) == 0 {
		add(randomDevice())
	}
	return out
}

// randomDevice mints a fresh mico.<uuid> identity (used only when nothing else
// is configured; a brand new device needs one manual confirmation).
func randomDevice() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "mico.kanjia"
	}
	return "mico." + hex.EncodeToString(b)
}

// mint exchanges the stored passToken for a brand new pair.
func (r *Runtime) mint(ctx context.Context, pass string, userID int64) (credentials, error) {
	if pass == "" {
		return credentials{}, fmt.Errorf("no pass token stored")
	}
	r.mu.Lock()
	devices := r.deviceCandidates(r.tokenDevice)
	r.mu.Unlock()
	minted, err := login.MintWithPassToken(ctx, 30*time.Second, pass, userID, devices...)
	if err != nil {
		return credentials{}, err
	}
	r.log.Info("xiaomi: minted credentials from pass token", "device", minted.DeviceID,
		"expires_in_h", minted.Token.ExpiresIn/3600)
	return credentials{
		Token:     minted.Token.AccessToken,
		Refresh:   minted.Token.RefreshToken,
		Device:    minted.DeviceID,
		PassToken: pass,
		UserID:    userID,
		Expires:   minted.Token.ExpiresAt(),
	}, nil
}

// refresh exchanges the stored refresh token, falling back to a fresh mint when
// Xiaomi says the chain is dead (96009) and a pass token is available.
func (r *Runtime) refresh(ctx context.Context, cred credentials) (credentials, error) {
	if cred.Refresh == "" {
		return credentials{}, fmt.Errorf("no refresh token stored")
	}
	tok, err := miloco.RefreshDevice(ctx, r.httpClient, cred.Refresh, cred.Device)
	if err != nil {
		if strings.Contains(err.Error(), "96009") && cred.PassToken != "" {
			r.log.Warn("xiaomi: refresh chain dead, minting a new one", "err", err)
			return r.mint(ctx, cred.PassToken, cred.UserID)
		}
		return credentials{}, err
	}
	cred.Token = tok.AccessToken
	if tok.RefreshToken != "" {
		cred.Refresh = tok.RefreshToken
	}
	cred.Expires = tok.ExpiresAt()
	r.tokenRefreshedAt = time.Now()
	r.log.Info("xiaomi: access token refreshed", "expires_in_h", tok.ExpiresIn/3600)
	return cred, nil
}

// apply stores the credential set in memory and on disk.
func (r *Runtime) apply(ctx context.Context, cred credentials) {
	r.mu.Lock()
	r.token = cred.Token
	r.refreshToken = cred.Refresh
	r.tokenDevice = cred.Device
	r.passToken = cred.PassToken
	r.tokenUserID = cred.UserID
	r.tokenExpires = cred.Expires
	r.mu.Unlock()
	r.saveCredentials(ctx, cred)
}

// ensureFresh refreshes at startup when the token is about to expire.
func (r *Runtime) ensureFresh(ctx context.Context, cred credentials) credentials {
	if cred.Refresh == "" {
		return cred
	}
	if !cred.Expires.IsZero() && time.Until(cred.Expires) > refreshWindow {
		return cred
	}
	next, err := r.refresh(ctx, cred)
	if err != nil {
		r.tokenErr = err.Error()
		r.log.Warn("xiaomi: startup refresh failed", "err", err)
		return cred
	}
	r.tokenErr = ""
	r.saveCredentials(ctx, next)
	return next
}

// restartSoon exits the process so systemd reopens every camera session with
// the new token. Re-initialising the MIoT library in place is not safe: its CS2
// threads outlive a re-handshake and the process dies with SIGSEGV.
func (r *Runtime) restartSoon(reason string) {
	r.log.Info("restarting to apply changes", "reason", reason)
	go func() {
		// Long enough for the HTTP response that triggered this to flush.
		time.Sleep(800 * time.Millisecond)
		os.Exit(0)
	}()
}

// RestartService is the exported form of restartSoon, used by the HTTP layer
// after a backup restore has replaced the database on disk.
func (r *Runtime) RestartService(reason string) { r.restartSoon(reason) }

// tokenLoop keeps the access token fresh for as long as the process runs.
func (r *Runtime) tokenLoop() {
	defer r.wg.Done()
	t := time.NewTicker(tokenCheckInterval)
	defer t.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
		}
		ctx, cancel := context.WithTimeout(r.ctx, 60*time.Second)
		r.mu.Lock()
		cred := credentials{
			Token: r.token, Refresh: r.refreshToken, Device: r.tokenDevice,
			PassToken: r.passToken, UserID: r.tokenUserID, Expires: r.tokenExpires,
		}
		r.mu.Unlock()
		if cred.Refresh == "" {
			cancel()
			continue
		}
		if !cred.Expires.IsZero() && time.Until(cred.Expires) > refreshWindow {
			cancel()
			continue
		}
		next, err := r.refresh(ctx, cred)
		cancel()
		if err != nil {
			r.tokenErr = err.Error()
			r.log.Warn("xiaomi: scheduled refresh failed", "err", err)
			continue
		}
		r.tokenErr = ""
		r.apply(context.Background(), next)
		if next.Token != cred.Token {
			r.restartSoon("scheduled refresh")
		}
	}
}

// clearRefresh forgets a refresh token Xiaomi no longer accepts, so the UI
// stops claiming automatic renewal is available.
func (r *Runtime) clearRefresh(ctx context.Context, cause error) {
	r.mu.Lock()
	r.refreshToken = ""
	if cause != nil {
		r.tokenErr = cause.Error()
	}
	r.mu.Unlock()
	if err := r.st.SetSetting(ctx, settingRefresh, ""); err != nil {
		r.log.Warn("xiaomi: clear refresh token failed", "err", err)
	}
}

// SetTokenInfo stores an externally supplied credential set.
func (r *Runtime) SetTokenInfo(ctx context.Context, token, refresh string, expires time.Time) error {
	if token == "" {
		return fmt.Errorf("access token is empty")
	}
	r.mu.Lock()
	cred := credentials{
		Token: token, Refresh: r.refreshToken, Device: r.tokenDevice,
		PassToken: r.passToken, UserID: r.tokenUserID, Expires: r.tokenExpires,
	}
	r.mu.Unlock()
	cred.Token = token
	if refresh != "" {
		cred.Refresh = refresh
	}
	if !expires.IsZero() {
		cred.Expires = expires
	}
	r.apply(ctx, cred)
	r.restartSoon("token installed")
	return nil
}

// SetRefreshToken stores a refresh token and exchanges it right away.
func (r *Runtime) SetRefreshToken(ctx context.Context, refresh string) error {
	if len(refresh) < 20 {
		return fmt.Errorf("refresh token looks too short")
	}
	r.mu.Lock()
	cred := credentials{
		Refresh: refresh, Device: r.tokenDevice, PassToken: r.passToken, UserID: r.tokenUserID,
	}
	r.mu.Unlock()
	next, err := r.refresh(ctx, cred)
	if err != nil {
		r.tokenErr = err.Error()
		return fmt.Errorf("refresh rejected: %w", err)
	}
	r.tokenErr = ""
	r.apply(ctx, next)
	r.restartSoon("refresh token installed")
	return nil
}

// SetPassToken stores an account passToken and mints a fresh pair from it. This
// is the unattended path: no QR, no phone, the chain is ours afterwards.
func (r *Runtime) SetPassToken(ctx context.Context, pass string, userID int64) error {
	pass = strings.TrimSpace(pass)
	if len(pass) < 20 {
		return fmt.Errorf("pass token looks too short")
	}
	next, err := r.mint(ctx, pass, userID)
	if err != nil {
		r.tokenErr = err.Error()
		return fmt.Errorf("pass token rejected: %w", err)
	}
	r.tokenErr = ""
	r.apply(ctx, next)
	r.restartSoon("pass token installed")
	return nil
}

// ForceRefresh exchanges the stored refresh token right now, regardless of the
// remaining lifetime.
func (r *Runtime) ForceRefresh(ctx context.Context) (TokenStatus, error) {
	r.mu.Lock()
	cred := credentials{
		Token: r.token, Refresh: r.refreshToken, Device: r.tokenDevice,
		PassToken: r.passToken, UserID: r.tokenUserID, Expires: r.tokenExpires,
	}
	r.mu.Unlock()
	next, err := r.refresh(ctx, cred)
	if err != nil {
		r.tokenErr = err.Error()
		r.log.Warn("xiaomi: forced refresh failed", "err", err)
		return r.TokenStatus(), fmt.Errorf("refresh rejected: %w", err)
	}
	r.tokenErr = ""
	r.apply(ctx, next)
	return r.TokenStatus(), nil
}

// TokenStatus reports credential health for the UI.
func (r *Runtime) TokenStatus() TokenStatus {
	r.mu.Lock()
	token, refresh, device, pass := r.token, r.refreshToken, r.tokenDevice, r.passToken
	expires := r.tokenExpires
	r.mu.Unlock()
	st := TokenStatus{
		HasToken:     token != "",
		HasRefresh:   refresh != "",
		HasPassToken: pass != "",
		DeviceID:     device,
		LastError:    r.tokenErr,
	}
	if !expires.IsZero() {
		st.ExpiresAtMS = expires.UnixMilli()
		st.RemainingSec = int64(time.Until(expires).Seconds())
	}
	if !r.tokenRefreshedAt.IsZero() {
		st.LastRefresh = r.tokenRefreshedAt.UnixMilli()
	}
	return st
}
