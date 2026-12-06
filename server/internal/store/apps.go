package store

import (
	"context"
	"database/sql"
	"time"
)

// App is the stored state of one app folder. The folder name is the key, so an approval stays
// with the folder it was given for.
type App struct {
	Folder              string
	ID                  string
	ApprovedFingerprint string
	ApprovedAt          time.Time
	LastGoodCommit      string
	RollbackCommit      string
	FirstSeenAt         time.Time
}

// LoadApps returns every stored app, keyed by folder, in one query.
func (s *Store) LoadApps(ctx context.Context) (map[string]App, error) {
	rows, err := s.r.QueryContext(ctx, `SELECT folder, id, approved_fingerprint, approved_at, last_good_commit,
		rollback_commit, first_seen_at FROM apps`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]App{}
	for rows.Next() {
		var (
			a        App
			approved sql.NullInt64
			first    int64
		)
		if err := rows.Scan(&a.Folder, &a.ID, &a.ApprovedFingerprint, &approved, &a.LastGoodCommit, &a.RollbackCommit, &first); err != nil {
			return nil, err
		}
		if approved.Valid {
			a.ApprovedAt = fromUnix(approved.Int64)
		}
		a.FirstSeenAt = fromUnix(first)
		out[a.Folder] = a
	}
	return out, rows.Err()
}

// SeenApp is a folder found by discovery and the id of its manifest ("" when it has none).
type SeenApp struct {
	Folder string
	ID     string
}

// RecordSeen inserts the new folders and updates the ids of known ones, in one transaction.
func (s *Store) RecordSeen(ctx context.Context, seen []SeenApp) error {
	if len(seen) == 0 {
		return nil
	}
	now := unix(s.clock())
	return s.Write(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO apps (folder, id, first_seen_at) VALUES (?, ?, ?)
			ON CONFLICT (folder) DO UPDATE SET id = excluded.id WHERE apps.id <> excluded.id`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for _, a := range seen {
			if _, err := stmt.ExecContext(ctx, a.Folder, a.ID, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// Approve stores the approved fingerprint of folder.
func (s *Store) Approve(ctx context.Context, folder, fingerprint string) error {
	return s.exec1(ctx, `UPDATE apps SET approved_fingerprint = ?, approved_at = ? WHERE folder = ?`,
		fingerprint, unix(s.clock()), folder)
}

// ForgetApproval clears the approval of folder.
func (s *Store) ForgetApproval(ctx context.Context, folder string) error {
	return s.exec1(ctx, `UPDATE apps SET approved_fingerprint = '', approved_at = NULL WHERE folder = ?`, folder)
}

// SetLastGood records the commit of the last run that became ready.
func (s *Store) SetLastGood(ctx context.Context, folder, commit string) error {
	return s.exec1(ctx, `UPDATE apps SET last_good_commit = ? WHERE folder = ?`, commit, folder)
}

// SetRollback records the commit checked out by a rollback start, or clears it with "".
func (s *Store) SetRollback(ctx context.Context, folder, commit string) error {
	return s.exec1(ctx, `UPDATE apps SET rollback_commit = ? WHERE folder = ?`, commit, folder)
}

func (s *Store) exec1(ctx context.Context, q string, args ...any) error {
	res, err := s.w.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
