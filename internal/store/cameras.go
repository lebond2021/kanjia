package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Camera source kinds. "auto" is the default for Xiaomi bodies discovered over
// the MIoT library; CameraSourceRTSP is a plain RTSP URL in Host.
const (
	CameraSourceAuto = "auto"
	CameraSourceRTSP = "rtsp"
	// CameraSourceMiss talks to the camera through the MISS (CS2/TUTK) client
	// instead of the MIoT library. It is the path that can also move the motor
	// and read the SD-card index.
	CameraSourceMiss = "miss"
)

// Camera transport preferences. The MISS client tries the LAN address first and
// falls back to the cloud relay on its own; these values let an operator pin the
// path instead, which is what a camera that lives on another network needs.
const (
	CameraTransportAuto = "auto"
	CameraTransportLAN  = "lan"
	CameraTransportWAN  = "wan"
)

// Camera is one physical body. A dual-lens body carries two lenses but only one
// upstream session.
type Camera struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	DID       string `json:"did"`
	Source    string `json:"source"`
	Transport string `json:"transport"`
	// LowBandwidth caps this camera at 480p/15fps whenever the live pipeline has
	// to transcode. It is for cameras on a thin link - a relay, a distant LAN -
	// where the full stream is more than the link can carry.
	LowBandwidth bool   `json:"low_bandwidth"`
	Host         string `json:"host"`
	Channels     int    `json:"channels"`
	Enabled      bool   `json:"enabled"`
	Settings     string `json:"settings"`
	Zones        string `json:"zones"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

// Lens is one channel of a camera.
type Lens struct {
	ID       string `json:"id"`
	CameraID string `json:"camera_id"`
	Channel  int    `json:"channel"`
	Role     string `json:"role"`
	Name     string `json:"name"`
	Quality  int    `json:"quality"`
	Record   bool   `json:"record"`
	// RecordMode is the per-lens recording mode; empty means "use the global
	// storage.record_mode".
	RecordMode string `json:"record_mode"`
	Detect     bool   `json:"detect"`
	Enabled    bool   `json:"enabled"`
	Settings   string `json:"settings"`
}

// Segment is one recorded fMP4 file.
type Segment struct {
	ID        int64   `json:"id"`
	LensID    string  `json:"lens_id"`
	Path      string  `json:"path"`
	StartMS   int64   `json:"start_ms"`
	EndMS     int64   `json:"end_ms"`
	Keyframes []int64 `json:"keyframes"`
	Bytes     int64   `json:"bytes"`
	Codec     string  `json:"codec"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Closed    bool    `json:"closed"`
	CreatedAt int64   `json:"created_at"`
	// Error records a flush or close failure at the moment the segment ended.
	// Without it a disk write error is indistinguishable from a healthy file once
	// the process is gone: the row looks normal and the bytes are simply short.
	Error string `json:"error,omitempty"`
}

// ---------- cameras ----------

const cameraCols = `id, name, model, did, source, transport, low_bandwidth, host, channels, enabled, settings_json, zones_json, created_at, updated_at`

func scanCamera(sc interface{ Scan(...any) error }) (Camera, error) {
	var c Camera
	var enabled, lowBW int
	err := sc.Scan(&c.ID, &c.Name, &c.Model, &c.DID, &c.Source, &c.Transport, &lowBW, &c.Host, &c.Channels,
		&enabled, &c.Settings, &c.Zones, &c.CreatedAt, &c.UpdatedAt)
	c.Enabled = enabled != 0
	c.LowBandwidth = lowBW != 0
	return c, err
}

// ListCameras returns every camera ordered by name.
func (s *Store) ListCameras(ctx context.Context) ([]Camera, error) {
	rows, err := s.query(ctx, `SELECT `+cameraCols+` FROM cameras ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("store: list cameras: %w", err)
	}
	defer rows.Close()
	out := make([]Camera, 0, 4)
	for rows.Next() {
		c, err := scanCamera(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan camera: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCamera loads one camera.
func (s *Store) GetCamera(ctx context.Context, id string) (Camera, error) {
	c, err := scanCamera(s.db.QueryRowContext(ctx, `SELECT `+cameraCols+` FROM cameras WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, fmt.Errorf("store: get camera: %w", err)
	}
	return c, nil
}

