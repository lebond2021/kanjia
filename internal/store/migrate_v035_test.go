package store

import (
	"context"
	"database/sql"
	_ "embed"
	"path/filepath"
	"strings"
	"testing"
)

// schemaV0351 is the schema of the last published release (v0.35.1, f9911af),
// captured verbatim from that commit. The upgrade path has to be tested against
// a database that was really created by it — dropping the new table from a
// current database and reopening is not the same thing, because the old file has
// no face_scan_tasks table at all, no claim_token/last_reason columns, no
// face_candidates.quality and no faces.model.
//
//go:embed testdata/schema-v0.35.1.sql
var schemaV0351 string

// openRaw opens a plain handle on path, used to build a v0.35.1 database before
// the store ever touches it.
func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// buildV0351 writes a database that looks exactly like one left behind by
// v0.35.1: the old schema plus the rows a real installation would have.
func buildV0351(t *testing.T, path string) {
	t.Helper()
	db := openRaw(t, path)
	if _, err := db.Exec(schemaV0351); err != nil {
		t.Fatalf("apply v0.35.1 schema: %v", err)
	}
	const now = int64(1700000000000)
	stmts := []struct {
		q    string
		args []any
	}{
		// A camera with two lenses, so the queue rows carry real lens ids.
		{`INSERT INTO cameras (id, name, created_at, updated_at) VALUES ('cam1', '前门', ?, ?)`, []any{now, now}},
		{`INSERT INTO lenses (id, camera_id, channel) VALUES ('cam1#1', 'cam1', 1)`, nil},
		// The person library and its manual label: the two things an upgrade must
		// never lose.
		{`INSERT INTO persons (id, name, created_at, updated_at) VALUES (7, '老王', ?, ?)`, []any{now, now}},
		{`INSERT INTO faces (person_id, vec, thumb_path, source, created_at) VALUES (7, ?, 'faces/p7-0.jpg', 'enroll', ?)`,
			[]any{make([]byte, 512), now}},
		// Events covering every combination the queue initialisation has to tell
		// apart.
		// 1: marked by the old backfill but never given a verdict — the exact state
		//    the old "one chance per event" bug left behind. Must be re-queued.
		{`INSERT INTO events (id, lens_id, type, start_ms, end_ms, face_scan_ms, face_status, created_at)
		  VALUES (1, 'cam1#1', 'person', ?, ?, ?, '', ?)`, []any{now - 4000, now - 3000, now - 2000, now}},
		// 2: concluded by the old pass. Must not be re-scanned.
		{`INSERT INTO events (id, lens_id, type, start_ms, end_ms, face_scan_ms, face_status, created_at)
		  VALUES (2, 'cam1#1', 'person', ?, ?, ?, 'no_face', ?)`, []any{now - 9000, now - 8000, now - 7000, now}},
		// 3: never touched at all.
		{`INSERT INTO events (id, lens_id, type, start_ms, end_ms, created_at)
		  VALUES (3, 'cam1#1', 'person', ?, ?, ?)`, []any{now - 14000, now - 13000, now}},
		// 4: has a stored candidate (quality backfilled to 0 by the migration, so
		//    it is not mistaken for a concluded pass).
		{`INSERT INTO events (id, lens_id, type, start_ms, end_ms, created_at)
		  VALUES (4, 'cam1#1', 'person', ?, ?, ?)`, []any{now - 19000, now - 18000, now}},
		// 5: not a person event, so the queue must ignore it.
		{`INSERT INTO events (id, lens_id, type, start_ms, end_ms, created_at)
		  VALUES (5, 'cam1#1', 'vehicle', ?, ?, ?)`, []any{now - 24000, now - 23000, now}},
		{`INSERT INTO face_candidates (id, event_id, lens_id, thumb_path, vec, score, person_id, name, created_at)
		  VALUES (11, 4, 'cam1#1', 'faces/e4-0.jpg', ?, 0.91, 7, '老王', ?)`, []any{make([]byte, 512), now}},
		// The manual label on that candidate.
		{`INSERT INTO face_labels (candidate_id, person_id, ts_ms) VALUES (11, 7, ?)`, []any{now}},
		// A recording segment, so the migration is exercised on a non-empty index.
		{`INSERT INTO segments (lens_id, path, start_ms, end_ms, bytes, closed, created_at)
		  VALUES ('cam1#1', 'rec/2026/12/09/1.mp4', ?, ?, 1024, 1, ?)`, []any{now - 60000, now, now}},
	}
	for i, s := range stmts {
		if _, err := db.Exec(s.q, s.args...); err != nil {
			t.Fatalf("seed statement %d: %v", i, err)
		}
	}
}

