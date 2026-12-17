# Settings

Status: Built. PRD: [5.10](../PRD.md#510-settings). Spec: [13](../TECH_SPEC.md#13-api), [14.1](../TECH_SPEC.md#141-screens). Related: [discovery.md](discovery.md), [github.md](github.md).

## Purpose

The Settings drawer changes the apps folder, turns start at login on and off (see
[start-at-login.md](start-at-login.md)), sets how long a notification counts as new for the tray
dot (see [tray.md](tray.md)), holds GitHub setup and sign-in (see
[github.md](github.md)) and signs every browser out.

## Data model

- `settings` table, key `apps_dir`, JSON string. Missing means the `--apps-dir` flag, or
  `~/HomeBase/apps` without it. `scripts/start.mjs` passes `<repo>/Connector` unless the caller
  gives `--apps-dir`, so the default apps folder is the repository's `Connector/`. Only its
  `.gitkeep` is tracked; everything put in it is gitignored. A saved setting always wins.
- API: `PUT /api/settings` takes `Settings {appsDir}`. A bad value answers 400 `invalid_setting`
  with `field: "appsDir"`. `GET /api/settings` returns `SettingsState {appsDir, loginItem}`; the
  login item is read from the system, not stored (see [start-at-login.md](start-at-login.md)), and
  `notifyWindowMinutes` is the notification window.
- `settings` keys `notify_window_minutes` (JSON integer; one of 10, 15, 20, 30, 45, 60, 90, 120,
  default 30 when missing or not one of them) and `notifications_seen_at` (Unix milliseconds, kept
  by `notices`). `PUT /api/settings/notify-window` takes `{minutes}` and answers `{minutes}`; a
  value outside the stops answers 400 `invalid_setting` with `field: "notifyWindowMinutes"`.

## Code map

- [server/internal/settings/settings.go](../../server/internal/settings/settings.go) - `Load`
  (one read at start), `Get`, `Put`, `CleanAppsDir`.
- [server/internal/api/handlers_apps.go](../../server/internal/api/handlers_apps.go) -
  `GetSettings`, `PutSettings`, `PutStartAtLogin`, `PutNotifyWindow`.
- [server/internal/notices/notices.go](../../server/internal/notices/notices.go) - `SetWindow`
  validates, stores and applies the window.
- [web/src/ui/Slider.tsx](../../web/src/ui/Slider.tsx) - the slider over a list of stops.
- [web/src/screens/SettingsDrawer.tsx](../../web/src/screens/SettingsDrawer.tsx) - apps folder
  form, the start at login box, the notification window slider and "Sign out of all browsers".
- [web/src/screens/GitHubSettings.tsx](../../web/src/screens/GitHubSettings.tsx) - GitHub App
  client, sign-in, token and sign-out (flows in [github.md](github.md)).

## Key flows

1. `PUT /api/settings` cleans the path (`~` expanded, must be absolute, must not be a file).
2. When it differs, `registry.SetDir` creates the folder, moves the watcher and rescans; only then
   is `apps_dir` stored. The list updates over SSE.
3. The slider shows the chosen stop while it moves and calls `PUT /api/settings/notify-window`
   only when it is released or a key press ends. The answer updates the settings in the page's
   cache; a failed save shows an error and the slider goes back to the saved value.
4. "Sign out of all browsers" calls `POST /api/sessions/revoke-all`.

## Outside calls

None.

## Rules and invariants

- Settings are read once at start and kept in memory. The login item is the exception: each
  `GET /api/settings` reads it once, because the system owns it.
- The notification window is read once at start by `notices` and kept in memory; a change is
  stored first and applied only when the store accepted it.
- A folder that cannot be created or watched leaves the old folder in place.

## Tests

- [server/internal/settings/settings_test.go](../../server/internal/settings/settings_test.go)
- [server/internal/api/apps_test.go](../../server/internal/api/apps_test.go)
- [server/internal/notices/notices_test.go](../../server/internal/notices/notices_test.go) - the
  allowed windows and the defaults.
- [web/src/ui/Slider.test.tsx](../../web/src/ui/Slider.test.tsx) and
  [web/src/screens/NotifyWindow.test.tsx](../../web/src/screens/NotifyWindow.test.tsx) - commit on
  release, saving through the API, the error path.
- [web/src/screens/StartAtLogin.test.tsx](../../web/src/screens/StartAtLogin.test.tsx) - the
  start at login box.
- [web/src/screens/GitHub.test.tsx](../../web/src/screens/GitHub.test.tsx) - the GitHub section.