// PutCamera inserts or replaces a camera row.
func (s *Store) PutCamera(ctx context.Context, c Camera) error {
	now := time.Now().UnixMilli()
	if c.CreatedAt == 0 {
		c.CreatedAt = now
	}
	if c.Source == "" {
		c.Source = "auto"
	}
	if c.Transport == "" {
		c.Transport = CameraTransportAuto
	}
	if c.Channels <= 0 {
		c.Channels = 1
	}
	if c.Settings == "" {
		c.Settings = "{}"
	}
	if c.Zones == "" {
		c.Zones = "[]"
	}
	_, err := s.exec(ctx,
		`INSERT INTO cameras(`+cameraCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET
		   name=excluded.name, model=excluded.model, did=excluded.did, source=excluded.source,
		   transport=excluded.transport, low_bandwidth=excluded.low_bandwidth,
		   host=excluded.host, channels=excluded.channels, enabled=excluded.enabled,
		   settings_json=excluded.settings_json, zones_json=excluded.zones_json,
		   updated_at=excluded.updated_at`,
		c.ID, c.Name, c.Model, c.DID, c.Source, c.Transport, boolToInt(c.LowBandwidth), c.Host, c.Channels, boolToInt(c.Enabled),
		c.Settings, c.Zones, c.CreatedAt, now)
	if err != nil {
		return fmt.Errorf("store: put camera: %w", err)
	}
	return nil
}

// DeleteCamera removes a camera and (by cascade) its lenses.
func (s *Store) DeleteCamera(ctx context.Context, id string) error {
	_, err := s.exec(ctx, `DELETE FROM cameras WHERE id = ?`, id)
	return err
}

// CameraExists reports whether a camera row is still there. It answers the one
// question the alert sweep needs: is this alert's subject gone, or just quiet?
func (s *Store) CameraExists(ctx context.Context, id string) (bool, error) {
	rows, err := s.query(ctx, `SELECT 1 FROM cameras WHERE id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("store: camera exists %s: %w", id, err)
	}
	defer rows.Close()
	return rows.Next(), rows.Err()
}

