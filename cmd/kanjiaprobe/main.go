// Command kanjiaprobe exercises libmiot_camera_lite.so without the rest of the
// NVR: load, init, open one device, register every channel, run for N seconds
// and report per-channel frame statistics plus the raw 32-byte frame headers.
//
// With -hub it runs the same camera through internal/hub, which is how the real
// daemon drives it: one upstream session, GOP replay for late subscribers and
// drop accounting for slow consumers. Not shipped in the production image.
package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"kanjia/internal/hub"
	"kanjia/internal/media"
	"kanjia/internal/miotlib"
	"kanjia/internal/recorder"
	"kanjia/internal/source/miotsource"
)

type lensStats struct {
	frames  atomic.Int64
	bytes   atomic.Int64
	key     atomic.Int64
	params  atomic.Int64
	firstTS atomic.Uint64
	lastTS  atomic.Uint64
}

func main() {
	var (
		libPath  = flag.String("lib", "/vol5/1000/kanjia/lib/libmiot_camera_lite.so", "path to libmiot_camera_lite.so")
		token    = flag.String("token", "", "Xiaomi OAuth access token (falls back to $KANJIA_TOKEN)")
		host     = flag.String("host", "mico.api.mijia.tech", "cloud host")
		clientID = flag.String("client-id", "2882303761520431603", "OAuth client id")
		did      = flag.String("did", "", "device id")
		model    = flag.String("model", "", "device model, e.g. isa.camera.hlmax")
		ip       = flag.String("ip", "", "device LAN ip (optional)")
		channels = flag.Int("channels", 2, "how many lenses to subscribe to")
		quality  = flag.Int("quality", 3, "quality per channel (1=low, 2=default, 3=high)")
		seconds  = flag.Int("seconds", 20, "how long to run")
		audio    = flag.Bool("audio", false, "enable audio")
		dumpDir  = flag.String("dump", "", "write raw Annex-B streams to this directory")
		useHub   = flag.Bool("hub", false, "run the camera through internal/hub")
		slow     = flag.Bool("slow", false, "attach a deliberately slow subscriber to test drop accounting")
		queue    = flag.Int("queue", 256, "hub subscriber queue size")
		record   = flag.String("record", "", "write MP4 segments under this directory")
		segLen   = flag.Int("seg", 8, "target segment length in seconds when -record is set")
	)
	flag.Parse()

	if *token == "" {
		*token = os.Getenv("KANJIA_TOKEN")
	}
	if *token == "" || *did == "" || *model == "" {
		fmt.Fprintln(os.Stderr, "need -token (or $KANJIA_TOKEN), -did and -model")
		os.Exit(2)
	}

	if *dumpDir != "" {
		if err := os.MkdirAll(*dumpDir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "dump dir: %v\n", err)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	lib, err := miotlib.Open(*libPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open: %v\n", err)
		os.Exit(1)
	}
	defer lib.Close()

	var logMu sync.Mutex
	lib.SetLogger(func(level int, msg string) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(os.Stderr, "[lib %d] %s\n", level, msg)
	})

	fmt.Printf("library : %s\nversion : %s\n", lib.Path(), lib.Version())

	if err := lib.Init(*host, *clientID, *token); err != nil {
		fmt.Fprintf(os.Stderr, "init: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("init    : ok")

	start := time.Now()
	if *useHub {
		runHub(ctx, lib, *did, *model, *ip, *channels, uint8(*quality), *seconds, *audio, *slow, *queue,
			*record, time.Duration(*segLen)*time.Second)
	} else {
		runDirect(ctx, lib, *did, *model, *ip, *channels, uint8(*quality), *seconds, *audio, *dumpDir)
	}
	fmt.Printf("elapsed : %.1fs\n", time.Since(start).Seconds())
}

func runHub(ctx context.Context, lib *miotlib.Lib, did, model, ip string, channels int, quality uint8,
	seconds int, audio, slow bool, queue int, recordDir string, segLen time.Duration) {

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	h := hub.New(hub.Options{Logger: logger, QueueSize: queue})
	defer h.Close()

	var rec *recorder.Manager
	if recordDir != "" {
		rec = recorder.NewManager(recorder.Options{
			Root:   recordDir,
			Target: segLen,
			Logger: logger,
			OnSegment: func(info recorder.SegmentInfo) {
				fmt.Printf("segment : lens=%s %s frames=%d bytes=%d data=%d %dx%d keys=%d reason=%s\n",
					info.Lens, info.Path, info.Frames, info.Bytes, info.DataBytes,
					info.Width, info.Height, len(info.Keyframes), info.Reason)
			},
		})
	}

	h.Register(did, func() (hub.Upstream, error) {
		return miotsource.New(miotsource.Config{
			Lib:      lib,
			DID:      did,
			Model:    model,
			IP:       ip,
			Channels: channels,
			Quality:  quality,
			Audio:    audio,
			OnStatus: func(st int) { fmt.Printf("status  : %d\n", st) },
		}), nil
	})

	perLens := map[string]*lensStats{}
	var mu sync.Mutex
	statsFor := func(lens string) *lensStats {
		mu.Lock()
		defer mu.Unlock()
		s := perLens[lens]
		if s == nil {
			s = &lensStats{}
			perLens[lens] = s
		}
		return s
	}

	sub, err := h.Subscribe(did)
	if err != nil {
		fmt.Fprintf(os.Stderr, "subscribe: %v\n", err)
		os.Exit(1)
	}
	defer sub.Close()

	var consumed atomic.Int64
	go func() {
		for ev := range sub.Events() {
			if ev.Reset {
				fmt.Printf("reset   : gen=%d\n", ev.Gen)
				if rec != nil {
					rec.Reset()
				}
				continue
			}
			f := ev.Frame
			if rec != nil {
				rec.Write(f)
			}
			s := statsFor(f.Lens)
			s.frames.Add(1)
			s.bytes.Add(int64(len(f.Data)))
			if f.Keyframe {
				s.key.Add(1)
			}
			if f.HasParams {
				s.params.Add(1)
			}
			if s.firstTS.Load() == 0 {
				s.firstTS.Store(uint64(f.PTS))
			}
			s.lastTS.Store(uint64(f.PTS))
			consumed.Add(1)
		}
	}()

	var slowSub *hub.Subscriber
	if slow {
		slowSub, err = h.Subscribe(did)
		if err != nil {
			fmt.Fprintf(os.Stderr, "slow subscribe: %v\n", err)
		} else {
			defer slowSub.Close()
			go func() {
				for {
					select {
					case <-slowSub.Done():
						return
					case <-time.After(500 * time.Millisecond):
						select {
						case <-slowSub.Events():
						default:
						}
					}
				}
			}()
		}
	}

	// Subscribe a second consumer a few seconds in to prove GOP replay works.
	lateCh := make(chan string, 1)
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(4 * time.Second):
		}
		late, err := h.Subscribe(did)
		if err != nil {
			lateCh <- "late subscribe failed: " + err.Error()
			return
		}
		defer late.Close()
		select {
		case ev := <-late.Events():
			if ev.Reset {
				lateCh <- "first event after replay is a reset"
				return
			}
			lateCh <- fmt.Sprintf("late join first frame: lens=%s keyframe=%v params=%v bytes=%d",
				ev.Frame.Lens, ev.Frame.Keyframe, ev.Frame.HasParams, len(ev.Frame.Data))
		case <-time.After(3 * time.Second):
			lateCh <- "late join got no frame within 3s"
		}
	}()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Duration(seconds) * time.Second)
	defer deadline.Stop()

