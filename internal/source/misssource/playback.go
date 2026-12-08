package misssource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"kanjia/internal/media"
	"kanjia/internal/xiaomi/proto"
	"kanjia/internal/xiaomi/proto/miss"
)

// PlaybackConfig describes one SD-card playback session.
//
// Playback cannot share the live session: the camera refuses a third
// connection, so the caller has to take the camera offline first and hand it
// back when the viewer leaves.
type PlaybackConfig struct {
	Cloud   *proto.Cloud
	Region  string
	DID     string
	Model   string
	IP      string
	Channel int
	Audio   bool
	From    int64 // unix seconds of the first frame
	Speed   int   // 1, 4, 16
	Lens    string
	Queue   int
	Log     *slog.Logger
}

// Playback is a one-shot stream off the camera's own card.
type Playback struct {
	client *miss.Client
	ch     chan media.Frame
	stop   chan struct{}
	once   sync.Once
	lens   string
	audio  bool
	log    *slog.Logger
	drops  int64
}

// PlaybackStream opens a dedicated session and starts reading from From.
func PlaybackStream(ctx context.Context, cfg PlaybackConfig) (*Playback, error) {
	if cfg.Cloud == nil {
		return nil, errors.New("miss: no account session")
	}
	if cfg.IP == "" {
		return nil, errors.New("miss: camera has no local ip")
	}
	if cfg.Queue <= 0 {
		cfg.Queue = 256
	}
	if cfg.Speed <= 0 {
		cfg.Speed = 1
	}
	audio := "0"
	if cfg.Audio {
		audio = "1"
	}

	// dialURL only needs the connection half of Config, so a throwaway Source
	// is enough and keeps the signing in one place.
	dialer := &Source{cfg: Config{
		Cloud: cfg.Cloud, Region: cfg.Region,
		DID: cfg.DID, Model: cfg.Model, IP: cfg.IP,
	}}
	raw, err := dialer.dialURL()
	if err != nil {
		return nil, err
	}
	client, err := miss.NewClient(raw)
	if err != nil {
		return nil, fmt.Errorf("miss: playback dial: %w", err)
	}
	channel := strconv.Itoa(cfg.Channel)
	if err := client.StartMedia(channel, "hd", audio); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("miss: playback media: %w", err)
	}
	// endTime 0 means "play until told to stop"; offset 0 starts at the first
	// keyframe at or after From.
	if err := client.StartPlayback(int(cfg.From), 0, 0, cfg.Speed, channel); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("miss: start playback: %w", err)
	}

	p := &Playback{
		client: client,
		ch:     make(chan media.Frame, cfg.Queue),
		stop:   make(chan struct{}),
		lens:   cfg.Lens,
		audio:  cfg.Audio,
		log:    cfg.Log,
	}
	go p.run(ctx)
	return p, nil
}

// Frames is the packet stream, already converted to the internal frame type.
func (p *Playback) Frames() <-chan media.Frame { return p.ch }

// Drops counts frames the viewer was too slow to take.
func (p *Playback) Drops() int64 { return p.drops }

func (p *Playback) run(ctx context.Context) {
	defer close(p.ch)
	go func() {
		select {
		case <-ctx.Done():
		case <-p.stop:
		}
		_ = p.client.Close()
	}()

	for {
		pkt, err := p.client.ReadPacket()
		if err != nil {
			select {
			case <-p.stop:
			case <-ctx.Done():
			default:
				if p.log != nil {
					p.log.Debug("miss: playback ended", "lens", p.lens, "err", err)
				}
			}
			return
		}
		f, ok := frameFromPacket(p.lens, pkt, time.Now().UnixMicro(), p.audio)
		if !ok {
			continue
		}
		select {
		case p.ch <- f:
		default:
			p.drops++
		}
	}
}

// Close stops the session. Safe to call twice.
func (p *Playback) Close() {
	p.once.Do(func() { close(p.stop) })
}