// LensExists is CameraExists for a lens id.
func (s *Store) LensExists(ctx context.Context, id string) (bool, error) {
	rows, err := s.query(ctx, `SELECT 1 FROM lenses WHERE id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("store: lens exists %s: %w", id, err)
	}
	defer rows.Close()
	return rows.Next(), rows.Err()
}

// ---------- lenses ----------

const lensCols = `id, camera_id, channel, role, name, quality, record, detect, enabled, settings_json, record_mode`

func scanLens(sc interface{ Scan(...any) error }) (Lens, error) {
	var l Lens
	var record, detect, enabled int
	err := sc.Scan(&l.ID, &l.CameraID, &l.Channel, &l.Role, &l.Name, &l.Quality,
		&record, &detect, &enabled, &l.Settings, &l.RecordMode)
	l.Record, l.Detect, l.Enabled = record != 0, detect != 0, enabled != 0
	return l, err
}

// CameraSourceOfLens returns the source of the camera a lens belongs to.
//
// The recorder asks this when it opens a segment: an RTSP camera is pulled with
// -an and never delivers audio, so declaring an Opus track for it would write a
// segment whose audio track has zero packets. Players then show a silent audio
// stream and the UI looks broken (KJ-R12-003).
func (s *Store) CameraSourceOfLens(ctx context.Context, lensID string) (string, error) {
	rows, err := s.query(ctx,
		`SELECT c.source FROM lenses l JOIN cameras c ON c.id = l.camera_id WHERE l.id = ?`, lensID)
	if err != nil {
		return "", fmt.Errorf("store: camera source of lens %s: %w", lensID, err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", fmt.Errorf("store: camera source of lens %s: %w", lensID, err)
		}
		return "", fmt.Errorf("store: camera source of lens %s: %w", lensID, sql.ErrNoRows)
	}
	var src string
	if err := rows.Scan(&src); err != nil {
		return "", fmt.Errorf("store: camera source of lens %s: %w", lensID, err)
	}
	return src, rows.Err()
}

// Audio capability of a camera, as stored in cameras.audio.
//
// Unknown is not the same as "no sound": an RTSP camera that has never been
// opened may well carry audio, and the recorder must ask for it once to find
// out. Only a camera that has been opened and stayed silent is AudioNo.
const (
	AudioUnknown = -1
	AudioNo      = 0
	AudioYes     = 1
)

// CameraAudio returns the learned audio capability of one camera.
func (s *Store) CameraAudio(ctx context.Context, cameraID string) (int, error) {
	rows, err := s.query(ctx, `SELECT audio FROM cameras WHERE id = ?`, cameraID)
	if err != nil {
		return AudioUnknown, fmt.Errorf("store: camera audio %s: %w", cameraID, err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return AudioUnknown, fmt.Errorf("store: camera audio %s: %w", cameraID, err)
		}
		return AudioUnknown, fmt.Errorf("store: camera audio %s: %w", cameraID, sql.ErrNoRows)
	}
	var v int
	if err := rows.Scan(&v); err != nil {
		return AudioUnknown, fmt.Errorf("store: camera audio %s: %w", cameraID, err)
	}
	return v, rows.Err()
}

// CameraAudioOfLens returns the learned audio capability of the camera a lens
// belongs to.
//
// The recorder asks this when it opens a segment: a camera known to be silent
// must not declare an Opus track (players then show a dead audio stream,
// KJ-R12-003), and a camera known to have sound must keep it after a restart
// without waiting for the first packet to arrive.
func (s *Store) CameraAudioOfLens(ctx context.Context, lensID string) (int, error) {
	rows, err := s.query(ctx,
		`SELECT c.audio FROM lenses l JOIN cameras c ON c.id = l.camera_id WHERE l.id = ?`, lensID)
	if err != nil {
		return AudioUnknown, fmt.Errorf("store: camera audio of lens %s: %w", lensID, err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return AudioUnknown, fmt.Errorf("store: camera audio of lens %s: %w", lensID, err)
		}
		return AudioUnknown, fmt.Errorf("store: camera audio of lens %s: %w", lensID, sql.ErrNoRows)
	}
	var v int
	if err := rows.Scan(&v); err != nil {
		return AudioUnknown, fmt.Errorf("store: camera audio of lens %s: %w", lensID, err)
	}
	return v, rows.Err()
}

// SetCameraAudio records what a source learned about a camera's sound.
//
// It writes only on a change: the reporter fires once per session, and a
// write per session would keep the WAL busy for no new information.
func (s *Store) SetCameraAudio(ctx context.Context, cameraID string, v int) error {
	if v != AudioNo && v != AudioYes && v != AudioUnknown {
		return fmt.Errorf("store: camera audio %s: %d is not a capability", cameraID, v)
	}
	_, err := s.exec(ctx,
		`UPDATE cameras SET audio = ?, updated_at = ? WHERE id = ? AND audio <> ?`,
		v, time.Now().UnixMilli(), cameraID, v)
	if err != nil {
		return fmt.Errorf("store: set camera audio %s: %w", cameraID, err)
	}
	return nil
}

// ListLenses returns the lenses of one camera (or all when cameraID is empty).
func (s *Store) ListLenses(ctx context.Context, cameraID string) ([]Lens, error) {
	q := `SELECT ` + lensCols + ` FROM lenses`
	args := []any{}
	if cameraID != "" {
		q += ` WHERE camera_id = ?`
		args = append(args, cameraID)
	}
	q += ` ORDER BY camera_id, channel, id`

	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list lenses: %w", err)
	}
	defer rows.Close()
	out := make([]Lens, 0, 4)
	for rows.Next() {
		l, err := scanLens(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan lens: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// GetLens loads one lens.
func (s *Store) GetLens(ctx context.Context, id string) (Lens, error) {
	l, err := scanLens(s.db.QueryRowContext(ctx, `SELECT `+lensCols+` FROM lenses WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return l, ErrNotFound
	}
	if err != nil {
		return l, fmt.Errorf("store: get lens: %w", err)
	}
	return l, nil
}

