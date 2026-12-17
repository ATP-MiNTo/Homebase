package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Limits of the notifications table, kept in the insert transaction.
const (
	KeepDelivered = 1000
	QueuedMaxAge  = 7 * 24 * time.Hour
)

// Notification is one stored message with its delivery state.
type Notification struct {
	ID          string
	From, To    string
	Type        string
	Priority    string
	Title       string // read from the envelope
	Envelope    []byte // the JSON a receiver gets
	Status      string // queued or delivered
	Attempts    int
	LastError   string
	CreatedAt   time.Time
	DeliveredAt time.Time // zero until delivered
}

// NewNotification is a message to store as queued.
type NewNotification struct {
	ID, From, To, Type, Priority string
	Envelope                     []byte
}

// InsertNotifications stores the batch as queued and trims the table, in one transaction: delivered
// rows beyond the newest KeepDelivered and queued rows older than QueuedMaxAge go. A receiver that
// already has maxQueued messages gets none of the batch's messages for it; it is returned in
// full. One query counts the queued messages of every receiver in the batch.
func (s *Store) InsertNotifications(ctx context.Context, batch []NewNotification, maxQueued int) (full []string, err error) {
	if len(batch) == 0 {
		return nil, nil
	}
	now := s.clock()
	err = s.Write(ctx, func(tx *sql.Tx) error {
		full = nil
		counts, err := queuedCounts(ctx, tx, batch)
		if err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO notifications (id, from_app, to_app, type, priority, envelope, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, 'queued', ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		skipped := map[string]bool{}
		for _, n := range batch {
			if counts[n.To] >= maxQueued {
				if !skipped[n.To] {
					skipped[n.To] = true
					full = append(full, n.To)
				}
				continue
			}
			if _, err := stmt.ExecContext(ctx, n.ID, n.From, n.To, n.Type, n.Priority, string(n.Envelope), unix(now)); err != nil {
				return err
			}
			counts[n.To]++
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM notifications WHERE status = 'delivered' AND id NOT IN
			(SELECT id FROM notifications WHERE status = 'delivered' ORDER BY created_at DESC, rowid DESC LIMIT ?)`, KeepDelivered); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM notifications WHERE status = 'queued' AND created_at < ?`, unix(now.Add(-QueuedMaxAge)))
		return err
	})
	if err != nil {
		return nil, err
	}
	return full, nil
}

// queuedCounts returns the queued messages per receiver of the batch.
func queuedCounts(ctx context.Context, tx *sql.Tx, batch []NewNotification) (map[string]int, error) {
	counts := map[string]int{}
	var args []any
	for _, n := range batch {
		if _, ok := counts[n.To]; !ok {
			counts[n.To] = 0
			args = append(args, n.To)
		}
	}
	// Only placeholders are joined into the statement; the receivers are bound arguments.
	q := `SELECT to_app, COUNT(*) FROM notifications WHERE status = 'queued' AND to_app IN (?` + strings.Repeat(",?", len(args)-1) + `) GROUP BY to_app` //nolint:gosec // placeholders only
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var to string
		var n int
		if err := rows.Scan(&to, &n); err != nil {
			return nil, err
		}
		counts[to] = n
	}
	return counts, rows.Err()
}

// The delivery log needs the title only, so it leaves out the envelope column (up to ~20 KiB a row).
const (
	logColumns = `id, from_app, to_app, type, priority, COALESCE(json_extract(envelope, '$.title'), ''),
	status, attempts, last_error, created_at, delivered_at`
	notificationColumns = `id, from_app, to_app, type, priority, COALESCE(json_extract(envelope, '$.title'), ''), envelope,
	status, attempts, last_error, created_at, delivered_at`
)

// QueuedFor returns the oldest queued messages addressed to to, in the order they were sent.
func (s *Store) QueuedFor(ctx context.Context, to string, limit int) ([]Notification, error) {
	return s.queryNotifications(ctx, true, `SELECT `+notificationColumns+` FROM notifications
		WHERE to_app = ? AND status = 'queued' ORDER BY created_at, rowid LIMIT ?`, to, limit)
}

// ListNotifications returns the newest messages of every receiver, newest first, without their
// envelopes: the log shows the title.
func (s *Store) ListNotifications(ctx context.Context, limit int) ([]Notification, error) {
	return s.queryNotifications(ctx, false, `SELECT `+logColumns+` FROM notifications ORDER BY created_at DESC, rowid DESC LIMIT ?`, limit)
}

// NotificationTimesSince returns when each notification created at or after since was stored, in
// one query, newest first, at most limit of them. Package notices counts the new ones from it.
func (s *Store) NotificationTimesSince(ctx context.Context, since time.Time, limit int) ([]time.Time, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT created_at FROM notifications WHERE created_at >= ? ORDER BY created_at DESC LIMIT ?`, unix(since), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []time.Time
	for rows.Next() {
		var sec int64
		if err := rows.Scan(&sec); err != nil {
			return nil, err
		}
		out = append(out, fromUnix(sec))
	}
	return out, rows.Err()
}

// MarkDelivered marks the queued messages in ids that are addressed to to as delivered, in one
// statement, and returns the ids it changed. A push by the hub counts as an attempt; a read of
// the inbox does not.
func (s *Store) MarkDelivered(ctx context.Context, to string, ids []string, at time.Time, pushed bool) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(ids)+3)
	args = append(args, unix(at), to)
	add := ""
	if pushed {
		add = ", attempts = attempts + 1"
	}
	for _, id := range ids {
		args = append(args, id)
	}
	q := `UPDATE notifications SET status = 'delivered', delivered_at = ?` + add + //nolint:gosec // placeholders only
		` WHERE status = 'queued' AND to_app = ? AND id IN (?` + strings.Repeat(",?", len(ids)-1) + `) RETURNING id`
	var done []string
	err := s.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			done = append(done, id)
		}
		return rows.Err()
	})
	return done, err
}

// RecordAttempt counts one failed delivery of a queued message and keeps a short reason.
func (s *Store) RecordAttempt(ctx context.Context, id, lastError string) error {
	return s.exec1(ctx, `UPDATE notifications SET attempts = attempts + 1, last_error = ? WHERE id = ? AND status = 'queued'`, lastError, id)
}

func (s *Store) queryNotifications(ctx context.Context, withEnvelope bool, q string, args ...any) ([]Notification, error) {
	rows, err := s.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Notification
	for rows.Next() {
		var (
			n          Notification
			envelope   string
			created    int64
			deliveredA sql.NullInt64
		)
		dest := []any{&n.ID, &n.From, &n.To, &n.Type, &n.Priority, &n.Title}
		if withEnvelope {
			dest = append(dest, &envelope)
		}
		dest = append(dest, &n.Status, &n.Attempts, &n.LastError, &created, &deliveredA)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		if withEnvelope {
			n.Envelope = []byte(envelope)
		}
		n.CreatedAt = fromUnix(created)
		if deliveredA.Valid {
			n.DeliveredAt = fromUnix(deliveredA.Int64)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
