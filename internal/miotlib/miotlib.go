// Package miotlib binds Xiaomi's closed-source libmiot_camera_lite.so at
// runtime via dlopen/dlsym.
//
// The library is never linked at build time: kanjia compiles cleanly without
// it, and the operator drops the .so into <data>/lib (BYOB). All entry points
// are resolved by name on Open and cached as function pointers.
//
// ABI source of truth: micam's ctypes bindings (app/miot/miot_camera.py),
// cross-checked against the DWARF info shipped inside miNVR's copy of the
// library (miss_mico_frame_header_s). The public wrapper header is 32 bytes;
// Frame.Raw keeps the raw bytes so callers can verify the layout on real
// hardware instead of trusting the mapping.
package miotlib

/*
#cgo LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
	const char *did;
	const char *model;
	const char *ip;
	uint8_t     channel_count;
} kj_camera_info;

typedef struct {
	uint8_t *video_qualities;
	uint8_t  enable_audio;
	const char *pin_code;
} kj_camera_config;

// Public wrapper header, codec_id first (as used by micam in production).
typedef struct {
	uint32_t codec_id;
	uint32_t length;
	uint64_t timestamp;
	uint32_t sequence;
	uint32_t frame_type;
	uint8_t  channel;
	uint8_t  pad[7];
} kj_frame_header;

typedef void (*kj_log_fn)(int, const char *);
typedef void (*kj_stat_fn)(int);
typedef void (*kj_raw_fn)(kj_frame_header *, uint8_t *);

typedef void  (*kj_setlog_fn)(kj_log_fn);
typedef int   (*kj_init_fn)(const char *, const char *, const char *);
typedef void *(*kj_new_fn)(kj_camera_info *);
typedef void  (*kj_free_fn)(void *);
typedef int   (*kj_start_fn)(void *, kj_camera_config *);
typedef int   (*kj_stop_fn)(void *);
typedef int   (*kj_status_fn)(void *);
typedef const char *(*kj_version_fn)(void);
typedef int   (*kj_regstat_fn)(void *, kj_stat_fn);
typedef int   (*kj_regraw_fn)(void *, kj_raw_fn, uint8_t);
typedef int   (*kj_update_token_fn)(void *, const char *);
typedef void  (*kj_deinit_fn)(void);

extern void kanjiaLogBridge(int level, char *msg);
extern void kanjiaStatusBridge(int slot, int status);
extern void kanjiaRawBridge(int slot, void *hdr, uint8_t *data, int datalen);

static void kj_tramp_log(int level, const char *msg) { kanjiaLogBridge(level, (char *)msg); }

#define KJ_SLOT(i)                                                       \
	static void kj_stat_##i(int st) { kanjiaStatusBridge(i, st); }        \
	static void kj_raw_##i(kj_frame_header *h, uint8_t *d) {              \
		kanjiaRawBridge(i, (void *)h, d, h ? (int)h->length : 0);         \
	}

KJ_SLOT(0) KJ_SLOT(1) KJ_SLOT(2) KJ_SLOT(3)
KJ_SLOT(4) KJ_SLOT(5) KJ_SLOT(6) KJ_SLOT(7)
KJ_SLOT(8) KJ_SLOT(9) KJ_SLOT(10) KJ_SLOT(11)
KJ_SLOT(12) KJ_SLOT(13) KJ_SLOT(14) KJ_SLOT(15)

static kj_stat_fn kj_stat_table[16] = {
	kj_stat_0, kj_stat_1, kj_stat_2, kj_stat_3,
	kj_stat_4, kj_stat_5, kj_stat_6, kj_stat_7,
	kj_stat_8, kj_stat_9, kj_stat_10, kj_stat_11,
	kj_stat_12, kj_stat_13, kj_stat_14, kj_stat_15,
};

static kj_raw_fn kj_raw_table[16] = {
	kj_raw_0, kj_raw_1, kj_raw_2, kj_raw_3,
	kj_raw_4, kj_raw_5, kj_raw_6, kj_raw_7,
	kj_raw_8, kj_raw_9, kj_raw_10, kj_raw_11,
	kj_raw_12, kj_raw_13, kj_raw_14, kj_raw_15,
};

static kj_stat_fn kj_stat_for(int slot) { return (slot >= 0 && slot < 16) ? kj_stat_table[slot] : 0; }
static kj_raw_fn  kj_raw_for(int slot)  { return (slot >= 0 && slot < 16) ? kj_raw_table[slot] : 0; }

static void kj_set_log(kj_setlog_fn fn) { fn(kj_tramp_log); }

static int   kj_call_init(kj_init_fn fn, const char *host, const char *client, const char *token) { return fn(host, client, token); }
static void *kj_call_new(kj_new_fn fn, kj_camera_info *info) { return fn(info); }
static void  kj_call_free(kj_free_fn fn, void *h) { fn(h); }
static int   kj_call_start(kj_start_fn fn, void *h, kj_camera_config *cfg) { return fn(h, cfg); }
static int   kj_call_stop(kj_stop_fn fn, void *h) { return fn(h); }
static int   kj_call_status(kj_status_fn fn, void *h) { return fn(h); }
static const char *kj_call_version(kj_version_fn fn) { return fn(); }
static int   kj_call_regstat(kj_regstat_fn fn, void *h, int slot) { return fn(h, kj_stat_for(slot)); }
static int   kj_call_regraw(kj_regraw_fn fn, void *h, int slot, uint8_t ch) { return fn(h, kj_raw_for(slot), ch); }
static int   kj_call_update_token(kj_update_token_fn fn, void *h, const char *token) { return fn(h, token); }
static void  kj_call_deinit(kj_deinit_fn fn) { fn(); }

static void kj_copy_header(void *src, uint8_t *dst) { memcpy(dst, src, 32); }
*/
import "C"

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

