// Package livetx shares one transcoder between viewers that ask for exactly the
// same thing.
//
// Every live viewer used to get its own ffmpeg with its own libx264 encoder.
// Measured on production: seven concurrent viewers meant seven encoders and
// ~97% of one core for a single 1280x720 lens. The frames, the input and the
// output parameters are identical for all of them, so the only thing that has to
// be per viewer is the delivery.
//
// The producer owns one ffmpeg process per distinct parameter set and fans its
// fragmented MP4 output out to the clients. A client that joins later gets the
// init segment plus the last complete fragment, which is a keyframe fragment
// because the encoder is started with -movflags +frag_keyframe, so playback can
// start immediately.
//
// What this package deliberately does not do: it does not decide who may watch.
// Authorisation happens before a client is acquired, and a client never inherits
// another client's access.
package livetx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"
)

// Params identifies one shared encoding. Two viewers may share a producer only
// when every field matches: the same picture with a different bitrate, height or
// frame rate is a different encoder.
type Params struct {
	Lens     string
	SrcCodec string
	Height   int
	Rate     string
	FPS      int
	Audio    bool
	LowBand  bool
}

// Key is the identity used to look a producer up.
func (p Params) Key() string {
	return fmt.Sprintf("%s|%s|%d|%s|%d|%t|%t", p.Lens, p.SrcCodec, p.Height, p.Rate, p.FPS, p.Audio, p.LowBand)
}

// Spawn starts one encoder for p and returns its standard output plus whether
// the encoder really carries audio. The runtime supplies this: the encoder has
// to be fed from a hub subscription, which is runtime knowledge, while the
// fan-out below is not.
//
// The audio answer cannot be known before the source is attached (a lens with no
// microphone has no audio), and it is not the same question as p.Audio, which
// only says the viewer asked for sound. Clients learn the answer through
// Client.Audio before they write their first byte, so the HTTP layer can send
// X-Live-Audio honestly.
type Spawn func(ctx context.Context, p Params) (io.ReadCloser, bool, error)

// Options tunes a Hub. The zero value is usable: Idle and Queue fall back to
// defaults and Logger to a discard handler.
type Options struct {
	Spawn  Spawn
	Idle   time.Duration // how long a producer outlives its last client
	Queue  int           // fragments buffered per client
	Logger *slog.Logger
}

const (
	defaultIdle  = 5 * time.Second
	defaultQueue = 64
	// ringFragments is how many complete fragments are kept for a late joiner.
	// One is enough to start playback; two leave room for a client that reads
	// the ring while a new fragment is being appended.
	ringFragments = 2
)

// ErrProducerClosed is returned to a client whose encoder went away.
var ErrProducerClosed = errors.New("livetx: the shared encoder stopped")

// errSpawnTimeout is what a client gets when the encoder neither started nor
// failed inside spawnWait. It exists so a viewer can never wait forever on a
// producer that is stuck before its first byte.
var errSpawnTimeout = errors.New("livetx: the shared encoder did not start in time")

// spawnWait bounds how long a client waits for the producer's spawn result. An
// encoder normally starts in tens of milliseconds; the speech comes from the
// audio decision, which may need up to half a second of source media.
const spawnWait = 6 * time.Second

// Hub owns the producers of one process.
type Hub struct {
	opt Options

	mu   sync.Mutex
	prod map[string]*producer
	done bool
}

