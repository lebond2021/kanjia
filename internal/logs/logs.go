// Package logs keeps the last few thousand log lines in memory and mirrors
// everything to a daily file under <data_dir>/logs.
//
// The daemon already writes slog to stdout, which is what `docker logs` reads.
// That is fine while the container lives, and useless the moment it is
// recreated: the json-file driver keeps three 10 MB files and then forgets
// them. "Something went wrong last night" therefore had no answer. This package
// is that answer, in two shapes:
//
//   - a ring buffer the API can read (GET /api/logs), so the UI can show the
//     warnings and errors without shell access;
//   - a dated file per day, pruned after KeepDays, so the evidence survives a
//     restart and can be grepped over a week.
//
// It deliberately does not own the logger: the caller keeps its own handler
// (stdout, json or text) and wraps it, so log routing stays one decision.
package logs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Entry is one captured line. Fields keeps slog attributes as text: the point
// of the ring is to be readable in a browser, not to be machine-joined.
type Entry struct {
	Time   time.Time         `json:"time"`
	Level  string            `json:"level"`
	Msg    string            `json:"msg"`
	Fields map[string]string `json:"fields,omitempty"`
}

// Options configures a Sink. The zero value is usable: no file, 2000 entries.
type Options struct {
	// Dir is where the daily files go. Empty means "keep it in memory only".
	Dir string
	// KeepDays prunes files older than this many days; <= 0 disables the file
	// as well, because an unpruned log directory is a disk leak.
	KeepDays int
	// Buffer is how many entries stay in memory. Default 2000.
	Buffer int
	// MaxBytes rotates a day file once it grows past this size. Default 32 MB.
	MaxBytes int64
	// Now is for tests.
	Now func() time.Time
}

// Sink collects entries and, when Dir is set, appends them to a daily file.
type Sink struct {
	dir      string
	keep     int
	maxBytes int64
	now      func() time.Time

	mu     sync.Mutex
	buf    []Entry
	next   int
	filled bool
	counts map[string]int64

	day     string
	file    *os.File
	written int64
	// writeErr is reported once through the ring itself; repeating it on every
	// line would turn a full disk into a log flood.
	writeErr bool
}

// New opens the sink. A directory that cannot be created is not fatal: the ring
// still works and the caller logs the reason.
func New(opts Options) (*Sink, error) {
	if opts.Buffer <= 0 {
		opts.Buffer = 2000
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = 32 << 20
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Sink{
		dir:      opts.Dir,
		keep:     opts.KeepDays,
		maxBytes: opts.MaxBytes,
		now:      opts.Now,
		buf:      make([]Entry, opts.Buffer),
		counts:   map[string]int64{},
	}
	if s.dir == "" || s.keep <= 0 {
		// KeepDays <= 0 means "no file": an unpruned directory is a disk leak,
		// so the two settings are tied together instead of silently filling a
		// disk nobody is watching.
		s.dir = ""
		return s, nil
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		s.dir = ""
		return s, fmt.Errorf("logs: %w", err)
	}
	s.prune()
	return s, nil
}

// Dir reports where the files live, or "" when only the ring is active.
func (s *Sink) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

// Counts returns a copy of the per-level counters since start.
func (s *Sink) Counts() map[string]int64 {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int64, len(s.counts))
	for k, v := range s.counts {
		out[k] = v
	}
	return out
}