// Codec ids reported in Frame.CodecID.
const (
	CodecH264 = 4
	CodecH265 = 5
	// CodecOpus is the audio stream the library delivers once Start is called
	// with audio enabled. Measured on the indoor/yard cameras: 48 kHz mono,
	// 20 ms packets of 33–170 bytes. It arrives on the same raw-data callback
	// as the video frames, so the channel is what tells them apart.
	CodecOpus = 1032
)

// Frame types reported in Frame.Type.
const (
	FrameP = 0
	FrameI = 1
)

// Connection states reported by the status callback.
const (
	StatusDisconnected = 1
	StatusConnecting   = 2
	StatusReconnecting = 3
	StatusConnected    = 4
	StatusError        = 5
)

// ErrNotLoaded reports a call made before a successful Open.
var ErrNotLoaded = errors.New("miotlib: library not loaded")

// Frame is one NAL/access unit handed over by the library. Data is a copy the
// caller owns; the library buffer is only valid inside the callback.
type Frame struct {
	CodecID   uint32
	Channel   uint8
	Type      uint32
	Sequence  uint32
	Timestamp uint64
	Data      []byte
	Raw       [32]byte
}

// Keyframe reports whether the frame is an IDR/parameter-carrying frame.
func (f Frame) Keyframe() bool { return f.Type == FrameI }

// Logger receives library log lines.
type Logger func(level int, msg string)

type funcs struct {
	setLog  unsafe.Pointer
	init    unsafe.Pointer
	new     unsafe.Pointer
	free    unsafe.Pointer
	start   unsafe.Pointer
	stop    unsafe.Pointer
	status  unsafe.Pointer
	version unsafe.Pointer
	regStat unsafe.Pointer
	regRaw  unsafe.Pointer
	update  unsafe.Pointer
	deinit  unsafe.Pointer
}

// Lib is a loaded library handle.
type Lib struct {
	path   string
	handle unsafe.Pointer
	fn     funcs

	mu     sync.RWMutex
	logf   Logger
	inited bool
}

// Handlers is installed per camera instance.
type Handlers struct {
	OnFrame  func(Frame)
	OnStatus func(int)
}

type instance struct {
	ptr unsafe.Pointer
	h   *Handlers
}

// Callback slots are process-global because the library hands no user-data
// pointer back to the callbacks. 16 slots are enough for a handful of cameras.
const maxSlots = 16

var (
	slotMu      sync.RWMutex
	globalSlots [maxSlots]*instance

	libMu      sync.Mutex
	loadedLibs []*Lib
)

