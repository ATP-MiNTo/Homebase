package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// KeepRuns is how many runs are kept per app.
const KeepRuns = 50

// Run is one start of an app.
type Run struct {
	ID            int64
	Folder        string
	PID           int
	Group         int64 // process group (Unix) or job handle tag (Windows)
	ProcStartTime int64 // OS process start time, to tell a reused pid apart
	Port          int
	Commit        string
	UpdateOutcome string
	Mode          string // "source", "desktop" or "install"; "" is stored as source
	StartedAt     time.Time
	ReadyAt       time.Time // zero until ready
	EndedAt       time.Time // zero while running
	ExitCode      *int
}

// InsertRun stores a new run and trims the app's runs to the newest KeepRuns, in one transaction.
func (s *Store) InsertRun(ctx context.Context, r Run) (int64, error) {
	var id int64
	mode := r.Mode
	if mode == "" {
		mode = "source"
	}
	err := s.Write(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `INSERT INTO runs (app_folder, pid, pgid_or_job, proc_start_time, port, commit_sha,
			update_outcome, mode, started_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			r.Folder, r.PID, r.Group, r.ProcStartTime, r.Port, r.Commit, r.UpdateOutcome, mode, unix(r.StartedAt)).Scan(&id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM runs WHERE app_folder = ? AND id NOT IN
			(SELECT id FROM runs WHERE app_folder = ? ORDER BY started_at DESC, id DESC LIMIT ?)`,
			r.Folder, r.Folder, KeepRuns)
		return err
	})
	return id, err
}

// MarkReady records when a run became ready.
func (s *Store) MarkReady(ctx context.Context, id int64, at time.Time) error {
	return s.exec1(ctx, `UPDATE runs SET ready_at = ? WHERE id = ?`, unix(at), id)
}

// EndRun records the end of a run. A nil code means the exit code is unknown.
func (s *Store) EndRun(ctx context.Context, id int64, at time.Time, code *int) error {
	return s.exec1(ctx, `UPDATE runs SET ended_at = ?, exit_code = ? WHERE id = ? AND ended_at IS NULL`, unix(at), code, id)
}

// EndRuns closes several runs with an unknown exit code in one statement.
func (s *Store) EndRuns(ctx context.Context, ids []int64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, unix(at))
	for _, id := range ids {
		args = append(args, id)
	}
	// Only placeholders are joined into the statement; the ids are bound arguments.
	q := `UPDATE runs SET ended_at = ? WHERE ended_at IS NULL AND id IN (?` + strings.Repeat(",?", len(ids)-1) + `)` //nolint:gosec // placeholders only
	_, err := s.w.ExecContext(ctx, q, args...)
	return err
}

const runColumns = `id, app_folder, pid, pgid_or_job, proc_start_time, port, commit_sha, update_outcome,
	mode, started_at, ready_at, ended_at, exit_code`

// ListRuns returns the runs of folder, newest first.
func (s *Store) ListRuns(ctx context.Context, folder string) ([]Run, error) {
	return s.queryRuns(ctx, `SELECT `+runColumns+` FROM runs WHERE app_folder = ? ORDER BY started_at DESC, id DESC LIMIT ?`,
		folder, KeepRuns)
}

// OpenRuns returns every run without an end time, for the orphan scan.
func (s *Store) OpenRuns(ctx context.Context) ([]Run, error) {
	return s.queryRuns(ctx, `SELECT `+runColumns+` FROM runs WHERE ended_at IS NULL ORDER BY id`)
}

// LatestRuns returns the newest run of every app in one query.
func (s *Store) LatestRuns(ctx context.Context) (map[string]Run, error) {
	runs, err := s.queryRuns(ctx, `SELECT `+runColumns+` FROM runs WHERE id IN
		(SELECT MAX(id) FROM runs GROUP BY app_folder)`)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Run, len(runs))
	for _, r := range runs {
		out[r.Folder] = r
	}
	return out, nil
}

func (s *Store) queryRuns(ctx context.Context, q string, args ...any) ([]Run, error) {
	rows, err := s.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Run
	for rows.Next() {
		var (
			r            Run
			started      int64
			ready, ended sql.NullInt64
			code         sql.NullInt64
		)
		if err := rows.Scan(&r.ID, &r.Folder, &r.PID, &r.Group, &r.ProcStartTime, &r.Port, &r.Commit, &r.UpdateOutcome,
			&r.Mode, &started, &ready, &ended, &code); err != nil {
			return nil, err
		}
		r.StartedAt = fromUnix(started)
		if ready.Valid {
			r.ReadyAt = fromUnix(ready.Int64)
		}
		if ended.Valid {
			r.EndedAt = fromUnix(ended.Int64)
		}
		if code.Valid {
			c := int(code.Int64)
			r.ExitCode = &c
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
