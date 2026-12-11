-- kanjia schema (idempotent; applied on every start)

CREATE TABLE IF NOT EXISTS schema_version (
    v INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS users (
    id                   TEXT PRIMARY KEY,
    username             TEXT NOT NULL UNIQUE,
    password_hash        TEXT NOT NULL,
    must_change_password INTEGER NOT NULL DEFAULT 0,
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS tokens (
    id           TEXT PRIMARY KEY,
    kind         TEXT NOT NULL,              -- session | share | rtsp
    subject      TEXT NOT NULL,              -- username or share id
    hash         BLOB NOT NULL UNIQUE,       -- sha256 of the bearer secret
    label        TEXT NOT NULL DEFAULT '',
    expires_ms   INTEGER NOT NULL DEFAULT 0, -- 0 = never
    last_used_ms INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tokens_kind_subject ON tokens(kind, subject);

CREATE TABLE IF NOT EXISTS apikeys (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    prefix       TEXT NOT NULL,
    hash         BLOB NOT NULL,
    scopes       TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    last_used_ms INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS boards (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    token_hash  BLOB NOT NULL UNIQUE,
    layout      TEXT NOT NULL DEFAULT 'grid',   -- grid | wall
    lenses_json TEXT NOT NULL DEFAULT '[]',
    show_events INTEGER NOT NULL DEFAULT 1,
    expires_ms  INTEGER NOT NULL DEFAULT 0,     -- 0 = never
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  INTEGER NOT NULL,
    last_seen_ms INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS audit (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    ts_ms   INTEGER NOT NULL,
    actor   TEXT NOT NULL,
    action  TEXT NOT NULL,
    detail  TEXT NOT NULL DEFAULT '',
    ip      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_audit_ts ON audit(ts_ms);

CREATE TABLE IF NOT EXISTS cameras (
    id            TEXT PRIMARY KEY,
    name          TEXT NOT NULL,
    model         TEXT NOT NULL DEFAULT '',
    did           TEXT NOT NULL DEFAULT '',
    source        TEXT NOT NULL DEFAULT 'auto',   -- auto | miotlib | miss | onvif
    transport     TEXT NOT NULL DEFAULT 'auto',   -- auto | lan | wan
    low_bandwidth INTEGER NOT NULL DEFAULT 0,     -- 1: cap transcodes at 480p/15fps
    audio         INTEGER NOT NULL DEFAULT -1,    -- -1 unknown, 0 no sound, 1 has sound
    host          TEXT NOT NULL DEFAULT '',
    channels      INTEGER NOT NULL DEFAULT 1,
    enabled       INTEGER NOT NULL DEFAULT 1,
    settings_json TEXT NOT NULL DEFAULT '{}',
    zones_json    TEXT NOT NULL DEFAULT '[]',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS lenses (
    id            TEXT PRIMARY KEY,               -- <camera>#<channel>[-sd]
    camera_id     TEXT NOT NULL,
    channel       INTEGER NOT NULL DEFAULT 1,
    role          TEXT NOT NULL DEFAULT 'main',   -- main | sub
    name          TEXT NOT NULL DEFAULT '',
    quality       INTEGER NOT NULL DEFAULT 3,     -- MIoT quality: 1 low, 2 default, 3 high
    record        INTEGER NOT NULL DEFAULT 1,
    detect        INTEGER NOT NULL DEFAULT 1,
    enabled       INTEGER NOT NULL DEFAULT 1,
    settings_json TEXT NOT NULL DEFAULT '{}',
    FOREIGN KEY (camera_id) REFERENCES cameras(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_lenses_camera ON lenses(camera_id);

CREATE TABLE IF NOT EXISTS segments (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    lens_id    TEXT NOT NULL,
    path       TEXT NOT NULL,
    start_ms   INTEGER NOT NULL,
    end_ms     INTEGER NOT NULL,
    keyframes  TEXT NOT NULL DEFAULT '[]',        -- JSON array of ms offsets
    bytes      INTEGER NOT NULL DEFAULT 0,
    codec      TEXT NOT NULL DEFAULT '',          -- h265 | h264
    width      INTEGER NOT NULL DEFAULT 0,
    height     INTEGER NOT NULL DEFAULT 0,
    closed     INTEGER NOT NULL DEFAULT 0,        -- 1 = closed cleanly
    error      TEXT NOT NULL DEFAULT '',          -- flush / close failure, as reported at the time
    created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_segments_path ON segments(path);
CREATE INDEX IF NOT EXISTS idx_segments_lens_start ON segments(lens_id, start_ms);

CREATE TABLE IF NOT EXISTS events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    lens_id     TEXT NOT NULL,
    type        TEXT NOT NULL,                    -- motion | person | vehicle | pet | sound
    level       INTEGER NOT NULL DEFAULT 0,
    start_ms    INTEGER NOT NULL,
    end_ms      INTEGER NOT NULL,
    score       REAL NOT NULL DEFAULT 0,
    has_person  INTEGER NOT NULL DEFAULT 0,
    zones       TEXT NOT NULL DEFAULT '',         -- comma separated zone names
    clip_path   TEXT NOT NULL DEFAULT '',
    thumb_path  TEXT NOT NULL DEFAULT '',
    detections  TEXT NOT NULL DEFAULT '',         -- JSON
    face_status TEXT NOT NULL DEFAULT '',         -- named | unknown | small | night | no_face | rejected:<why>
    face_scan_ms INTEGER NOT NULL DEFAULT 0,      -- last native backfill pass, 0 = never
    handled     INTEGER NOT NULL DEFAULT 0,
    handled_at  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_events_lens_start ON events(lens_id, start_ms);
CREATE INDEX IF NOT EXISTS idx_events_type_handled ON events(type, handled);
CREATE INDEX IF NOT EXISTS idx_events_person_start ON events(has_person, start_ms);

CREATE TABLE IF NOT EXISTS snapshots (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    lens_id    TEXT NOT NULL,
    event_id   INTEGER NOT NULL DEFAULT 0,
    path       TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_snapshots_lens ON snapshots(lens_id, created_at);

CREATE TABLE IF NOT EXISTS persons (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    note       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_persons_name ON persons(name);

CREATE TABLE IF NOT EXISTS faces (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    person_id  INTEGER NOT NULL,
    vec        BLOB NOT NULL,
    thumb_path TEXT NOT NULL DEFAULT '',
    source     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    model_fp   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_faces_person ON faces(person_id);

CREATE TABLE IF NOT EXISTS event_faces (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id   INTEGER NOT NULL,
    person_id  INTEGER NOT NULL DEFAULT 0,
    name       TEXT NOT NULL DEFAULT '',
    score      REAL NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_event_faces_event ON event_faces(event_id);
CREATE INDEX IF NOT EXISTS idx_event_faces_person ON event_faces(person_id);

CREATE TABLE IF NOT EXISTS schedules (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    days       INTEGER NOT NULL DEFAULT 127,
    start_min  INTEGER NOT NULL DEFAULT 0,
    end_min    INTEGER NOT NULL DEFAULT 1439,
    lens_id    TEXT NOT NULL DEFAULT '',
    motion     INTEGER NOT NULL DEFAULT 1,
    ai         INTEGER NOT NULL DEFAULT 1,
    notify     INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS face_candidates (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id   INTEGER NOT NULL DEFAULT 0,
    lens_id    TEXT NOT NULL DEFAULT '',
    thumb_path TEXT NOT NULL DEFAULT '',
    vec        BLOB NOT NULL,
    vec_hash   TEXT NOT NULL DEFAULT '',
    score      REAL NOT NULL DEFAULT 0,
    person_id  INTEGER NOT NULL DEFAULT 0,
    name       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_face_candidates_created ON face_candidates(created_at DESC);
-- One crop per (event, file): a long event is recognised again every time the
-- detector fires, and without this the picker filled up with the same face
-- copied six times. The delete runs first because the unique index cannot be
-- created over rows that already collide; it is a no-op once they are gone.
DELETE FROM face_candidates
 WHERE id NOT IN (SELECT MIN(id) FROM face_candidates GROUP BY event_id, thumb_path);
CREATE UNIQUE INDEX IF NOT EXISTS idx_face_candidates_event_thumb ON face_candidates(event_id, thumb_path);
-- The business identity of a sighting, not its file name. A backfill retry
-- writes a new crop with a new generation suffix, so (event_id, thumb_path)
-- cannot stop it from storing the same face twice; the vector of the same
-- frame is byte-identical, so (event_id, vec_hash) can. The index is created
-- in migrate() rather than here: an upgraded database gets the column by
-- ALTER after this script runs, and a statement that names a missing column
-- would abort the whole schema pass.

-- Operational alerts. One open row per (kind, subject): the checker refreshes
-- last_ms and count instead of inserting a row every tick, so the list stays
-- readable and the notifier only pages when a row is created.
CREATE TABLE IF NOT EXISTS alerts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    kind        TEXT NOT NULL,
    subject     TEXT NOT NULL DEFAULT '',
    detail      TEXT NOT NULL DEFAULT '',
    first_ms    INTEGER NOT NULL,
    last_ms     INTEGER NOT NULL,
    count       INTEGER NOT NULL DEFAULT 1,
    ack_ms      INTEGER NOT NULL DEFAULT 0,
    resolved_ms INTEGER NOT NULL DEFAULT 0,
    -- Why the row closed. Empty for the ordinary "the condition went away"
    -- paths; "subject_deleted" when the camera (and its lenses) were removed,
    -- which is not a recovery and must not read like one.
    resolved_note TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_alerts_open ON alerts(kind, subject) WHERE resolved_ms = 0;
CREATE INDEX IF NOT EXISTS idx_alerts_last ON alerts(last_ms DESC);

CREATE TABLE IF NOT EXISTS face_labels (
    candidate_id INTEGER PRIMARY KEY,
    person_id    INTEGER NOT NULL,
    ts_ms        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_face_labels_person ON face_labels(person_id);

-- Which model file produced a set of vectors. The model *name* only says how
-- wide the vector is; two different files under the same name live in different
-- embedding spaces and must never be compared. One row per name, written when
-- the engine loads and re-read when the recognizer content changes.
--   state: ok (current file) | changed (a different file is loaded now) |
--          unknown (the file could not be hashed)
CREATE TABLE IF NOT EXISTS face_model_state (
    name       TEXT PRIMARY KEY,
    fp         TEXT NOT NULL DEFAULT '',
    dim        INTEGER NOT NULL DEFAULT 0,
    state      TEXT NOT NULL DEFAULT 'unknown',
    updated_ms INTEGER NOT NULL DEFAULT 0,
    note       TEXT NOT NULL DEFAULT ''
);

-- Which volume the recordings were written to. Device numbers renumber across a
-- reboot, so the source path and the filesystem type are what is compared; the
-- row exists so the baseline outlives the process. Without it, the first segment
-- open after a reboot adopts whatever disk happens to be mounted.
CREATE TABLE IF NOT EXISTS storage_identity (
    root       TEXT PRIMARY KEY,
    source     TEXT NOT NULL DEFAULT '',
    fstype     TEXT NOT NULL DEFAULT '',
    mount_point TEXT NOT NULL DEFAULT '',
    major      INTEGER NOT NULL DEFAULT 0,
    minor      INTEGER NOT NULL DEFAULT 0,
    updated_ms INTEGER NOT NULL DEFAULT 0,
    note       TEXT NOT NULL DEFAULT ''
);

-- Face backfill queue. The old pass kept its progress in events.face_scan_ms,
-- which was written *before* the work: one failed ffmpeg seek and the event was
-- skipped forever. Here a claim and a verdict are separate rows of state, so a
-- transient failure is retried and a dead recording stops being retried.
--   state: pending (waiting or retrying) | running (claimed) | done | failed
--   attempts counts claims, so it is also the retry counter.
--   model remembers which recognizer produced the verdict; a different model
--   queues the window again, an empty one (pre-upgrade rows) never does.
CREATE TABLE IF NOT EXISTS face_scan_tasks (
    event_id    INTEGER PRIMARY KEY,
    lens_id     TEXT NOT NULL DEFAULT '',
    start_ms    INTEGER NOT NULL DEFAULT 0,
    state       TEXT NOT NULL DEFAULT 'pending',
    attempts    INTEGER NOT NULL DEFAULT 0,
    next_try_ms INTEGER NOT NULL DEFAULT 0,
    claimed_ms  INTEGER NOT NULL DEFAULT 0,
    claim_by    TEXT NOT NULL DEFAULT '',
    -- claim_token is regenerated on every claim and checked on every write, so
    -- an executor whose lease expired cannot overwrite the pass that replaced it.
    claim_token TEXT NOT NULL DEFAULT '',
    model       TEXT NOT NULL DEFAULT '',
    -- last_reason is one of the store.Reason* codes; last_error keeps the detail.
    last_reason TEXT NOT NULL DEFAULT '',
    last_error  TEXT NOT NULL DEFAULT '',
    frames      INTEGER NOT NULL DEFAULT 0,
    faces       INTEGER NOT NULL DEFAULT 0,
    stored      INTEGER NOT NULL DEFAULT 0,
    finished_ms INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL DEFAULT 0
);
-- One index serves both hot queries: the claim (state equality, then ordered by
-- readiness) and the worker's MIN(next_try_ms). It is a plain composite index
-- rather than a partial one on purpose: SQLite did not choose a partial index for
-- these queries even with the state written as a literal, and the plan fell back
-- to "search by state, sort everything with a temp B-tree" (14.6 ms per claim at
-- 100k rows). A composite index satisfies the equality, the range and the ORDER
-- BY from one structure.
CREATE INDEX IF NOT EXISTS idx_face_scan_tasks_state_due ON face_scan_tasks(state, next_try_ms, event_id);