// New builds a Hub. Spawn is required.
func New(o Options) *Hub {
	if o.Idle <= 0 {
		o.Idle = defaultIdle
	}
	if o.Queue <= 0 {
		o.Queue = defaultQueue
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Hub{opt: o, prod: make(map[string]*producer)}
}

// Stats reports what is running: producers and the clients attached to them.
func (h *Hub) Stats() (producers, clients int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.prod {
		producers++
		clients += p.clientCount()
	}
	return producers, clients
}

// Acquire attaches a client to the producer for p, starting one if needed. The
// returned client is an io.Reader of fragmented MP4 bytes.
func (h *Hub) Acquire(ctx context.Context, p Params) (*Client, error) {
	if h.opt.Spawn == nil {
		return nil, errors.New("livetx: no spawn function")
	}
	key := p.Key()

	h.mu.Lock()
	if h.done {
		h.mu.Unlock()
		return nil, errors.New("livetx: hub closed")
	}
	prod, ok := h.prod[key]
	if !ok {
		prod = newProducer(p, h.opt)
		prod.onStop = func() { h.remove(key, prod) }
		h.prod[key] = prod
		prod.start()
	}
	h.mu.Unlock()

	return prod.addClient(ctx)
}

// remove drops a producer once it has been idle for long enough.
func (h *Hub) remove(key string, p *producer) {
	h.mu.Lock()
	if cur, ok := h.prod[key]; ok && cur == p {
		delete(h.prod, key)
	}
	h.mu.Unlock()
}

// Close stops every producer. Clients see ErrProducerClosed.
func (h *Hub) Close() {
	h.mu.Lock()
	if h.done {
		h.mu.Unlock()
		return
	}
	h.done = true
	prods := make([]*producer, 0, len(h.prod))
	for _, p := range h.prod {
		prods = append(prods, p)
	}
	h.prod = make(map[string]*producer)
	h.mu.Unlock()

	for _, p := range prods {
		p.stop(ErrProducerClosed)
	}
}

// Client is one viewer's view of a shared producer.
type Client struct {
	prod   *producer
	ctx    context.Context
	ch     chan []byte
	closed chan struct{}
	once   sync.Once
	err    error
	mu     sync.Mutex
	carry  []byte
}

func (c *Client) setErr(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()
}

// Err reports why the stream ended, if it did not end because the client left.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Audio reports whether this client's stream carries sound. It waits for the
// encoder's spawn result, which is the only honest source for that answer: a
// viewer that asked for audio on a lens without a microphone must be told "no"
// before the HTTP headers go out, or its first MSE append is rejected.
func (c *Client) Audio(ctx context.Context) (bool, error) {
	timer := time.NewTimer(spawnWait)
	defer timer.Stop()
	select {
	case <-c.prod.spawned:
		// A producer that is already gone cannot answer "does it have audio";
		// the wrapped reason tells the viewer why instead of pretending the
		// stream is simply silent.
		if err := c.Err(); err != nil {
			return false, err
		}
		c.prod.mu.Lock()
		audio := c.prod.audio
		c.prod.mu.Unlock()
		return audio, nil
	case <-ctx.Done():
		return false, ctx.Err()
	case <-c.closed:
		return false, io.EOF
	case <-timer.C:
		return false, errSpawnTimeout
	}
}

// Read returns the next bytes of the fragmented MP4 stream. It blocks until a
// fragment is available, the client is closed, or the producer stops.
func (c *Client) Read(p []byte) (int, error) {
	for {
		if len(c.carry) > 0 {
			n := copy(p, c.carry)
			c.carry = c.carry[n:]
			return n, nil
		}
		select {
		case <-c.closed:
			return 0, io.EOF
		case buf, ok := <-c.ch:
			if !ok {
				if err := c.Err(); err != nil && !errors.Is(err, ErrProducerClosed) {
					return 0, err
				}
				return 0, io.EOF
			}
			c.carry = buf
		}
	}
}

// Close detaches this client. The producer keeps running for the others.
func (c *Client) Close() error {
	c.once.Do(func() {
		close(c.closed)
		c.prod.removeClient(c)
	})
	return nil
}

// producer owns one encoder and its clients.
type producer struct {
	p      Params
	opt    Options
	key    string
	ctx    context.Context
	stopFn context.CancelFunc

	// spawned is closed once Spawn has returned, successfully or not, so a
	// client can ask "does this encoder carry audio?" without racing the
	// goroutine that is starting it.
	spawned chan struct{}
	audio   bool

	mu      sync.Mutex
	clients map[*Client]struct{}
	init    []byte
	ring    [][]byte
	// pendingMoof holds a moof until its mdat arrives: a fragment is only
	// complete once both are in hand.
	pendingMoof []byte
	closed      bool
	onStop      func()
	idle        *time.Timer
}

func newProducer(p Params, opt Options) *producer {
	ctx, cancel := context.WithCancel(context.Background())
	return &producer{
		p:       p,
		opt:     opt,
		key:     p.Key(),
		ctx:     ctx,
		stopFn:  cancel,
		clients: make(map[*Client]struct{}),
		spawned: make(chan struct{}),
	}
}

func (p *producer) start() {
	go p.run()
}

func (p *producer) clientCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.clients)
}

func (p *producer) run() {
	out, audio, err := p.opt.Spawn(p.ctx, p.p)
	// Publish the audio answer and release every client waiting for it, on the
	// failure path too: a client that waits for a dead encoder is a black screen
	// with no end.
	p.mu.Lock()
	p.audio = audio
	p.mu.Unlock()
	if err != nil {
		// Release the waiters only after the clients have been failed: a client
		// that wakes on spawned and then reads its own error must find one, or it
		// would report "video only" for an encoder that never existed.
		p.opt.Logger.Warn("livetx: encoder did not start", "lens", p.p.Lens, "err", err)
		p.stop(fmt.Errorf("%w: %v", ErrProducerClosed, err))
		close(p.spawned)
		return
	}
	close(p.spawned)
	defer out.Close()

	p.opt.Logger.Info("livetx: shared encoder started", "lens", p.p.Lens,
		"height", p.p.Height, "rate", p.p.Rate, "fps", p.p.FPS,
		"audio", audio, "key", p.key)

	sc := &boxScanner{}
	buf := make([]byte, 64<<10)
	for {
		n, rerr := out.Read(buf)
		if n > 0 {
			boxes := sc.push(buf[:n])
			for _, b := range boxes {
				p.deliver(b)
			}
		}
		if rerr != nil {
			if p.ctx.Err() != nil {
				p.stop(ErrProducerClosed)
				return
			}
			p.opt.Logger.Warn("livetx: encoder stopped", "lens", p.p.Lens, "err", rerr)
			p.stop(fmt.Errorf("%w: %v", ErrProducerClosed, rerr))
			return
		}
	}
}

