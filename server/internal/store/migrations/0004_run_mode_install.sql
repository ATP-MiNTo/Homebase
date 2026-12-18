-- A third run mode, "install": the desktop program run with --install-update. SQLite cannot change
-- a CHECK, so the table is rebuilt. Nothing references runs. Rows, ids and indexes are kept.
CREATE TABLE runs_new (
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
    exit_code       INTEGER,
    mode            TEXT NOT NULL DEFAULT 'source' CHECK (mode IN ('source', 'desktop', 'install'))
) STRICT;

INSERT INTO runs_new (id, app_folder, pid, pgid_or_job, proc_start_time, port, commit_sha, update_outcome,
                      started_at, ready_at, ended_at, exit_code, mode)
SELECT id, app_folder, pid, pgid_or_job, proc_start_time, port, commit_sha, update_outcome,
       started_at, ready_at, ended_at, exit_code, mode
FROM runs;

-- Keep the id counter, which may be above the largest id left after trimming.
DELETE FROM sqlite_sequence WHERE name = 'runs_new';
INSERT INTO sqlite_sequence (name, seq) SELECT 'runs_new', seq FROM sqlite_sequence WHERE name = 'runs';

DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;

CREATE INDEX runs_app_started ON runs (app_folder, started_at DESC);
CREATE INDEX runs_ended ON runs (ended_at);
