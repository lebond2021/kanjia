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
    closed     INTEGER NOT NULL DEFAULT 0,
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
    created_at INTEGER NOT NULL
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
    resolved_ms INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_alerts_open ON alerts(kind, subject) WHERE resolved_ms = 0;
CREATE INDEX IF NOT EXISTS idx_alerts_last ON alerts(last_ms DESC);

CREATE TABLE IF NOT EXISTS face_labels (
    candidate_id INTEGER PRIMARY KEY,
    person_id    INTEGER NOT NULL,
    ts_ms        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_face_labels_person ON face_labels(person_id);