// TestUpgradeFromV0351 opens a real v0.35.1 database with the current code and
// checks that the upgrade is additive, that the queue is seeded from what the old
// pass actually concluded, and that nothing the operator owns is lost.
func TestUpgradeFromV0351(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "kanjia.db")
	buildV0351(t, path)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("open upgraded database: %v", err)
	}
	defer s.Close()

	// The new columns exist. Without them every claim would fail.
	for _, col := range []string{"claim_token", "last_reason"} {
		var name string
		err := s.db.QueryRowContext(ctx,
			`SELECT name FROM pragma_table_info('face_scan_tasks') WHERE name = ?`, col).Scan(&name)
		if err != nil {
			t.Fatalf("face_scan_tasks.%s missing after upgrade: %v", col, err)
		}
	}

	// The claim query must already be able to use the new index.
	plan := explain(t, s, `SELECT MIN(next_try_ms) FROM face_scan_tasks WHERE state = 'pending'`)
	if !strings.Contains(plan, "idx_face_scan_tasks_state_due") {
		t.Errorf("claim index missing after upgrade, plan:\n%s", plan)
	}

	// Nothing the operator owns may move during an upgrade.
	var persons, faces, labels, candidates int
	for q, dst := range map[string]*int{
		`SELECT COUNT(*) FROM persons`:         &persons,
		`SELECT COUNT(*) FROM faces`:           &faces,
		`SELECT COUNT(*) FROM face_labels`:     &labels,
		`SELECT COUNT(*) FROM face_candidates`: &candidates,
	} {
		if err := s.db.QueryRowContext(ctx, q).Scan(dst); err != nil {
			t.Fatalf("count %q: %v", q, err)
		}
	}
	if persons != 1 || faces != 1 || labels != 1 || candidates != 1 {
		t.Fatalf("upgrade changed existing data: persons=%d faces=%d labels=%d candidates=%d",
			persons, faces, labels, candidates)
	}
	// The 128-d vector written before the model column existed is backfilled, so
	// it stays matchable instead of becoming invisible to every recognizer.
	var model string
	if err := s.db.QueryRowContext(ctx, `SELECT model FROM faces WHERE person_id = 7`).Scan(&model); err != nil {
		t.Fatalf("read face model: %v", err)
	}
	if model != "sface-128" {
		t.Errorf("old face model = %q, want sface-128", model)
	}
	// A v0.35.1 candidate has no quality; the migration must give it a value that
	// does not pretend the crop was verified.
	var quality float64
	if err := s.db.QueryRowContext(ctx, `SELECT quality FROM face_candidates WHERE id = 11`).Scan(&quality); err != nil {
		t.Fatalf("read candidate quality: %v", err)
	}
	if quality != 0 {
		t.Errorf("migrated candidate quality = %v, want 0", quality)
	}

	// Seeding the queue from history: event 1 was marked but never concluded and
	// has to be re-queued, event 2 was concluded and must not be, event 3 was
	// never looked at, event 4 has a candidate but no verdict, event 5 is not a
	// person event at all.
	enq, err := s.EnqueueFaceScanTasks(ctx, 0, "arcface-r50", 1700000100000)
	if err != nil {
		t.Fatalf("enqueue after upgrade: %v", err)
	}
	if enq.Inserted != 4 || enq.Pending != 3 || enq.Done != 1 {
		t.Errorf("enqueue after upgrade = %+v, want inserted=4 pending=3 done=1", enq)
	}
	for id, want := range map[int64]string{1: FaceScanPending, 2: FaceScanDone, 3: FaceScanPending, 4: FaceScanPending} {
		var state string
		if err := s.db.QueryRowContext(ctx, `SELECT state FROM face_scan_tasks WHERE event_id = ?`, id).Scan(&state); err != nil {
			t.Fatalf("event %d missing from the queue: %v", id, err)
		}
		if state != want {
			t.Errorf("event %d state = %q, want %q", id, state, want)
		}
	}
	var vehicleRows int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM face_scan_tasks WHERE event_id = 5`).Scan(&vehicleRows); err != nil {
		t.Fatalf("count vehicle rows: %v", err)
	}
	if vehicleRows != 0 {
		t.Errorf("vehicle event was queued (%d rows)", vehicleRows)
	}

	// Integrity after the upgrade.
	var integrity string
	if err := s.db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		t.Fatalf("integrity_check: %v", err)
	}
	if integrity != "ok" {
		t.Errorf("integrity_check = %q", integrity)
	}
}

// TestOldQueriesStillWorkOnAnUpgradedDatabase is the rollback evidence that does
// not require building the old binary: every statement v0.35.1 issues against
// these tables still runs on the upgraded file. The upgrade only adds a table and
// columns, so rolling the binary back needs no schema change at all.
func TestOldQueriesStillWorkOnAnUpgradedDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "kanjia.db")
	buildV0351(t, path)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("open upgraded database: %v", err)
	}
	defer s.Close()

	// The exact shapes v0.35.1 uses: insert an event, mark a scan, read
	// candidates newest-first, list person events for the backfill, read faces.
	old := []string{
		`INSERT INTO events (lens_id, type, start_ms, end_ms, created_at) VALUES ('cam1#1', 'person', 1700000200000, 1700000201000, 1700000200000)`,
		`UPDATE events SET face_scan_ms = 1700000202000 WHERE id = 3`,
		`UPDATE events SET face_status = 'no_face' WHERE id = 3`,
		`SELECT id, event_id, lens_id, thumb_path, vec, score, person_id, name, created_at FROM face_candidates ORDER BY created_at DESC LIMIT 50`,
		`SELECT id, lens_id, type, start_ms, end_ms, face_status, face_scan_ms FROM events WHERE type = 'person' ORDER BY start_ms DESC, id DESC LIMIT 160`,
		`SELECT f.person_id, p.name, f.vec FROM faces f JOIN persons p ON p.id = f.person_id`,
		`SELECT candidate_id, person_id FROM face_labels`,
		`DELETE FROM event_faces WHERE event_id = 4`,
	}
	for i, q := range old {
		rows, err := s.db.QueryContext(ctx, q)
		if err != nil {
			t.Fatalf("v0.35.1 statement %d no longer works: %v\n%s", i, err, q)
		}
		for rows.Next() {
		}
		_ = rows.Close()
	}
}