loop:
	for {
		select {
		case <-ctx.Done():
			fmt.Println("interrupted")
			break loop
		case <-deadline.C:
			break loop
		case <-ticker.C:
			for _, st := range h.Stats() {
				fmt.Printf("t=%4.0fs hub cam=%s running=%v subs=%d frames=%d drops=%d resets=%d reconnects=%d gop=%dB\n",
					time.Since(startRef).Seconds(), st.ID, st.Running, st.Subs, st.Frames, st.Drops,
					st.Resets, st.Reconnects, st.GOPBytes)
			}
		}
	}

	fmt.Println("\n--- summary ---")
	if rec != nil {
		rec.Close()
		for _, st := range rec.Stats() {
			fmt.Printf("recorder: lens=%s segments=%d open_frames=%d dropped=%d waiting_key=%v err=%q\n",
				st.Lens, st.Segments, st.Frames, st.Dropped, st.WaitingKey, st.LastError)
		}
	}
	lenses := make([]string, 0, len(perLens))
	mu.Lock()
	for lens := range perLens {
		lenses = append(lenses, lens)
	}
	mu.Unlock()
	sort.Strings(lenses)
	elapsed := time.Since(startRef).Seconds()
	for _, lens := range lenses {
		s := statsFor(lens)
		n := s.frames.Load()
		var span float64
		if s.lastTS.Load() > s.firstTS.Load() {
			span = float64(s.lastTS.Load()-s.firstTS.Load()) / 1e6
		}
		fmt.Printf("lens=%s frames=%d keyframes=%d params=%d fps=%.2f bytes=%d ts_span=%.1fs\n",
			lens, n, s.key.Load(), s.params.Load(), float64(n)/elapsed, s.bytes.Load(), span)
	}
	fmt.Printf("consumer frames=%d subscriber drops=%d\n", consumed.Load(), sub.Drops())
	if slowSub != nil {
		fmt.Printf("slow subscriber drops=%d\n", slowSub.Drops())
	}
	select {
	case msg := <-lateCh:
		fmt.Println(msg)
	case <-time.After(2 * time.Second):
		fmt.Println("late join result: (none)")
	}
	for _, st := range h.Stats() {
		fmt.Printf("final hub: %+v\n", st)
	}
}

var startRef = time.Now()

