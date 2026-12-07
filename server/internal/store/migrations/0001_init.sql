CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) STRICT;

CREATE TABLE apps (
    folder               TEXT PRIMARY KEY,
    id                   TEXT NOT NULL DEFAULT '',
    approved_fingerprint TEXT NOT NULL DEFAULT '',
    approved_at          INTEGER,
    last_good_commit     TEXT NOT NULL DEFAULT '',
    rollback_commit      TEXT NOT NULL DEFAULT '',
    first_seen_at        INTEGER NOT NULL
) STRICT;

CREATE INDEX apps_id ON apps (id);

CREATE TABLE runs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    app_folder      TEXT NOT NULL REFERENCES apps (folder) ON DELETE CASCADE,
    pid             INTEGER NOT NULL,
    pgid_or_job     INTEGER NOT NULL DEFAULT 0,
    proc_start_time INTEGER NOT NULL DEFAULT 0,
    port            INTEGER NOT NULL,
    commit_sha      TEXT NOT NULL DEFAULT '',
    update_outcome  TEXT NOT NULL DEFAULT 'none',
    started_at      INTEGER NOT NULL,
    ready_at        INTEGER,
    ended_at        INTEGER,
    exit_code       INTEGER
) STRICT;

CREATE INDEX runs_app_started ON runs (app_folder, started_at DESC);
CREATE INDEX runs_ended ON runs (ended_at);

CREATE TABLE sessions (
    id_hash        BLOB PRIMARY KEY,
    created_at     INTEGER NOT NULL,
    last_issued_at INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL
) STRICT;

CREATE INDEX sessions_expires ON sessions (expires_at);

CREATE TABLE oauth_states (
    state_hash  BLOB PRIMARY KEY,
    provider    TEXT NOT NULL CHECK (provider IN ('github')),
    session_key TEXT NOT NULL,
    expires_at  INTEGER NOT NULL
) STRICT;

CREATE INDEX oauth_states_expires ON oauth_states (expires_at);