// Add records one line. It never blocks on I/O for long: the file append is a
// single write under the same mutex, and the ring is fixed-size.
func (s *Sink) Add(e Entry) {
	if s == nil {
		return
	}
	if e.Level == "" {
		e.Level = "INFO"
	}
	if e.Fields == nil {
		e.Fields = nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf[s.next] = e
	s.next = (s.next + 1) % len(s.buf)
	if s.next == 0 {
		s.filled = true
	}
	s.counts[strings.ToLower(e.Level)]++
	s.writeLocked(e)
}

// Snapshot returns the newest entries first, filtered by minimum level and a
// case-insensitive substring of the message or a field value.
func (s *Sink) Snapshot(minLevel slog.Level, limit int, q string) []Entry {
	if s == nil {
		return nil
	}
	q = strings.ToLower(strings.TrimSpace(q))
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.next
	if s.filled {
		n = len(s.buf)
	}
	out := make([]Entry, 0, n)
	for i := 1; i <= n; i++ {
		idx := (s.next - i + len(s.buf)*2) % len(s.buf)
		e := s.buf[idx]
		if e.Level == "" {
			continue // never written
		}
		if parseEntryLevel(e.Level) < minLevel {
			continue
		}
		if q != "" && !matches(e, q) {
			continue
		}
		out = append(out, e)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// Close flushes and closes the current file.
func (s *Sink) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeLocked()
}

func matches(e Entry, q string) bool {
	if strings.Contains(strings.ToLower(e.Msg), q) {
		return true
	}
	for k, v := range e.Fields {
		if strings.Contains(strings.ToLower(k), q) || strings.Contains(strings.ToLower(v), q) {
			return true
		}
	}
	return false
}

func parseEntryLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func (s *Sink) writeLocked(e Entry) {
	if s.dir == "" {
		return
	}
	day := e.Time
	if day.IsZero() {
		day = s.now()
	}
	name := day.Format("2006-01-02")
	if s.file == nil || name != s.day {
		if err := s.rotateLocked(name); err != nil {
			s.noteWriteErrorLocked(err)
			return
		}
	}
	if s.written >= s.maxBytes {
		// One rotation per day is enough: the second half of a 32 MB day is
		// not worth a second file, and silently dropping keeps the disk safe.
		return
	}
	line := formatLine(e)
	n, err := s.file.WriteString(line)
	if err != nil {
		s.noteWriteErrorLocked(err)
		return
	}
	s.written += int64(n)
}

func (s *Sink) rotateLocked(name string) error {
	if err := s.closeLocked(); err != nil {
		return err
	}
	path := filepath.Join(s.dir, "kanjia-"+name+".log")
	// O_APPEND so two processes writing the same day (a restart at 23:59) do
	// not clobber each other; O_CREATE because it is usually the first write.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	s.file, s.day, s.written = f, name, st.Size()
	return nil
}

func (s *Sink) closeLocked() error {
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

// noteWriteErrorLocked puts the failure in the ring once, so the UI shows why
// the file stopped growing without the daemon spamming itself.
func (s *Sink) noteWriteErrorLocked(err error) {
	if s.writeErr {
		return
	}
	s.writeErr = true
	s.buf[s.next] = Entry{
		Time:  s.now(),
		Level: "ERROR",
		Msg:   "logs: cannot write log file",
		Fields: map[string]string{
			"dir": s.dir,
			"err": err.Error(),
		},
	}
	s.next = (s.next + 1) % len(s.buf)
	if s.next == 0 {
		s.filled = true
	}
	s.counts["error"]++
}

// prune deletes day files older than KeepDays. It runs once at start instead of
// on every rotation: a week of files is small and the check is a directory scan.
func (s *Sink) prune() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	cutoff := s.now().AddDate(0, 0, -s.keep)
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() || !strings.HasPrefix(name, "kanjia-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		day := strings.TrimSuffix(strings.TrimPrefix(name, "kanjia-"), ".log")
		t, err := time.ParseInLocation("2006-01-02", day, time.Local)
		if err != nil {
			continue
		}
		if t.Before(cutoff) {
			os.Remove(filepath.Join(s.dir, name))
		}
	}
}

func formatLine(e Entry) string {
	var b strings.Builder
	b.WriteString(e.Time.Format("2006-01-02T15:04:05.000Z07:00"))
	b.WriteString(" ")
	b.WriteString(strings.ToUpper(e.Level))
	b.WriteString(" ")
	b.WriteString(e.Msg)
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString(" ")
		b.WriteString(k)
		b.WriteString("=")
		v := e.Fields[k]
		if strings.ContainsAny(v, " \t\"") {
			b.WriteString(fmt.Sprintf("%q", v))
		} else {
			b.WriteString(v)
		}
	}
	b.WriteString("\n")
	return b.String()
}

// Handler wraps another slog.Handler: every record goes to the wrapped handler
// first (so stdout keeps its format) and then into the sink.
type Handler struct {
	next   slog.Handler
	sink   *Sink
	fields []field
	group  string
}

// field is an attribute with its group prefix already applied. slog scopes a
// group to the attributes added after it, so the prefix has to be frozen when
// WithAttrs runs, not when the record is handled.
type field struct{ key, val string }

// NewHandler wraps next. A nil sink returns next unchanged.
func NewHandler(next slog.Handler, sink *Sink) slog.Handler {
	if sink == nil {
		return next
	}
	return &Handler{next: next, sink: sink}
}

func (h *Handler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.next.Enabled(ctx, l)
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	err := h.next.Handle(ctx, r)
	e := Entry{
		Time:  r.Time,
		Level: r.Level.String(),
		Msg:   r.Message,
	}
	if len(h.fields) > 0 || r.NumAttrs() > 0 {
		e.Fields = make(map[string]string, len(h.fields)+r.NumAttrs())
	}
	for _, f := range h.fields {
		e.Fields[f.key] = f.val
	}
	r.Attrs(func(a slog.Attr) bool {
		e.Fields[joinKey(h.group, a.Key)] = a.Value.String()
		return true
	})
	if len(e.Fields) == 0 {
		e.Fields = nil
	}
	h.sink.Add(e)
	return err
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	cp := *h
	cp.next = h.next.WithAttrs(attrs)
	cp.fields = append([]field{}, h.fields...)
	for _, a := range attrs {
		cp.fields = append(cp.fields, field{key: joinKey(h.group, a.Key), val: a.Value.String()})
	}
	return &cp
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	cp := *h
	cp.next = h.next.WithGroup(name)
	if cp.group == "" {
		cp.group = name
	} else {
		cp.group = cp.group + "." + name
	}
	return &cp
}

func joinKey(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}
