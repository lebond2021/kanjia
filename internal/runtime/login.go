package runtime

import (
	"context"
	"fmt"
	"sync"
	"time"

	"kanjia/internal/xiaomi/login"
)

// loginState keeps the single in-flight QR login and the last observed state.
// The long-poll lives in a background goroutine so HTTP calls stay instant.
type loginState struct {
	mu     sync.Mutex
	sess   *login.Session
	cancel context.CancelFunc
	snap   login.Snapshot
}

// StartLogin asks Xiaomi for a fresh ticket, renders its QR and begins polling.
// A stored refresh token is tried first: if it still works there is nothing to scan.
func (r *Runtime) StartLogin(ctx context.Context) (login.Snapshot, error) {
	// A token that is still good for longer than the refresh window needs no
	// action at all — rotating the chain here would only risk losing it.
	if r.tokenExpires.After(time.Now().Add(refreshWindow)) {
		snap := login.Snapshot{State: login.StateDone, ExpiresAt: r.tokenExpires.UnixMilli()}
		r.setLoginSnap(snap)
		return snap, nil
	}

	if r.refreshToken != "" {
		st, err := r.ForceRefresh(ctx)
		if err == nil {
			r.log.Info("xiaomi: renewed with stored refresh token", "expires_at_ms", st.ExpiresAtMS)
			snap := login.Snapshot{State: login.StateDone, ExpiresAt: st.ExpiresAtMS}
			r.setLoginSnap(snap)
			return snap, nil
		}
		r.log.Warn("xiaomi: stored refresh token rejected, falling back to QR", "err", err)
		r.clearRefresh(ctx, err)
	}

	// Reuse the device identity that already carries consent; a brand new one
	// would be bounced to Xiaomi's front-end confirmation page.
	r.mu.Lock()
	device := r.tokenDevice
	r.mu.Unlock()
	if device == "" {
		device = r.deviceCandidates("")[0]
	}
	sess, err := login.New(ctx, device)
	if err != nil {
		r.log.Warn("xiaomi: login ticket failed", "err", err)
		r.setLoginSnap(login.Snapshot{State: login.StateFailed, Error: err.Error()})
		return login.Snapshot{State: login.StateFailed, Error: err.Error()}, err
	}
	sess.Logf = func(format string, args ...any) {
		r.log.Info("xiaomi login: " + fmt.Sprintf(format, args...))
	}

	r.login.mu.Lock()
	if r.login.cancel != nil {
		r.login.cancel()
	}
	runCtx, cancel := context.WithCancel(r.ctx)
	r.login.sess = sess
	r.login.cancel = cancel
	r.login.snap = sess.Snapshot()
	snap := r.login.snap
	r.login.mu.Unlock()

	r.log.Info("xiaomi: login ticket issued", "expires_at", snap.ExpiresAt)
	go r.loginLoop(runCtx, sess)
	return snap, nil
}

// loginLoop advances the attempt once a second until it settles.
func (r *Runtime) loginLoop(ctx context.Context, sess *login.Session) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		snap, err := sess.Poll(ctx)
		r.login.mu.Lock()
		if r.login.sess == sess {
			r.login.snap = snap
		}
		r.login.mu.Unlock()
		if err != nil {
			r.log.Warn("xiaomi: login poll failed", "err", err)
		}
		switch snap.State {
		case login.StateDone:
			if tok, ok := sess.Token(); ok {
				if err := r.SetTokenInfo(context.WithoutCancel(ctx), tok.AccessToken, tok.RefreshToken, tok.ExpiresAt()); err != nil {
					r.log.Error("xiaomi: install token failed", "err", err)
					r.setLoginSnap(login.Snapshot{State: login.StateFailed, Error: err.Error(), ExpiresAt: snap.ExpiresAt})
					return
				}
				r.log.Info("xiaomi: login completed", "expires_at", tok.ExpiresAt(), "has_refresh", tok.RefreshToken != "")
			}
			return
		case login.StateExpired, login.StateFailed:
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *Runtime) setLoginSnap(snap login.Snapshot) {
	r.login.mu.Lock()
	r.login.snap = snap
	r.login.mu.Unlock()
}

// LoginStatus returns the last observed state without blocking.
func (r *Runtime) LoginStatus(ctx context.Context) (login.Snapshot, error) {
	r.login.mu.Lock()
	defer r.login.mu.Unlock()
	if r.login.sess == nil {
		if r.login.snap.State == login.StateDone {
			return r.login.snap, nil
		}
		return login.Snapshot{State: login.StateExpired}, login.ErrNotFound
	}
	return r.login.snap, nil
}

// LoginQR returns the PNG bytes of the current ticket (nil when none).
func (r *Runtime) LoginQR() []byte {
	r.login.mu.Lock()
	defer r.login.mu.Unlock()
	if r.login.sess == nil {
		return nil
	}
	return r.login.sess.Snapshot().QR
}

// CancelLogin drops the in-flight attempt.
func (r *Runtime) CancelLogin() {
	r.login.mu.Lock()
	if r.login.cancel != nil {
		r.login.cancel()
	}
	r.login.sess = nil
	r.login.cancel = nil
	r.login.snap = login.Snapshot{}
	r.login.mu.Unlock()
}
