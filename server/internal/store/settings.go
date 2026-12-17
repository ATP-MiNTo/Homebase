package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// Setting keys.
const (
	SettingAppsDir = "apps_dir"
	// SettingNotifyWindow is how many minutes a notification counts as new (package notices).
	SettingNotifyWindow = "notify_window_minutes"
	// SettingNotificationsSeen is when the owner last opened Notifications, in Unix seconds.
	SettingNotificationsSeen = "notifications_seen_at"
)

// GetSetting decodes the JSON value of key into dst. It returns ErrNotFound when the key is unset.
func (s *Store) GetSetting(ctx context.Context, key string, dst any) error {
	var raw string
	err := s.r.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), dst)
}

// PutSetting stores v as the JSON value of key.
func (s *Store) PutSetting(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.w.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		key, string(raw))
	return err
}
