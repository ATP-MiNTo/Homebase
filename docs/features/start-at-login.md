# Start at login

Status: Built. PRD: [3](../PRD.md#3-non-goals-v1), [5.10](../PRD.md#510-settings). Spec: [4.2](../TECH_SPEC.md#42-binary), [13](../TECH_SPEC.md#13-api). Related: [settings.md](settings.md), [tray.md](tray.md), [app-shell.md](app-shell.md), [quit.md](quit.md).

## Purpose

The Settings drawer has a checkbox, "Start HomeBase when I sign in". Turned on, HomeBase registers
a login item that runs this same binary with `--no-browser`, so signing in shows only the tray
icon; the page opens from the tray or by running the start script again. Turned off, the item is
removed. A login start has no terminal, so HomeBase also writes its log to a file.

The PRD listed start at login as a non-goal, then as later; this is that feature.

Known limits:

- On Windows the binary is a console program, so a console window may flash briefly at sign-in,
  then HomeBase runs in the tray (see Rules and invariants). Ctrl+C in `start.cmd` is unchanged.
- macOS: launchd starts agents with a minimal `PATH` that leaves out Homebrew's folders. The
  LaunchAgent therefore sets `PATH` to the one HomeBase had when the box was ticked, and a login
  start runs with that `PATH`, so `current` stays true. Linux (`.desktop`) and Windows (Run value)
  set no `PATH`: those sessions inherit the user's own.
- macOS runs the LaunchAgent at the next login; turning it on does not start HomeBase now, because
  nothing calls `launchctl`.

## Data model

- No table and no setting. The login item is the only record, so what the page shows is what the
  system will run.
  - macOS: `~/Library/LaunchAgents/io.github.atp-minto.homebase.plist` (0644, folder 0755).
    `Label`, `ProgramArguments`, `EnvironmentVariables` with `PATH`, `RunAtLoad` true, no
    `KeepAlive`.
  - Linux: `$XDG_CONFIG_HOME/autostart/homebase.desktop` (`~/.config` when unset or not absolute).
    `Type=Application`, `Name=HomeBase`, `Exec`, `X-GNOME-Autostart-enabled=true`,
    `NoDisplay=true`.
  - Windows: string value `HomeBase` under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`.
  - Other systems: not supported.
- The command is `autostart.Item {Program, Args, Path}`. `Path` is `os.Getenv("PATH")` read by
  `cmd/homebase` when the item is built, and only the plist uses it. `Program` is `os.Executable()` with symlinks
  resolved. `Args` are `--no-browser`, then `--data-dir <abs>` when the data dir is not
  `~/.homebase`, then `--apps-dir <abs>` when the flag was given (`filepath.Abs` after `~` expansion, so a relative
  path never depends on the working directory at sign-in). Never `--no-tray`, never an e2e
  flag.
- API ([openapi.yaml](../../api/openapi.yaml)): `GET /api/settings` returns `SettingsState
  {appsDir, loginItem}` with `LoginItem {supported, enabled, current}`; `PUT /api/settings` is
  unchanged. `PUT /api/settings/start-at-login` takes `{enabled}` and returns `LoginItem`.
  `current` is true when the stored item equals the item this process would write; it is false
  after the binary or the options moved.
- Errors: 409 `login_item_unsupported`, 500 `login_item_failed` with a fixed message (the cause
  goes to the log, not the response).
- Log file: `<data-dir>/logs/homebase.log`, 0600, the same JSON lines as stdout through the same
  redacting handler.

## Code map

- [server/internal/autostart/item.go](../../server/internal/autostart/item.go) - `Item`,
  `Validate`, `Status`, `Manager` (`Status`, `Enable`, `Disable`). The only package that writes
  login items.
- [server/internal/autostart/render.go](../../server/internal/autostart/render.go) - pure
  renderers: `RenderPlist`, `RenderDesktop` (Desktop Entry quoting), `RenderRunValue` and
  `EscapeWindowsArg`.
- [server/internal/autostart/file.go](../../server/internal/autostart/file.go) - plist and
  desktop file backends (atomic write).
- [server/internal/autostart/registry_windows.go](../../server/internal/autostart/registry_windows.go)
  - the Run value backend. `system_*.go` pick the backend per system.
- [server/cmd/homebase/loginitem.go](../../server/cmd/homebase/loginitem.go) - `loginItem` builds
  the `Item` from the start options.
- [server/cmd/homebase/console.go](../../server/cmd/homebase/console.go) - `hideConsole`;
  `console_windows.go` holds `detachConsole`, `console_other.go` a no-op.
- [server/internal/logging/file.go](../../server/internal/logging/file.go) - `File` (rotation, mode)
  and `Tee`.
- [server/cmd/homebase/run.go](../../server/cmd/homebase/run.go) - opens the log file under the lock
  and builds the manager (not with `--fake`).
- [server/internal/api/handlers_apps.go](../../server/internal/api/handlers_apps.go) -
  `GetSettings`, `PutStartAtLogin`, `LoginItemService` in
  [services.go](../../server/internal/api/services.go).
- [web/src/ui/Checkbox.tsx](../../web/src/ui/Checkbox.tsx), `StartAtLogin` in
  [SettingsDrawer.tsx](../../web/src/screens/SettingsDrawer.tsx), `useSetStartAtLogin` in
  [hooks.ts](../../web/src/api/hooks.ts).

## Key flows

1. The drawer opens: `GET /api/settings` reads the login item once (one stat or one registry
   read) and returns `loginItem`. The box is hidden when `supported` is false.
2. The user ticks the box: `PUT /api/settings/start-at-login {enabled: true}` runs
   `Manager.Enable`, which validates the item, writes the file (temporary file, then rename) or
   sets the value, and answers with the new `LoginItem`. Unticking runs `Disable`, which also
   succeeds when nothing is there.
3. When `enabled` is true and `current` is false the drawer says "HomeBase moved since this was
   turned on. Turn it off and on again to update it."
4. At sign-in the system runs `homebase --no-browser ...`. `run` takes the lock, opens the log file,
   starts the tray. A second start that finds the lock taken prints the address and exits.
5. `run` opens `logs/homebase.log` after taking the lock, so a second instance never rotates it.
   A file at 5 MB at open, or a line that would pass 5 MB, moves it to `homebase.log.1` over the
   older copy.

## Outside calls

None.

## Rules and invariants

- Only `autostart` writes login items. It makes no outside call and runs no process.
- The renderers are pure. Every string in the plist is XML-escaped; an `Exec` argument is quoted
  and escaped as the Desktop Entry specification says (quoting first, then the string escape of
  the backslash), and `%` is doubled; Windows arguments follow `syscall.EscapeArg`. An item with a
  relative program or a control character in any part is refused before anything is written.
- With `--fake` (e2e) no manager is created, so a test never touches a real login item.
- The log file never gets more than stdout does. `Tee` keeps writing to the file when stdout fails,
  as it does for a Windows process with no console.
- Windows console: `main` calls `detachConsole` first, after the askpass check. It asks kernel32
  `GetConsoleProcessList`; a count of 1 (`hideConsole`) means HomeBase is alone on a console
  Windows made for it (a Run-key start, a double-clicked exe), so it calls `FreeConsole` and the
  window closes. `start.cmd` shares its console with cmd.exe and node, so its count is higher and
  nothing changes. Writes to stdout and stderr may fail afterwards: their errors are ignored and
  `Tee` keeps writing the log file.
- The build is not `-H windowsgui`: such a program is attached to no console, so Ctrl+C in
  `start.cmd` would no longer reach HomeBase; only the tray's Quit or the page would stop it.

## Tests

- [server/internal/autostart/render_test.go](../../server/internal/autostart/render_test.go) -
  renderers, with a reader for each quoting rule to prove the round trip.
- [server/internal/autostart/manager_test.go](../../server/internal/autostart/manager_test.go) -
  enable, disable, status, moved binary, modes and errors against temporary folders.
- [server/internal/autostart/registry_windows_test.go](../../server/internal/autostart/registry_windows_test.go) -
  Windows only, against `HKCU\Software\HomeBaseTest\Run`, removed afterwards.
- [server/internal/logging/file_test.go](../../server/internal/logging/file_test.go) - rotation,
  modes, `Tee`.
- [server/cmd/homebase/loginitem_test.go](../../server/cmd/homebase/loginitem_test.go) - the item's
  arguments, `PATH` and absolute paths.
- [server/cmd/homebase/console_test.go](../../server/cmd/homebase/console_test.go) - `hideConsole`.
- [server/internal/api/apps_test.go](../../server/internal/api/apps_test.go) - the two endpoints.
- [web/src/screens/StartAtLogin.test.tsx](../../web/src/screens/StartAtLogin.test.tsx) - the box.
