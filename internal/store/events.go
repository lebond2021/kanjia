package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Event is a detected activity window on one lens.
type Event struct {
	ID         int64   `json:"id"`
	LensID     string  `json:"lens_id"`
	Type       string  `json:"type"`
	Level      int     `json:"level"`
	StartMS    int64   `json:"start_ms"`
	EndMS      int64   `json:"end_ms"`
	Score      float64 `json:"score"`
	HasPerson  bool    `json:"has_person"`
	Zones      string  `json:"zones"`
	ClipPath   string  `json:"clip_path"`
	ThumbPath  string  `json:"thumb_path"`
	Detections string  `json:"detections"`
	Handled    bool    `json:"handled"`
	HandledAt  int64   `json:"handled_at"`
	CreatedAt  int64   `json:"created_at"`
	// FaceStatus says what the recognizer made of this event: named, unknown,
	// small, night, no_face, or rejected:<why>. Empty on events recorded
	// before the column existed, and on events with no person in them.
	FaceStatus string `json:"face_status,omitempty"`
	// FaceScanMS is when the native backfill last looked at this event. Zero
	// means "never", which is how the pass knows an event recorded before the
	// rescan read the recordings is still owed one look.
	FaceScanMS int64 `json:"face_scan_ms,omitempty"`
	// Faces is filled by the HTTP layer (it is not a column).
	Faces []EventFace `json:"faces,omitempty"`
}

// EventFilter narrows ListEvents.
type EventFilter struct {
	LensID   string
	Type     string
	Types    []string
	MinScore float64
	FromMS   int64
	ToMS     int64
	Handled  *bool
	Limit    int
	Offset   int
	// Query is a case-insensitive substring match over the things a person can
	// actually name: the lens, a recognised face, or a region rule.
	Query string
	// HasClip narrows to events that do (true) or do not (false) have a clip.
	HasClip *bool
	// PersonID keeps only events where that person was recognised.
	PersonID int64
}

// InsertEvent stores an event and returns its id.
func (s *Store) InsertEvent(ctx context.Context, e Event) (int64, error) {
	if e.LensID == "" {
		return 0, errors.New("store: event lens is required")
	}
	if e.Type == "" {
		e.Type = "motion"
	}
	if e.CreatedAt == 0 {
		e.CreatedAt = time.Now().UnixMilli()
	}
	res, err := s.exec(ctx, `
		INSERT INTO events (lens_id, type, level, start_ms, end_ms, score, has_person,
		                    zones, clip_path, thumb_path, detections, handled, handled_at, created_at, face_status,
		                    face_scan_ms)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.LensID, e.Type, e.Level, e.StartMS, e.EndMS, e.Score, boolInt(e.HasPerson),
		e.Zones, e.ClipPath, e.ThumbPath, e.Detections, boolInt(e.Handled), e.HandledAt, e.CreatedAt, e.FaceStatus,
		e.FaceScanMS)
	if err != nil {
		return 0, fmt.Errorf("store: insert event: %w", err)
	}
	return res.LastInsertId()
}

// SetEventFaceStatus records what the recognizer made of an event. It is
// written after the fact, once the face pass finishes, so an event shows the
// reason it has no name instead of looking like the face code never ran.
func (s *Store) SetEventFaceStatus(ctx context.Context, id int64, status string) error {
	if id <= 0 {
		return nil
	}
	if _, err := s.exec(ctx, `UPDATE events SET face_status = ? WHERE id = ?`, status, id); err != nil {
		return fmt.Errorf("store: set event face status: %w", err)
	}
	return nil
}

// SetEventFaceScan records that the native backfill has looked at an event. It
// is the marker the pass uses to skip work: an event is owed one look with the
// current rescan, not one look per pass.
func (s *Store) SetEventFaceScan(ctx context.Context, id, ms int64) error {
	if id <= 0 {
		return nil
	}
	if ms <= 0 {
		ms = time.Now().UnixMilli()
	}
	if _, err := s.exec(ctx, `UPDATE events SET face_scan_ms = ? WHERE id = ?`, ms, id); err != nil {
		return fmt.Errorf("store: set event face scan: %w", err)
	}
	return nil
}

// CountEventFaceStatus counts the recognizer's verdicts since fromMS. It is what
// turns "recognition feels bad" into a number an operator can watch move.
func (s *Store) CountEventFaceStatus(ctx context.Context, fromMS int64) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT face_status, COUNT(*) FROM events
		  WHERE start_ms >= ? AND face_status <> ''
		  GROUP BY face_status`, fromMS)
	if err != nil {
		return nil, fmt.Errorf("store: count face status: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, fmt.Errorf("store: scan face status: %w", err)
		}
		out[k] = n
	}
	return out, rows.Err()
}

