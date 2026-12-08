package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	"kanjia/internal/hub"
	"kanjia/internal/media"
	"kanjia/internal/source/miotsource"
	"kanjia/internal/store"
	"kanjia/internal/xiaomi/proto"
)

// miotSource builds the library-backed upstream for one camera.
func (r *Runtime) miotSource(c store.Camera, channels int, quality uint8, audio bool) hub.Upstream {
	return miotsource.New(miotsource.Config{
		Lib:        r.lib,
		DID:        c.DID,
		Model:      c.Model,
		IP:         c.Host,
		Channels:   channels,
		Quality:    quality,
		Audio:      audio,
		LensPrefix: c.ID,
		OnStatus:   r.setCameraStatus(c.ID),
	})
}

// missCloud returns the Xiaomi Home session the MISS client needs, building it
// from the stored passToken on first use.
//
// The vendored client keeps the login cookies on the Cloud value, so one
// session serves every camera. A changed passToken (the account was re-linked)
// invalidates the cached one.
func (r *Runtime) missCloud() *proto.Cloud {
	r.missMu.Lock()
	defer r.missMu.Unlock()

	pass := r.passToken
	if pass == "" || r.tokenUserID == 0 {
		return nil
	}
	if r.missSession != nil && r.missPass == pass {
		return r.missSession
	}

	cloud := proto.NewCloud("xiaomiio")
	if err := cloud.LoginWithToken(fmt.Sprint(r.tokenUserID), pass); err != nil {
		r.log.Warn("miss: cloud login failed", "err", err)
		return nil
	}
	r.missSession = cloud
	r.missPass = pass
	return cloud
}

// engineFallback runs the MISS client first and drops back to the MIoT library
// when it cannot produce a single frame.
//
// Falling back only on "no frames at all" is deliberate: once the MISS path is
// proven on a body, a mid-stream drop is a reconnect, not a reason to switch
// engines. Switching after a partial stream would also re-send the codec
// parameter sets mid-GOP, which the recorder handles but which gains nothing.
type engineFallback struct {
	primary   hub.Upstream
	secondary hub.Upstream
	log       *slog.Logger
	camera    string
}

func newEngineFallback(primary, secondary hub.Upstream, log *slog.Logger, camera string) hub.Upstream {
	return &engineFallback{primary: primary, secondary: secondary, log: log, camera: camera}
}

func (e *engineFallback) Run(ctx context.Context, emit func(media.Frame)) error {
	var frames atomic.Int64
	err := e.primary.Run(ctx, func(f media.Frame) {
		frames.Add(1)
		emit(f)
	})
	if err == nil || ctx.Err() != nil || frames.Load() > 0 {
		return err
	}

	e.log.Warn("miss: no frames, falling back to the miot library",
		"camera", e.camera, "err", err)
	_ = e.primary.Close()
	return e.secondary.Run(ctx, emit)
}

func (e *engineFallback) Close() error {
	return errors.Join(e.primary.Close(), e.secondary.Close())
}