// deliver routes one complete top-level box. ftyp/moov form the init segment;
// moof starts a fragment that ends with the following mdat.
func (p *producer) deliver(box []byte) {
	kind := boxType(box)
	p.mu.Lock()
	switch kind {
	case "ftyp", "moov":
		p.init = append(p.init, box...)
		clients := p.clientSnapshotLocked()
		p.mu.Unlock()
		// The init segment is useless on its own but mandatory before any
		// fragment, so clients that were already attached get it too.
		for _, c := range clients {
			c.offer(box)
		}
		return
	case "moof":
		// hold the moof until its mdat arrives so a fragment is never split
		p.pendingMoof = box
		p.mu.Unlock()
		return
	case "mdat":
		if p.pendingMoof == nil {
			p.mu.Unlock()
			return
		}
		frag := make([]byte, 0, len(p.pendingMoof)+len(box))
		frag = append(frag, p.pendingMoof...)
		frag = append(frag, box...)
		p.pendingMoof = nil
		p.ring = append(p.ring, frag)
		if len(p.ring) > ringFragments {
			p.ring = p.ring[len(p.ring)-ringFragments:]
		}
		clients := p.clientSnapshotLocked()
		p.mu.Unlock()
		for _, c := range clients {
			c.offer(frag)
		}
		return
	default:
		p.mu.Unlock()
		return
	}
}

// clientSnapshotLocked copies the client set; the caller must hold p.mu.
func (p *producer) clientSnapshotLocked() []*Client {
	out := make([]*Client, 0, len(p.clients))
	for c := range p.clients {
		out = append(out, c)
	}
	return out
}

// addClient registers a client and seeds it with the init segment and the last
// complete fragment so it can start playing without waiting for a new keyframe.
func (p *producer) addClient(ctx context.Context) (*Client, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrProducerClosed
	}
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	c := &Client{
		prod:   p,
		ctx:    ctx,
		ch:     make(chan []byte, p.opt.Queue),
		closed: make(chan struct{}),
	}
	seed := make([][]byte, 0, 1+len(p.ring))
	if len(p.init) > 0 {
		seed = append(seed, p.init)
	}
	for _, frag := range p.ring {
		seed = append(seed, frag)
	}
	p.clients[c] = struct{}{}
	p.mu.Unlock()

	for _, b := range seed {
		c.offer(b)
	}
	p.opt.Logger.Info("livetx: viewer attached", "lens", p.p.Lens,
		"clients", p.clientCount(), "seeded", len(seed))
	return c, nil
}

// offer queues a fragment without ever blocking the producer. A viewer that
// cannot keep up loses whole fragments and then catches up at the next one: the
// alternative is one slow phone stalling every other viewer.
func (c *Client) offer(buf []byte) {
	// A producer that stops between the snapshot and this call has already
	// closed the channel; sending then would panic the encoder goroutine.
	select {
	case <-c.closed:
		return
	default:
	}
	select {
	case c.ch <- buf:
		return
	default:
	}
	// Drop what is queued and keep only the newest fragment: it starts with a
	// keyframe, so the player resumes from there instead of replaying stale
	// pictures.
	for {
		select {
		case <-c.ch:
		default:
			select {
			case c.ch <- buf:
			default:
			}
			return
		}
	}
}

func (p *producer) removeClient(c *Client) {
	p.mu.Lock()
	delete(p.clients, c)
	n := len(p.clients)
	if n == 0 && !p.closed {
		p.idle = time.AfterFunc(p.opt.Idle, func() { p.stopIdle() })
	}
	p.mu.Unlock()
	p.opt.Logger.Info("livetx: viewer left", "lens", p.p.Lens, "clients", n)
}

// stopIdle ends the producer when nobody came back inside the idle window.
func (p *producer) stopIdle() {
	p.mu.Lock()
	if p.closed || len(p.clients) > 0 {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	p.stop(ErrProducerClosed)
	p.opt.Logger.Info("livetx: shared encoder idle, stopped", "lens", p.p.Lens)
}

// stop shuts the producer down and fails every attached client with err.
func (p *producer) stop(err error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	clients := make([]*Client, 0, len(p.clients))
	for c := range p.clients {
		clients = append(clients, c)
	}
	p.clients = make(map[*Client]struct{})
	p.mu.Unlock()

	p.stopFn()
	if p.onStop != nil {
		p.onStop()
	}
	for _, c := range clients {
		c.setErr(err)
		close(c.ch)
	}
}