func runDirect(ctx context.Context, lib *miotlib.Lib, did, model, ip string, channels int, quality uint8,
	seconds int, audio bool, dumpDir string) {

	cam, err := lib.NewCamera(did, model, ip, channels)
	if err != nil {
		fmt.Fprintf(os.Stderr, "new: %v\n", err)
		os.Exit(1)
	}
	defer cam.Close()
	fmt.Printf("camera  : did=%s model=%s ip=%q channels=%d\n", did, model, ip, channels)

	perCh := make([]*lensStats, channels)
	for i := range perCh {
		perCh[i] = &lensStats{}
	}

	var (
		hexMu  sync.Mutex
		hexOut = map[uint8]bool{}
		dumps  = map[uint8]*os.File{}
	)

	cam.OnFrame(func(f miotlib.Frame) {
		if int(f.Channel) >= len(perCh) {
			return
		}
		if dumpDir != "" {
			hexMu.Lock()
			fh := dumps[f.Channel]
			if fh == nil {
				ext := "265"
				if f.CodecID == miotlib.CodecH264 {
					ext = "264"
				}
				path := fmt.Sprintf("%s/ch%d.%s", dumpDir, f.Channel, ext)
				if out, err := os.Create(path); err == nil {
					dumps[f.Channel] = out
					fh = out
					fmt.Printf("dump    : %s (codec=%d)\n", path, f.CodecID)
				} else {
					fmt.Fprintf(os.Stderr, "dump: %v\n", err)
				}
			}
			hexMu.Unlock()
			if fh != nil {
				fh.Write(f.Data)
			}
		}

		codec := media.CodecH265
		if f.CodecID == miotlib.CodecH264 {
			codec = media.CodecH264
		}
		key, params := media.Classify(codec, f.Data)

		s := perCh[f.Channel]
		s.frames.Add(1)
		s.bytes.Add(int64(len(f.Data)))
		if key {
			s.key.Add(1)
		}
		if params {
			s.params.Add(1)
		}
		if s.firstTS.Load() == 0 {
			s.firstTS.Store(f.Timestamp)
		}
		s.lastTS.Store(f.Timestamp)

		if hexOut[f.Channel] {
			return
		}
		hexMu.Lock()
		if !hexOut[f.Channel] {
			hexOut[f.Channel] = true
			hexMu.Unlock()
			fmt.Printf("hdr ch=%d raw=%s codec=%d type=%d seq=%d ts=%d len=%d key=%v params=%v\n",
				f.Channel, hex.EncodeToString(f.Raw[:]), f.CodecID, f.Type, f.Sequence, f.Timestamp,
				len(f.Data), key, params)
			return
		}
		hexMu.Unlock()
	})

	var stateMu sync.Mutex
	var states []string
	cam.OnStatus(func(st int) {
		stateMu.Lock()
		states = append(states, fmt.Sprintf("%s=%d", time.Now().Format("15:04:05.000"), st))
		stateMu.Unlock()
		fmt.Printf("status  : %d\n", st)
	})

	if err := cam.RegisterWires(channels); err != nil {
		fmt.Fprintf(os.Stderr, "register: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("wires   : registered")

	quals := make([]uint8, channels+1)
	for i := 0; i < channels; i++ {
		quals[i] = quality
	}
	if err := cam.Start(quals, audio); err != nil {
		fmt.Fprintf(os.Stderr, "start: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("start   : ok (quality=%v audio=%v)\n", quals, audio)

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Duration(seconds) * time.Second)
	defer deadline.Stop()

loop:
	for {
		select {
		case <-ctx.Done():
			fmt.Println("interrupted")
			break loop
		case <-deadline.C:
			break loop
		case <-ticker.C:
			for ch, s := range perCh {
				fmt.Printf("t=%4.0fs ch=%d frames=%d key=%d bytes=%d status=%d\n",
					time.Since(startRef).Seconds(), ch, s.frames.Load(), s.key.Load(), s.bytes.Load(), cam.Status())
			}
		}
	}

	elapsed := time.Since(startRef).Seconds()
	cam.Stop()
	for ch, fh := range dumps {
		if err := fh.Close(); err == nil {
			if st, e := os.Stat(fh.Name()); e == nil {
				fmt.Printf("dump ch=%d %s %d bytes\n", ch, fh.Name(), st.Size())
			}
		}
	}

	fmt.Println("\n--- summary ---")
	for ch, s := range perCh {
		n := s.frames.Load()
		var span float64
		if s.lastTS.Load() > s.firstTS.Load() {
			span = float64(s.lastTS.Load()-s.firstTS.Load()) / 1e6
		}
		fmt.Printf("ch=%d frames=%d keyframes=%d params=%d fps=%.2f bytes=%d ts_span=%.1fs\n",
			ch, n, s.key.Load(), s.params.Load(), float64(n)/elapsed, s.bytes.Load(), span)
	}
	stateMu.Lock()
	if len(states) > 0 {
		fmt.Printf("status transitions: %v\n", states)
	}
	stateMu.Unlock()
}