// Open loads the shared object at path.
func Open(path string) (*Lib, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	// RTLD_NODELETE keeps the library mapped after dlclose. Its internal CS2
	// threads outlive miot_camera_free by a few milliseconds and touching
	// unmapped code there crashes the process on the way out.
	h := C.dlopen(cpath, C.RTLD_NOW|C.RTLD_LOCAL|C.RTLD_NODELETE)
	if h == nil {
		return nil, fmt.Errorf("miotlib: dlopen %s: %s", path, C.GoString(C.dlerror()))
	}

	l := &Lib{path: path, handle: h}
	syms := []struct {
		name string
		dst  *unsafe.Pointer
	}{
		{"miot_camera_set_log_handler", &l.fn.setLog},
		{"miot_camera_init", &l.fn.init},
		{"miot_camera_new", &l.fn.new},
		{"miot_camera_free", &l.fn.free},
		{"miot_camera_start", &l.fn.start},
		{"miot_camera_stop", &l.fn.stop},
		{"miot_camera_status", &l.fn.status},
		{"miot_camera_version", &l.fn.version},
		{"miot_camera_register_status_changed", &l.fn.regStat},
		{"miot_camera_register_raw_data", &l.fn.regRaw},
		{"miot_camera_update_access_token", &l.fn.update},
		{"miot_camera_deinit", &l.fn.deinit},
	}
	for _, s := range syms {
		cname := C.CString(s.name)
		p := C.dlsym(h, cname)
		C.free(unsafe.Pointer(cname))
		if p != nil {
			*s.dst = p
		}
	}
	for _, req := range []struct {
		name string
		p    unsafe.Pointer
	}{
		{"miot_camera_init", l.fn.init},
		{"miot_camera_new", l.fn.new},
		{"miot_camera_start", l.fn.start},
		{"miot_camera_register_raw_data", l.fn.regRaw},
	} {
		if req.p == nil {
			C.dlclose(h)
			return nil, fmt.Errorf("miotlib: missing symbol %s", req.name)
		}
	}

	libMu.Lock()
	loadedLibs = append(loadedLibs, l)
	libMu.Unlock()
	return l, nil
}

// Path returns the shared object path.
func (l *Lib) Path() string { return l.path }

// SetLogger installs a log sink and wires the library's log handler.
func (l *Lib) SetLogger(fn Logger) {
	l.mu.Lock()
	l.logf = fn
	l.mu.Unlock()
	if l.fn.setLog != nil {
		C.kj_set_log((C.kj_setlog_fn)(l.fn.setLog))
	}
}

// Version returns the library version string.
func (l *Lib) Version() string {
	if l.fn.version == nil {
		return "?"
	}
	v := C.kj_call_version((C.kj_version_fn)(l.fn.version))
	if v == nil {
		return "?"
	}
	return C.GoString(v)
}

// Init performs the process-wide login handshake. token is a Xiaomi OAuth
// access token, host is usually mico.api.mijia.tech.
func (l *Lib) Init(host, clientID, token string) error {
	if l.fn.init == nil {
		return ErrNotLoaded
	}
	chost := C.CString(host)
	cclient := C.CString(clientID)
	ctoken := C.CString(token)
	defer C.free(unsafe.Pointer(chost))
	defer C.free(unsafe.Pointer(cclient))
	defer C.free(unsafe.Pointer(ctoken))
	if rc := C.kj_call_init((C.kj_init_fn)(l.fn.init), chost, cclient, ctoken); rc != 0 {
		return fmt.Errorf("miot_camera_init returned %d", rc)
	}
	l.mu.Lock()
	l.inited = true
	l.mu.Unlock()
	return nil
}

// Camera is one opened device instance.
type Camera struct {
	lib  *Lib
	slot int
	ptr  unsafe.Pointer
	h    Handlers

	info   C.kj_camera_info
	qbuf   unsafe.Pointer
	cdid   *C.char
	cmodel *C.char
	cip    *C.char
}