// PutLens inserts or replaces a lens row.
func (s *Store) PutLens(ctx context.Context, l Lens) error {
	if l.Role == "" {
		l.Role = "main"
	}
	if l.Quality == 0 {
		l.Quality = 3
	}
	if l.Settings == "" {
		l.Settings = "{}"
	}
	_, err := s.exec(ctx,
		`INSERT INTO lenses(`+lensCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET
		   camera_id=excluded.camera_id, channel=excluded.channel, role=excluded.role,
		   name=excluded.name, quality=excluded.quality, record=excluded.record,
		   detect=excluded.detect, enabled=excluded.enabled, settings_json=excluded.settings_json,
		   record_mode=excluded.record_mode`,
		l.ID, l.CameraID, l.Channel, l.Role, l.Name, l.Quality,
		boolToInt(l.Record), boolToInt(l.Detect), boolToInt(l.Enabled), l.Settings, l.RecordMode)
	if err != nil {
		return fmt.Errorf("store: put lens: %w", err)
	}
	return nil
}

// SetLensFlags updates the recording/detection switches of one lens.
func (s *Store) SetLensFlags(ctx context.Context, id string, record, detect *bool) error {
	if record != nil {
		if _, err := s.exec(ctx, `UPDATE lenses SET record = ? WHERE id = ?`, boolToInt(*record), id); err != nil {
			return fmt.Errorf("store: set lens record: %w", err)
		}
	}
	if detect != nil {
		if _, err := s.exec(ctx, `UPDATE lenses SET detect = ? WHERE id = ?`, boolToInt(*detect), id); err != nil {
			return fmt.Errorf("store: set lens detect: %w", err)
		}
	}
	return nil
}

// SetLensRecordMode stores the per-lens recording mode. An empty mode means
// "inherit the global setting".
func (s *Store) SetLensRecordMode(ctx context.Context, id, mode string) error {
	if _, err := s.exec(ctx, `UPDATE lenses SET record_mode = ? WHERE id = ?`, mode, id); err != nil {
		return fmt.Errorf("store: set lens record mode: %w", err)
	}
	return nil
}

// ---------- segments ----------

const segmentCols = `id, lens_id, path, start_ms, end_ms, keyframes, bytes, codec, width, height, closed, created_at`

func scanSegment(sc interface{ Scan(...any) error }) (Segment, error) {
	var s Segment
	var keys string
	var closed int
	err := sc.Scan(&s.ID, &s.LensID, &s.Path, &s.StartMS, &s.EndMS, &keys, &s.Bytes,
		&s.Codec, &s.Width, &s.Height, &closed, &s.CreatedAt)
	s.Closed = closed != 0
	if keys != "" {
		_ = json.Unmarshal([]byte(keys), &s.Keyframes)
	}
	return s, err
}

// InsertSegment records a finished segment. Duplicate paths are ignored.
func (s *Store) InsertSegment(ctx context.Context, seg Segment) (int64, error) {
	keys, _ := json.Marshal(seg.Keyframes)
	res, err := s.exec(ctx,
		`INSERT INTO segments(lens_id, path, start_ms, end_ms, keyframes, bytes, codec, width, height, closed, error, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(path) DO NOTHING`,
		seg.LensID, seg.Path, seg.StartMS, seg.EndMS, string(keys), seg.Bytes,
		seg.Codec, seg.Width, seg.Height, boolToInt(seg.Closed), seg.Error, time.Now().UnixMilli())
	if err != nil {
		return 0, fmt.Errorf("store: insert segment: %w", err)
	}
	id, _ := res.LastInsertId()
	return id, nil
}

// SegmentRange describes a query window.
type SegmentRange struct {
	LensID string
	FromMS int64
	ToMS   int64
	Limit  int
}

// AllSegments returns the id/path/lens/start of every indexed segment. The
// reconciler needs the whole map to spot files the recorder never indexed.
func (s *Store) AllSegments(ctx context.Context) ([]Segment, error) {
	rows, err := s.query(ctx, `SELECT id, lens_id, path, start_ms, end_ms FROM segments`)
	if err != nil {
		return nil, fmt.Errorf("store: all segments: %w", err)
	}
	defer rows.Close()
	var out []Segment
	for rows.Next() {
		var seg Segment
		if err := rows.Scan(&seg.ID, &seg.LensID, &seg.Path, &seg.StartMS, &seg.EndMS); err != nil {
			return nil, fmt.Errorf("store: scan segment: %w", err)
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

// ListSegments returns segments overlapping [FromMS, ToMS), newest first.
// SegmentsBetween returns every segment overlapping [fromMS, toMS) with its
// full metadata. The storage patrol needs duration and size per row, which
// AllSegments deliberately omits.
func (s *Store) SegmentsBetween(ctx context.Context, fromMS, toMS int64) ([]Segment, error) {
	rows, err := s.query(ctx, `SELECT `+segmentCols+` FROM segments
		WHERE end_ms > ? AND start_ms < ? ORDER BY lens_id, start_ms`, fromMS, toMS)
	if err != nil {
		return nil, fmt.Errorf("store: segments between: %w", err)
	}
	defer rows.Close()
	var out []Segment
	for rows.Next() {
		seg, err := scanSegment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

// LastSegmentEnd returns the end of the newest segment for a lens, or 0 when
// the lens has never recorded. The alert loop uses it to spot a recorder that
// stopped writing.
func (s *Store) LastSegmentEnd(ctx context.Context, lensID string) (int64, error) {
	var end sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT MAX(end_ms) FROM segments WHERE lens_id = ?`, lensID).Scan(&end)
	if err != nil {
		return 0, fmt.Errorf("store: last segment end: %w", err)
	}
	return end.Int64, nil
}

func (s *Store) ListSegments(ctx context.Context, r SegmentRange) ([]Segment, error) {
	q := `SELECT ` + segmentCols + ` FROM segments WHERE 1=1`
	args := []any{}
	if r.LensID != "" {
		q += ` AND lens_id = ?`
		args = append(args, r.LensID)
	}
	if r.ToMS > 0 {
		q += ` AND start_ms < ?`
		args = append(args, r.ToMS)
	}
	if r.FromMS > 0 {
		q += ` AND end_ms > ?`
		args = append(args, r.FromMS)
	}
	q += ` ORDER BY start_ms DESC LIMIT ?`
	limit := r.Limit
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	args = append(args, limit)

	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list segments: %w", err)
	}
	defer rows.Close()
	out := make([]Segment, 0, 32)
	for rows.Next() {
		seg, err := scanSegment(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan segment: %w", err)
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

// GetSegment loads one segment by id.
func (s *Store) GetSegment(ctx context.Context, id int64) (Segment, error) {
	seg, err := scanSegment(s.db.QueryRowContext(ctx, `SELECT `+segmentCols+` FROM segments WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return seg, ErrNotFound
	}
	if err != nil {
		return seg, fmt.Errorf("store: get segment: %w", err)
	}
	return seg, nil
}

// DeleteSegment removes one row and reports the file path that was recorded.
func (s *Store) DeleteSegment(ctx context.Context, id int64) (string, error) {
	seg, err := s.GetSegment(ctx, id)
	if err != nil {
		return "", err
	}
	if _, err := s.exec(ctx, `DELETE FROM segments WHERE id = ?`, id); err != nil {
		return "", fmt.Errorf("store: delete segment: %w", err)
	}
	return seg.Path, nil
}

// SegmentStats aggregates storage usage.
type SegmentStats struct {
	Count  int64 `json:"count"`
	Bytes  int64 `json:"bytes"`
	Oldest int64 `json:"oldest_ms"`
	Newest int64 `json:"newest_ms"`
}

// SegmentUsage returns totals for one lens or for everything.
func (s *Store) SegmentUsage(ctx context.Context, lensID string) (SegmentStats, error) {
	q := `SELECT COUNT(1), COALESCE(SUM(bytes),0), COALESCE(MIN(start_ms),0), COALESCE(MAX(end_ms),0) FROM segments`
	args := []any{}
	if lensID != "" {
		q += ` WHERE lens_id = ?`
		args = append(args, lensID)
	}
	var st SegmentStats
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&st.Count, &st.Bytes, &st.Oldest, &st.Newest)
	if err != nil {
		return st, fmt.Errorf("store: segment usage: %w", err)
	}
	return st, nil
}

// OldestSegments returns the n oldest segments, used by retention.
func (s *Store) OldestSegments(ctx context.Context, n int) ([]Segment, error) {
	if n <= 0 {
		n = 100
	}
	rows, err := s.query(ctx,
		`SELECT `+segmentCols+` FROM segments ORDER BY start_ms ASC LIMIT ?`, n)
	if err != nil {
		return nil, fmt.Errorf("store: oldest segments: %w", err)
	}
	defer rows.Close()
	out := make([]Segment, 0, n)
	for rows.Next() {
		seg, err := scanSegment(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan segment: %w", err)
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

// SegmentsBefore lists segments that end before cutMS, oldest first.
func (s *Store) SegmentsBefore(ctx context.Context, cutMS int64, limit int) ([]Segment, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.query(ctx,
		`SELECT `+segmentCols+` FROM segments WHERE end_ms < ? ORDER BY start_ms ASC LIMIT ?`, cutMS, limit)
	if err != nil {
		return nil, fmt.Errorf("store: segments before: %w", err)
	}
	defer rows.Close()
	out := make([]Segment, 0, limit)
	for rows.Next() {
		seg, err := scanSegment(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan segment: %w", err)
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

// SegmentsToArchive lists closed segments that ended before cutMS and have not
// been archived yet, oldest first. Segments without a file (path empty) are
// skipped: there is nothing to copy.
func (s *Store) SegmentsToArchive(ctx context.Context, cutMS int64, limit int) ([]Segment, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.query(ctx,
		`SELECT `+segmentCols+` FROM segments
		 WHERE archived_at = 0 AND closed = 1 AND path <> '' AND end_ms < ?
		 ORDER BY start_ms ASC LIMIT ?`, cutMS, limit)
	if err != nil {
		return nil, fmt.Errorf("store: segments to archive: %w", err)
	}
	defer rows.Close()
	out := make([]Segment, 0, limit)
	for rows.Next() {
		seg, err := scanSegment(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan segment: %w", err)
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

// MarkSegmentArchived records that a copy exists in the archive dir. The row
// keeps pointing at the local file, so playback is unaffected.
func (s *Store) MarkSegmentArchived(ctx context.Context, id, atMS int64) error {
	if _, err := s.wdb.ExecContext(ctx, `UPDATE segments SET archived_at = ? WHERE id = ?`, atMS, id); err != nil {
		return fmt.Errorf("store: mark archived: %w", err)
	}
	return nil
}

// MoveSegmentPath repoints a segment at the archive copy and marks it archived.
// Used by archive_move, where the local file is deleted after the copy checks out.
func (s *Store) MoveSegmentPath(ctx context.Context, id int64, path string, atMS int64) error {
	res, err := s.wdb.ExecContext(ctx,
		`UPDATE segments SET path = ?, archived_at = ? WHERE id = ?`, path, atMS, id)
	if err != nil {
		return fmt.Errorf("store: move segment: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ArchivedBytes reports how many bytes live in the archive, for the storage card.
func (s *Store) ArchivedBytes(ctx context.Context) (int64, int, error) {
	var bytes int64
	var count int
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(bytes), 0), COUNT(*) FROM segments WHERE archived_at > 0`).Scan(&bytes, &count)
	if err != nil {
		return 0, 0, fmt.Errorf("store: archived bytes: %w", err)
	}
	return bytes, count, nil
}
