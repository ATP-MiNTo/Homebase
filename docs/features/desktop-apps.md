# Desktop mode

Status: Built. PRD: [5.6](../PRD.md#56-running). Spec: [8](../TECH_SPEC.md#8-running-apps). Related: [running.md](running.md), [updating.md](updating.md), [approval.md](approval.md), [discovery.md](discovery.md), [proxy.md](proxy.md), [../app-protocol.md](../app-protocol.md).

## Purpose

An app can be built and installed as a desktop program (for example a Tauri or Electron build) on
Windows, macOS or Linux. HomeBase then starts that installed program (the desktop build) instead of
the app's start command. The clone in the apps folder
stays the app's home: it is still discovered, approved, listed and given its id, origin and hub
token from there. A new optional `desktop` block in `homebase.json` names the installed program per
OS. When the block names a program for this OS and that file is installed and usable, Start makes a
desktop run.
Otherwise it makes a source run, exactly as before.

Not in the PRD or spec. A desktop run does not update the clone and does not open a browser tab: the
program has its own window and updates itself. HomeBase does not download, check or install the
program. An app that opts in with `desktop.update` (0.15.0) can ask HomeBase to stop it, run its
installer mode (`--install-update`), wait for the whole install and start it again. The app owns its
updater, installer and keys; HomeBase only runs the approved program with that fixed argument.

## Data model

- `homebase.json` `desktop`: an object with `windows`, `macos` and `linux`, each optional, at least
  one. Parsed into `manifest.Desktop`; `Desktop.For(goos)` gives the path for "windows", "darwin" or
  "linux" and "" for any other OS ([app-protocol.md](../app-protocol.md#6-desktop-mode)).
- `homebase.json` `desktop.update`: the string `"homebase"`, optional, no path key. Parsed by hand from
  a `*json.RawMessage` (any other value or type is `manifest_bad_desktop`, field `desktop.update`) into
  `manifest.Desktop.Update bool`. `{"update":"homebase"}` alone is invalid.
- `approval.Input.DesktopUpdate` (`desktop_update`, `omitempty`): set only when the app has a desktop path
  for this OS and opts in, so every other app keeps its fingerprint.
- `runs.mode` also holds `install` (migration 0004 rebuilds `runs` to widen the CHECK).
- In memory: `installs[id]` (when the last install run started, the cooldown), `run.install` (the version
  asked for), `run.installEnds` (the deadline of the wait).
- `App` also has `desktopUpdate` and `installing` (booleans).
- `approval.Input.Desktop`: the unexpanded path for this OS, `omitempty`, placed before
  `notifications`, so an app without a desktop path keeps the fingerprint it had before
  ([approval.md](approval.md)).
- `runs.update_outcome` holds `desktop_app` for a desktop run. `runs.commit` is empty. `runs.mode`
  (migration 0003) holds `source` or `desktop`.
- `App` fields in `api/openapi.yaml`: `desktop` (the unexpanded path for this OS, absent when the
  manifest names none), `desktopAvailable` (the file was found at the last scan, folder change or
  Start) and `runMode` (`source` or `desktop`, the mode of the current or last run, absent before
  the first start). `UpdateOutcome` gains `desktop_app`.
- In memory per app: `desktopOK` and `lastMode`; per run: `mode`. `lastMode` is seeded at load from
  the latest stored run of each folder (the one `LatestRuns` read), so the card keeps its mode after
  a restart of HomeBase. `Orphan.mode` tells a leftover desktop app.

## Code map

- [server/internal/manifest/manifest.go](../../server/internal/manifest/manifest.go) - `Desktop`,
  `Desktop.For`, `Desktop.Update`, `checkDesktop`, `validWindowsDesktop`, `validMacDesktop`, `validLinuxDesktop`, code
  `manifest_bad_desktop`.
- [server/internal/approval/approval.go](../../server/internal/approval/approval.go) -
  `Input.Desktop`, `Input.DesktopUpdate`.
- [server/internal/supervisor/install.go](../../server/internal/supervisor/install.go) -
  `RequestSelfUpdate`, `startInstall`, `runInstall`, `endInstall`, `QuitLimit`.
- [server/internal/proc](../../server/internal/proc) - `Spec.Install`, `Process.WaitTree`.
- [server/internal/hub/handler.go](../../server/internal/hub/handler.go) - `UpdateSelf`, `limitBody`,
  the problem codes; [api/hub-openapi.yaml](../../api/hub-openapi.yaml) `updateSelf`.
- [server/internal/store/migrations/0004_run_mode_install.sql](../../server/internal/store/migrations/0004_run_mode_install.sql).
- [server/internal/supervisor/desktop.go](../../server/internal/supervisor/desktop.go) -
  `chooseMode` (pure), `DesktopEnv` (environment, home, and the folders `/Applications`, `/usr/bin` and `/opt`
  stand for, so tests can move them), `resolveDesktop` (expands, stats, checks the execute bit on
  Linux, resolves links, checks the root), `Manager.probeDesktop`.
- [server/internal/supervisor/lifecycle.go](../../server/internal/supervisor/lifecycle.go) -
  `launch` picks the mode, `launchDesktop`, `markSource`, `spawn` (arguments by mode).
- [server/internal/supervisor/manager.go](../../server/internal/supervisor/manager.go) -
  `probeEntries` (on `Replace` and `Change`), the fingerprint and the `App` view.
- [web/src/screens/Home.tsx](../../web/src/screens/Home.tsx) (no pending tab),
  [AppCard.tsx](../../web/src/screens/AppCard.tsx),
  [ApprovalDialog.tsx](../../web/src/screens/ApprovalDialog.tsx) and
  [appStatus.ts](../../web/src/screens/appStatus.ts) (`startsAsDesktop`, `windowText`).

## Key flows

1. Scan or folder change: `Replace` and `Change` call `probeEntries` before taking the lock. It runs
   `resolveDesktop` once for each app whose manifest names a program for this OS and stores
   `desktopOK`. The list reads only `desktopOK`; it never touches the file system.
2. Start: `begin` sets `building` instead of `updating` when `chooseMode(declared, desktopOK,
   lastGood)` says desktop. `launch` then runs `resolveDesktop` once more (the one stat of the
   click), stores the result in `desktopOK` (publishing `app-status` when it changed) and calls
   `chooseMode` again. A path that cannot be used is logged as "desktop build not used" and the start
   is a source run. "Run last working version" is always a source run.
3. Desktop run (`launchDesktop`): no `prepare` (no fetch, no rollback, no `Reload`), no `Tools.Check`,
   no `Git.Head`. It checks the approval and the id again, sets the update outcome `desktop_app`,
   and `spawn` starts the resolved absolute path with exactly `--port N`, in the app folder, with
   the same environment as a source run (`HOMEBASE`, `HOMEBASE_URL`, the run's hub token).
   Health, ready and exit handling are the same as for a source run: `GET http://127.0.0.1:N<health>`
   at once and every second (2 s timeout, no redirects), a status below 500 is ready, and a program
   not ready after 10 minutes is stopped and fails. Its stdout and stderr go to the app's log. `spawn`
   sets `proc.Spec.GUI`. Stop on Windows posts WM_CLOSE to the program's app windows
   (`EnumWindows`, `PostMessageW`), waits up to the grace period (10 s), then kills the job. App windows
   are its visible top-level windows with no owner and without `WS_EX_TOOLWINDOW`, or the hidden ones
   when none is visible. A program with no app window is not given the grace period: CTRL_BREAK is tried and, when that call
   fails (usual for a GUI program), the job is killed at once. On macOS and Linux Stop sends SIGTERM
   to the process group and SIGKILL after the grace period.
   One-time port retry: as for a source run, when another program takes the port before the app is
   ready and the manifest has no fixed `port`, the program is started once more on a new port.
   A desktop run that ends before its first health answer with code 75 or 0 is the handoff to an
   already open copy: state `failed`, message "<name> is already open without HomeBase. Close it,
   then start it here so it gets notifications.". The handoff itself is not retried on a new port.
   Another code before ready is the normal failure. Exit 0 after ready, or after a stop, is a normal
   stop.
4. Source run: `markSource` records the mode and, when the scan had promised a desktop build that
   is gone, puts the card back to `updating`; then `prepare`, tools and spawn as in
   [running.md](running.md).
5. Page: for an app with `desktop` and `desktopAvailable`, Start opens no tab. A running desktop app
   shows "Running in its own window" and keeps Open, which goes to the proxied address or the sign-in
   route as before.

6. Update through HomeBase (`supervisor/install.go`). The app (`HOMEBASE_DESKTOP_UPDATE=1` in its
   environment) posts `POST /hub/v1/self/update` once it has a verified update. The hub calls
   `Manager.RequestSelfUpdate(id, version)`, which checks under the lock: a ready desktop run
   (`ErrNotDesktopRun`, `ErrRunNotReady`), the current approved manifest still opts in
   (`ErrUpdateNotApproved`), no install pending (`ErrUpdateInProgress`, which Stop and Restart
   answer as `supervisor.ErrInstalling`) and the 10-minute cooldown (`UpdateTooSoonError`). These
   errors live in the pure package `hubrules`, so the hub does not import `supervisor`. It sets the state `updating` with "Installing update <version>", sets
   `installing` and stops the run with the normal Stop.
7. When the program has exited, `finish` hands the run to `startInstall`, which marks the run mode
   `install`. `runInstall` runs the approved program again (the same `resolveDesktop` and approval
   checks as `launchDesktop`), with exactly `--install-update`, the clone as working directory, no
   `--port`, no hub token, `HOMEBASE=1` and `HOMEBASE_URL` only, and `proc.Spec.Install`. Output goes to
   the app's log. `Process.WaitTree` waits for the direct child and then for the whole job or group to
   be empty, up to `InstallLimit` (10 minutes; `Config.InstallLimit` in tests). Windows waits on the job's
   completion port for `JOB_OBJECT_MSG_ACTIVE_PROCESS_ZERO`; Unix checks `kill(-pgid, 0)` every 250 ms
   until ESRCH. On a timeout the tree is ended.
8. `endInstall` decides by exit code: 0 or 76 start the app through the normal desktop launch (and when
   the program is missing then: Failed, "The program is missing after the update.", never a source run);
   75 is Failed with the already-open message; any other code is Failed, "The update did not install
   (code N)." with the last log lines; a timeout is Failed, "The update did not finish in 10 minutes.".
   Nothing starts after a failure. "install requested" and "install finished" go to HomeBase's log with
   the app id, version and code only.
9. While installing, Stop and Restart answer `ErrInstalling` (API 409 `installing`, "Installing an
   update. It stops by itself when the install ends."). The page hides both buttons.

## Outside calls

None. A desktop run makes no `git fetch`. The hub route is the app calling HomeBase, not the reverse.

## Rules and invariants

- A desktop path is one of: `%LOCALAPPDATA%\...\<name>.exe` (which includes `%LOCALAPPDATA%\Programs\`
  and Tauri's per-user `%LOCALAPPDATA%\<Product>\<Product>.exe`) or `%ProgramFiles%\...\<name>.exe`
  (Windows); `/Applications/<name>.app/Contents/MacOS/<file>` or the same under `~/Applications`
  (macOS); `/usr/bin/<file>`, `/opt/<dir>/.../<file>` (two segments or more), `~/.local/bin/<file>`
  or `~/Applications/<file>` (Linux). The manifest parser checks the shape (length, no control or
  invisible characters, no `..`, no other `%`, `.exe` on Windows, no backslash on Linux); `resolveDesktop`
  checks it again. There is no general variable or `~` expansion, and `~user/` is refused.
- Only `supervisor` touches the file system and the environment for this: `LOCALAPPDATA` and
  `ProgramFiles` must be set and absolute; `~` is the user's home folder. The program must be a regular file, on Linux
  with at least one execute bit (else `errDesktopNotExec`), and after `EvalSymlinks` it must still be
  under the resolved install folder (`%LOCALAPPDATA%`, `%ProgramFiles%`, `/Applications`,
  `~/Applications`, `/usr/bin`, `/opt`, `~/.local/bin`). A link leading out is refused and the start
  falls back to a source run.
- The path is part of the approval, so a pull cannot point Start at another program without the owner
  seeing it. `launchDesktop` also refuses a run whose current manifest names another path than the
  one that was resolved.
- A desktop run is started without a shell and without `open -a`; the arguments are exactly
  `--port N`, never `--no-browser` and never the manifest's start arguments.
- No per-request work: availability is stored in memory and refreshed only by a scan, a folder change
  and a Start click. A program installed after the scan is found at the next Start, and the card shows
  its mode then. If the page opened a tab before it knew, that tab shows HomeBase's "Starting" page and
  then the app's own page through the proxy.
- No update outcome other than `desktop_app`, and no "Run last working version" offer, for a desktop
  run; the stored last working commit is left as it was.
- A GUI program has no console, so CTRL_BREAK cannot reach it; WM_CLOSE is the way a window is asked
  to end. A window that ignores it is killed with the job after the grace period. With no app
  window the job is killed at once.
- Stop never closes a program's helper windows (owned windows and tool windows). Tauri quits through a
  message to its tool window "Tao Thread Event Target", so closing that one leaves the program hanging
  until the kill.
- Leftover desktop runs are ended by pid: SIGTERM then SIGKILL on Unix, `taskkill /T /F` on Windows,
  with no WM_CLOSE. Quit uses the normal Stop path ([quit.md](quit.md)).
- HomeBase never downloads, checks, verifies or installs a desktop build. It only runs the approved
  program with `--install-update`, for an app that opted in, and handles no installer bytes, keys or
  release URLs. An app without the opt-in that is run by HomeBase (`HOMEBASE=1`) should not update or
  restart itself; that is guidance, not enforced.
- `HOMEBASE_DESKTOP_UPDATE=1` is set only on a desktop run whose approved manifest opts in; never on a
  source run and never on an install run. The install run has no hub token and no port, so HomeBase
  hands the installer no credential.
- Only the install run's Windows job lacks `KILL_ON_JOB_CLOSE` (and on Linux only it lacks
  `Pdeathsig`); it can outlive HomeBase. HomeBase ends a still-running install tree only on the timeout.
  At the next start `scanOrphans` leaves an install run alone while its process is alive.
- The hub route has the same chain as the other hub routes, a 1 KiB body limit that answers 413 before
  the schema, and the version pattern; nothing from the request selects the program, a path or an
  argument. At most one install run per app every 10 minutes and one request per run.
- `StopAll` does not stop an install run: it waits for it, up to the time left of the limit. The quit
  path and the tray's "Stop all apps" extend their timeouts by that time (`Manager.QuitLimit`).
  It sets that app's `stayStopped` flag, so that one install ends in Stopped without a restart;
  `endInstall` clears the flag, and so does a start, so a later install restarts normally.
- `registry`, `hub`, `proxy` and `gitops` are unchanged.

## Tests

- [server/internal/manifest/manifest_test.go](../../server/internal/manifest/manifest_test.go) -
  `TestParseDesktop`, `TestParseDesktopErrors` (every shape and refusal for all three OS keys,
  `%LOCALAPPDATA%\<name>`, all three keys together, Linux only).
- [server/internal/approval/approval_test.go](../../server/internal/approval/approval_test.go) -
  pinned hashes without `desktop`, `TestFingerprintDesktopUpdate`, `TestFingerprintDesktop` (a path for each OS family changes it).
- [server/internal/supervisor/desktop_test.go](../../server/internal/supervisor/desktop_test.go) -
  `chooseMode`, `resolveDesktop` (Windows and macOS on a temporary root, links out of the root),
  `TestResolveDesktopLinux` (each root, not found, not executable) and
  `TestResolveDesktopLinuxRefusesLinkOutOfRoot` (Unix hosts only), a
  desktop run with the test app (arguments, no git, no tool check), fallback to a source run,
  availability checked at Start, the approval of the path, no last working version, the
  already-open handoff (exit 75 and 0, not for exit 3, not for a source run that exits 0), the run
  mode surviving a restart.
- [server/internal/supervisor/install_test.go](../../server/internal/supervisor/install_test.go) - the
  install run with the test app (`--install-update`, `TESTAPP_INSTALL_EXIT`, `TESTAPP_INSTALL_CHILD`):
  0 and 76 restart, 75, 3 and a timeout fail without a restart and the child ends, Stop and Restart
  refused, the refusals of the route, the cooldown, a missing program after the install, `StopAll`
  waiting and not affecting later installs, the environment variable only when opted in, a live install run left alone at start.
- [server/internal/proc/tree_test.go](../../server/internal/proc/tree_test.go),
  [install_unix_test.go](../../server/internal/proc/install_unix_test.go) and
  [install_windows_test.go](../../server/internal/proc/install_windows_test.go) - `WaitTree` waits for a
  child that outlives its parent and kills it on a timeout; an install child survives its parent's exit
  while a normal run's child does not (the Windows tests run in CI there).
- [server/internal/hub/hub_test.go](../../server/internal/hub/hub_test.go) - `TestSelfUpdate*`: 202,
  every problem code with `Retry-After`, browser headers refused, schema and the 1 KiB limit.
- [web/src/screens/Update.test.tsx](../../web/src/screens/Update.test.tsx) - Stop and Restart hidden while
  installing, the approval line.
- [server/internal/proc/proc_windows_test.go](../../server/internal/proc/proc_windows_test.go) -
  `TestStopGUIClosesWindows`: the test app's window (`--window`, or `--window-hidden` for a hidden
  one) closes on WM_CLOSE and Stop returns well before the grace period with exit code 0. The test app
  exits with code 3 when a helper window is closed. Runs on Windows only; CI covers it there.
- [server/internal/store/store_test.go](../../server/internal/store/store_test.go) - migration to
  `runs.mode`.
- [web/src/screens/Run.test.tsx](../../web/src/screens/Run.test.tsx),
  [Home.test.tsx](../../web/src/screens/Home.test.tsx) (also "(desktop app)" for a leftover) and
  [appStatus.test.ts](../../web/src/screens/appStatus.test.ts) - no tab for a desktop start, the
  own-window line, the approval line, the update text.
- No end-to-end spec: the e2e fakes have no desktop program yet.
