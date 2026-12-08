CREATE TABLE notifications (
    id           TEXT PRIMARY KEY,
    from_app     TEXT NOT NULL,
    to_app       TEXT NOT NULL,
    type         TEXT NOT NULL,
    priority     TEXT NOT NULL,
    envelope     TEXT NOT NULL,
    status       TEXT NOT NULL CHECK (status IN ('queued', 'delivered')),
    attempts     INTEGER NOT NULL DEFAULT 0,
    last_error   TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    delivered_at INTEGER
) STRICT;

CREATE INDEX notifications_inbox ON notifications (to_app, status, created_at);
CREATE INDEX notifications_status ON notifications (status, created_at);