// NewCamera creates a device instance. ip may be empty (the library then uses
// cloud discovery). channelCount is the number of lenses to subscribe to.
func (l *Lib) NewCamera(did, model, ip string, channelCount int) (*Camera, error) {
	if l.fn.new == nil {
		return nil, ErrNotLoaded
	}
	if channelCount < 1 {
		channelCount = 1
	}
	if channelCount > 4 {
		return nil, fmt.Errorf("miotlib: channel count %d out of range", channelCount)
	}

	cam := &Camera{
		lib:    l,
		cdid:   C.CString(did),
		cmodel: C.CString(model),
		cip:    C.CString(ip),
	}
	cam.info = C.kj_camera_info{
		did:           cam.cdid,
		model:         cam.cmodel,
		ip:            cam.cip,
		channel_count: C.uint8_t(channelCount),
	}

	ptr := C.kj_call_new((C.kj_new_fn)(l.fn.new), &cam.info)
	if ptr == nil {
		cam.release()
		return nil, errors.New("miotlib: miot_camera_new returned NULL")
	}
	cam.ptr = ptr

	slotMu.Lock()
	slot := -1
	for i := 0; i < maxSlots; i++ {
		if globalSlots[i] == nil {
			slot = i
			break
		}
	}
	if slot >= 0 {
		globalSlots[slot] = &instance{ptr: ptr, h: &cam.h}
	}
	slotMu.Unlock()

	if slot < 0 {
		C.kj_call_free((C.kj_free_fn)(l.fn.free), ptr)
		cam.release()
		return nil, errors.New("miotlib: no free callback slot")
	}
	cam.slot = slot
	return cam, nil
}

// OnFrame installs the frame sink. Must be called before Start.
func (c *Camera) OnFrame(fn func(Frame)) { c.h.OnFrame = fn }

// OnStatus installs the connection-state sink.
func (c *Camera) OnStatus(fn func(int)) { c.h.OnStatus = fn }

// RegisterWires installs the status callback and one raw callback per channel.
// Call it after NewCamera and before Start.
func (c *Camera) RegisterWires(channels int) error {
	slotMu.RLock()
	live := c.slot >= 0 && c.slot < maxSlots && globalSlots[c.slot] != nil
	slotMu.RUnlock()
	if !live {
		return errors.New("miotlib: camera is closed")
	}
	if c.lib.fn.regStat != nil {
		if rc := C.kj_call_regstat((C.kj_regstat_fn)(c.lib.fn.regStat), c.ptr, C.int(c.slot)); rc != 0 {
			return fmt.Errorf("miot_camera_register_status_changed returned %d", rc)
		}
	}
	for ch := 0; ch < channels; ch++ {
		if rc := C.kj_call_regraw((C.kj_regraw_fn)(c.lib.fn.regRaw), c.ptr, C.int(c.slot), C.uint8_t(ch)); rc != 0 {
			return fmt.Errorf("miot_camera_register_raw_data(ch=%d) returned %d", ch, rc)
		}
	}
	return nil
}

// Start opens the upstream session and begins delivering frames. qualities is
// one entry per channel; a terminator is appended automatically.
func (c *Camera) Start(qualities []uint8, audio bool) error {
	if c.lib.fn.start == nil {
		return ErrNotLoaded
	}
	if len(qualities) == 0 {
		qualities = []uint8{3}
	}
	n := len(qualities) + 1
	// The qualities array must live in C memory: cgo forbids handing C a Go
	// pointer that is itself stored inside Go-allocated memory. It is kept
	// alive until Close because the library may re-read it on reconnect.
	c.qbuf = C.malloc(C.size_t(n))
	if c.qbuf == nil {
		return errors.New("miotlib: out of memory for qualities")
	}
	buf := unsafe.Slice((*C.uint8_t)(c.qbuf), n)
	for i, v := range qualities {
		buf[i] = C.uint8_t(v)
	}
	buf[len(qualities)] = 0

	cfg := C.kj_camera_config{video_qualities: (*C.uint8_t)(c.qbuf), enable_audio: C.uint8_t(boolToU8(audio))}
	rc := C.kj_call_start((C.kj_start_fn)(c.lib.fn.start), c.ptr, &cfg)
	runtime.KeepAlive(c)
	if rc != 0 {
		return fmt.Errorf("miot_camera_start returned %d", rc)
	}
	return nil
}

// Status queries the current connection state.
func (c *Camera) Status() int {
	if c.lib.fn.status == nil || c.ptr == nil {
		return 0
	}
	return int(C.kj_call_status((C.kj_status_fn)(c.lib.fn.status), c.ptr))
}

// Stop stops the upstream session (the instance stays usable).
func (c *Camera) Stop() {
	if c.lib.fn.stop == nil || c.ptr == nil {
		return
	}
	C.kj_call_stop((C.kj_stop_fn)(c.lib.fn.stop), c.ptr)
}