// GetEvent loads one event.
func (s *Store) GetEvent(ctx context.Context, id int64) (Event, error) {
	row := s.db.QueryRowContext(ctx, eventColumns+` WHERE id = ?`, id)
	return scanEvent(row)
}

// ListEvents returns events newest first.
func (s *Store) ListEvents(ctx context.Context, f EventFilter) ([]Event, error) {
	where, args := eventWhere(f)
	q := eventColumns
	if where != "" {
		q += " WHERE " + where
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	q += " ORDER BY start_ms DESC, id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, maxInt(f.Offset, 0))

	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list events: %w", err)
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CountEvents returns how many rows match the filter, so the UI can say "312
// events" instead of "60+" and stop guessing whether scrolling is worth it.
func (s *Store) CountEvents(ctx context.Context, f EventFilter) (int, error) {
	where, args := eventWhere(f)
	q := `SELECT COUNT(*) FROM events`
	if where != "" {
		q += " WHERE " + where
	}
	var n int
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: count events: %w", err)
	}
	return n, nil
}

// eventWhere builds the shared WHERE clause for listing and counting.
func eventWhere(f EventFilter) (string, []any) {
	var where []string
	var args []any
	if f.LensID != "" {
		where = append(where, "lens_id = ?")
		args = append(args, f.LensID)
	}
	if f.Type != "" {
		where = append(where, "type = ?")
		args = append(args, f.Type)
	}
	if len(f.Types) > 0 {
		ph := make([]string, len(f.Types))
		for i, t := range f.Types {
			ph[i] = "?"
			args = append(args, t)
		}
		where = append(where, "type IN ("+strings.Join(ph, ",")+")")
	}
	if f.MinScore > 0 {
		where = append(where, "score >= ?")
		args = append(args, f.MinScore)
	}
	if f.FromMS > 0 {
		where = append(where, "end_ms >= ?")
		args = append(args, f.FromMS)
	}
	if f.ToMS > 0 {
		where = append(where, "start_ms <= ?")
		args = append(args, f.ToMS)
	}
	if f.Handled != nil {
		where = append(where, "handled = ?")
		args = append(args, boolInt(*f.Handled))
	}
	if f.HasClip != nil {
		if *f.HasClip {
			where = append(where, "clip_path <> ''")
		} else {
			where = append(where, "clip_path = ''")
		}
	}
	if f.PersonID > 0 {
		where = append(where, `EXISTS (SELECT 1 FROM event_faces ef WHERE ef.event_id = events.id AND ef.person_id = ?)`)
		args = append(args, f.PersonID)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		// One box, three things worth searching: who was recognised, which rule
		// fired, and which lens it happened on. All three are names a person
		// typed somewhere else in the product.
		like := "%" + strings.ToLower(q) + "%"
		where = append(where, `(
			EXISTS (SELECT 1 FROM event_faces ef JOIN persons p ON p.id = ef.person_id
			        WHERE ef.event_id = events.id AND LOWER(p.name) LIKE ?)
			OR EXISTS (SELECT 1 FROM lenses l WHERE l.id = events.lens_id AND LOWER(l.name) LIKE ?)
			OR LOWER(zones) LIKE ?
		)`)
		args = append(args, like, like, like)
	}
	if len(where) == 0 {
		return "", nil
	}
	return strings.Join(where, " AND "), args
}

// SetEventHandled flips the handled flag.
func (s *Store) SetEventHandled(ctx context.Context, id int64, handled bool) error {
	var at int64
	if handled {
		at = time.Now().UnixMilli()
	}
	res, err := s.exec(ctx, `UPDATE events SET handled = ?, handled_at = ? WHERE id = ?`, boolInt(handled), at, id)
	if err != nil {
		return fmt.Errorf("store: update event: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ExtendEvent pushes the end of an open event forward.
func (s *Store) ExtendEvent(ctx context.Context, id, endMS int64) error {
	if _, err := s.exec(ctx, `UPDATE events SET end_ms = ? WHERE id = ? AND end_ms < ?`, endMS, id, endMS); err != nil {
		return fmt.Errorf("store: extend event: %w", err)
	}
	return nil
}

// UpdateEventClip records the extracted clip path.
func (s *Store) UpdateEventClip(ctx context.Context, id int64, path string) error {
	if _, err := s.exec(ctx, `UPDATE events SET clip_path = ? WHERE id = ?`, path, id); err != nil {
		return fmt.Errorf("store: update event clip: %w", err)
	}
	return nil
}

// SegmentAt returns the segment of a lens that contains ms.
func (s *Store) SegmentAt(ctx context.Context, lensID string, ms int64) (Segment, error) {
	seg, err := scanSegment(s.db.QueryRowContext(ctx, `SELECT `+segmentCols+`
		FROM segments WHERE lens_id = ? AND start_ms <= ? AND end_ms >= ?
		ORDER BY start_ms DESC LIMIT 1`, lensID, ms, ms))
	if errors.Is(err, sql.ErrNoRows) {
		return seg, ErrNotFound
	}
	if err != nil {
		return seg, fmt.Errorf("store: segment at: %w", err)
	}
	return seg, nil
}

// DeleteEvent removes one event and returns the removed row.
func (s *Store) DeleteEvent(ctx context.Context, id int64) (Event, error) {
	e, err := s.GetEvent(ctx, id)
	if err != nil {
		return Event{}, err
	}
	if _, err := s.exec(ctx, `DELETE FROM events WHERE id = ?`, id); err != nil {
		return Event{}, fmt.Errorf("store: delete event: %w", err)
	}
	// Face links are cheap to recreate and would otherwise pile up as orphans.
	if _, err := s.exec(ctx, `DELETE FROM event_faces WHERE event_id = ?`, id); err != nil {
		return Event{}, fmt.Errorf("store: delete event faces: %w", err)
	}
	// A queue row whose event is gone can never be claimed: claiming it would
	// fail on GetEvent and spend a retry on nothing. Dropping it here keeps the
	// "waiting" counter honest instead of leaving work nobody can do.
	if _, err := s.exec(ctx, `DELETE FROM face_scan_tasks WHERE event_id = ?`, id); err != nil {
		return Event{}, fmt.Errorf("store: delete event face scan task: %w", err)
	}
	return e, nil
}

// EventsMissingClips lists events that have no clip yet, newest first. Only
// events older than beforeMS are returned: the recorder needs the covering
// segment to be closed before a stream copy can be cut from it.
func (s *Store) EventsMissingClips(ctx context.Context, beforeMS int64, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.query(ctx, eventColumns+
		` WHERE end_ms < ? AND (clip_path IS NULL OR clip_path = '') ORDER BY start_ms DESC LIMIT ?`,
		beforeMS, limit)
	if err != nil {
		return nil, fmt.Errorf("store: events missing clips: %w", err)
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EventsBefore lists events older than cut, oldest first (for retention).
func (s *Store) EventsBefore(ctx context.Context, cutMS int64, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.query(ctx, eventColumns+` WHERE end_ms < ? ORDER BY end_ms ASC LIMIT ?`, cutMS, limit)
	if err != nil {
		return nil, fmt.Errorf("store: events before: %w", err)
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EventsBeforeTypes lists events of the given types older than cut, oldest
// first (for per-type retention). An empty type list matches every event.
func (s *Store) EventsBeforeTypes(ctx context.Context, types []string, cutMS int64, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 200
	}
	q := eventColumns + ` WHERE end_ms < ?`
	args := []any{cutMS}
	if len(types) > 0 {
		q += ` AND type IN (` + placeholders(len(types)) + `)`
		for _, t := range types {
			args = append(args, t)
		}
	}
	q += ` ORDER BY end_ms ASC LIMIT ?`
	args = append(args, limit)
	rows, err := s.query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: events before types: %w", err)
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, 2*n)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}

// EventStats summarises stored events.
type EventStats struct {
	Count   int64 `json:"count"`
	Unread  int64 `json:"unread"`
	Persons int64 `json:"persons"`
	Oldest  int64 `json:"oldest_ms"`
	Newest  int64 `json:"newest_ms"`
}

// EventUsage aggregates the events table.
func (s *Store) EventUsage(ctx context.Context) (EventStats, error) {
	var st EventStats
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN handled = 0 THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(has_person), 0),
		       COALESCE(MIN(start_ms), 0),
		       COALESCE(MAX(end_ms), 0)
		FROM events`).Scan(&st.Count, &st.Unread, &st.Persons, &st.Oldest, &st.Newest)
	if err != nil {
		return EventStats{}, fmt.Errorf("store: event usage: %w", err)
	}
	return st, nil
}

const eventColumns = `SELECT id, lens_id, type, level, start_ms, end_ms, score, has_person,
	zones, clip_path, thumb_path, detections, handled, handled_at, created_at, face_status, face_scan_ms FROM events`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanEvent(row rowScanner) (Event, error) {
	var e Event
	var hasPerson, handled int
	err := row.Scan(&e.ID, &e.LensID, &e.Type, &e.Level, &e.StartMS, &e.EndMS, &e.Score, &hasPerson,
		&e.Zones, &e.ClipPath, &e.ThumbPath, &e.Detections, &handled, &e.HandledAt, &e.CreatedAt, &e.FaceStatus,
		&e.FaceScanMS)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("store: scan event: %w", err)
	}
	e.HasPerson = hasPerson != 0
	e.Handled = handled != 0
	return e, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