// Close stops, frees and releases the callback slot.
func (c *Camera) Close() {
	if c.ptr == nil {
		return
	}
	c.Stop()
	if c.lib.fn.free != nil {
		C.kj_call_free((C.kj_free_fn)(c.lib.fn.free), c.ptr)
	}
	slotMu.Lock()
	if c.slot >= 0 && c.slot < maxSlots && globalSlots[c.slot] != nil && globalSlots[c.slot].ptr == c.ptr {
		globalSlots[c.slot] = nil
	}
	slotMu.Unlock()
	c.ptr = nil
	c.release()
}

func (c *Camera) release() {
	for _, p := range []*C.char{c.cdid, c.cmodel, c.cip} {
		if p != nil {
			C.free(unsafe.Pointer(p))
		}
	}
	if c.qbuf != nil {
		C.free(c.qbuf)
		c.qbuf = nil
	}
	c.cdid, c.cmodel, c.cip = nil, nil, nil
}

// UpdateToken swaps the OAuth access token used by this camera instance. It is
// the only supported way to refresh credentials without tearing the session
// down; the library applies it on the next reconnect.
func (c *Camera) UpdateToken(token string) error {
	if c.lib.fn.update == nil {
		return ErrNotLoaded
	}
	if c.ptr == nil {
		return errors.New("miotlib: camera closed")
	}
	ctoken := C.CString(token)
	defer C.free(unsafe.Pointer(ctoken))
	if rc := C.kj_call_update_token((C.kj_update_token_fn)(c.lib.fn.update), c.ptr, ctoken); rc != 0 {
		return fmt.Errorf("miot_camera_update_access_token returned %d", rc)
	}
	return nil
}

// Close shuts the library down and unloads it.
func (l *Lib) Close() error {
	if l.fn.deinit != nil {
		C.kj_call_deinit((C.kj_deinit_fn)(l.fn.deinit))
	}
	if l.handle != nil {
		C.dlclose(l.handle)
		l.handle = nil
	}
	libMu.Lock()
	for i, x := range loadedLibs {
		if x == l {
			loadedLibs = append(loadedLibs[:i], loadedLibs[i+1:]...)
			break
		}
	}
	libMu.Unlock()
	return nil
}

func boolToU8(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

//export kanjiaLogBridge
func kanjiaLogBridge(level C.int, msg *C.char) {
	libMu.Lock()
	fns := make([]Logger, 0, len(loadedLibs))
	for _, l := range loadedLibs {
		l.mu.RLock()
		if l.logf != nil {
			fns = append(fns, l.logf)
		}
		l.mu.RUnlock()
	}
	libMu.Unlock()
	s := ""
	if msg != nil {
		s = C.GoString(msg)
	}
	for _, fn := range fns {
		fn(int(level), s)
	}
}

//export kanjiaStatusBridge
func kanjiaStatusBridge(slot C.int, status C.int) {
	i := int(slot)
	if i < 0 || i >= maxSlots {
		return
	}
	slotMu.RLock()
	inst := globalSlots[i]
	var fn func(int)
	if inst != nil {
		fn = inst.h.OnStatus
	}
	slotMu.RUnlock()
	if fn != nil {
		fn(int(status))
	}
}

//export kanjiaRawBridge
func kanjiaRawBridge(slot C.int, hdr unsafe.Pointer, data *C.uint8_t, length C.int) {
	i := int(slot)
	if i < 0 || i >= maxSlots || hdr == nil || data == nil || length <= 0 {
		return
	}
	slotMu.RLock()
	inst := globalSlots[i]
	var fn func(Frame)
	if inst != nil {
		fn = inst.h.OnFrame
	}
	slotMu.RUnlock()
	if fn == nil {
		return
	}

	var raw [32]byte
	C.kj_copy_header(hdr, (*C.uint8_t)(unsafe.Pointer(&raw[0])))

	f := Frame{
		Raw:       raw,
		CodecID:   le32(raw[0:4]),
		Timestamp: le64(raw[8:16]),
		Sequence:  le32(raw[16:20]),
		Type:      le32(raw[20:24]),
		Channel:   raw[24],
	}
	f.Data = C.GoBytes(unsafe.Pointer(data), length)
	fn(f)
}

func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

func le64(b []byte) uint64 {
	return uint64(le32(b[0:4])) | uint64(le32(b[4:8]))<<32
}

// Ready blocks until cond is true or timeout expires. Dev/test helper.
func Ready(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}
