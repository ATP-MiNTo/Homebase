# Changelog

## [0.15.0] - 2026-12-18

- Added: a desktop app can install its own updates through HomeBase. With `"update": "homebase"` in
  its `desktop` block (part of the approval), the app asks `POST /hub/v1/self/update` once it has a
  verified update. HomeBase stops it, runs the approved program with `--install-update`, waits for the
  whole install to end (up to 10 minutes), and starts the app again. The card shows "Installing update"
  and Stop and Restart wait until it ends. Needs HomeBase 0.15.0 or later; the contract is in
  `docs/app-protocol.md`.

## [0.14.2] - 2026-12-18

- Fixed: on Windows, stopping a Tauri desktop app (from the tray, the page or Quit) hung for 10 seconds
  and then killed it, and the run ended with exit code 1. HomeBase now closes only the app's own
  windows and leaves its helper windows alone, so the app quits by itself at once.

## [0.14.1] - 2026-12-17

- Fixed: on Windows, every app start skipped its update because `git fetch` failed with a
  certificate error. HomeBase no longer overrides git's CA setting, so git keeps using its own
  certificate bundle to verify github.com. A CA setting inside an app's own repository is still
  refused before the GitHub token is offered.

## [0.14.0] - 2026-12-17

- Desktop mode now works on Linux. An app can name its installed desktop build in `desktop.linux`:
  `/usr/bin/<file>` (a `.deb` or `.rpm`), `/opt/<folder>/<file>` (Electron-style installs),
  `~/.local/bin/<file>` or `~/Applications/<file>` (an AppImage). The file must have an execute bit,
  or Start runs the app from source as before.
- The Windows `desktop` path may start with `%LOCALAPPDATA%\` and not only `%LOCALAPPDATA%\Programs\`, so
  Tauri's per-user installer (`%LOCALAPPDATA%\<Product>\<Product>.exe`) is accepted. Existing paths and
  approvals are unchanged.
- `docs/app-protocol.md` section 6 is now the full desktop mode guide for app builders: the accepted
  paths per OS, where common packagers install, launch, health, stop, the "already open" handoff,
  updates and notifications.
- A HomeBase older than 0.14.0 rejects an app whose `desktop` block has a `linux` key.

## [0.13.0] - 2026-12-17

- The tray icon is a new "H tile" with four looks: grey outline when nothing runs, green when an
  app builds, updates or runs, red with an exclamation mark when an app failed, and a red dot in
  the corner on the grey and green looks while there are new notifications. A failed app hides the
  dot. The Windows icon now has 16, 20, 24 and 32 px.
- A notification is new while it is younger than a window and newer than the last time you opened
  Notifications. While some are new, the tray menu shows "Notifications: N new" above the running
  apps, the tooltip says how many, and choosing it opens HomeBase with the Notifications drawer
  open. The dot goes away on its own when the window runs out.
- Settings has a slider, "Show the tray dot for new notifications for": 10, 15, 20, 30, 45 minutes,
  1 hour, 1 hour 30 minutes or 2 hours (30 minutes by default). Opening Notifications clears the
  dot.
- `GET /api/settings` also returns `notifyWindowMinutes`, `PUT /api/settings/notify-window` changes
  it and `POST /api/notifications/seen` marks everything seen. A new `news` SSE event carries the
  count.

## [0.12.0] - 2026-12-17

- Settings has a box, "Start HomeBase when I sign in". Turned on, HomeBase registers a login item
  that runs the same binary with `--no-browser`, so signing in shows only the tray icon. Turned
  off, the item is removed. It is a LaunchAgent on macOS, an autostart entry on Linux and a Run key
  value on Windows. The box is hidden on other systems, and says so when HomeBase moved since it
  was turned on.
- `GET /api/settings` also returns the login item's state, and `PUT /api/settings/start-at-login`
  changes it.
- HomeBase also writes its log to `logs/homebase.log` in the data folder (readable by you only). At
  5 MB it moves to `homebase.log.1` and a new file starts.
- On Windows a console window may flash briefly at a login start, then HomeBase runs in the tray:
  a HomeBase alone on its console closes that console. Ctrl+C in `start.cmd` is unchanged.
- On macOS the LaunchAgent sets `PATH` to the one HomeBase had when the box was ticked, so tools
  from Homebrew (git, Node, pnpm, Go) are found after a login start.
- A relative `--apps-dir` or `--data-dir` is stored as an absolute path in the login item.

## [0.11.0] - 2026-12-17

- HomeBase shows an icon in the system tray (menu bar on macOS) while it runs. Its menu shows
  whether HomeBase runs and how many apps run or failed, opens the page or a running app, stops all
  apps and quits. The icon has an idle, a running and a failed look. The page and the apps still
  open in the browser.
- New flag `--no-tray` and build tag `notray` leave HomeBase without the icon. A second start never
  shows one. On macOS the icon needs cgo (Xcode command line tools); a build without it has none.
  On Linux it needs a desktop with a StatusNotifier host.
- The end-to-end tests start HomeBase with `--no-tray`.

## [0.10.1] - 2026-12-17

- Stopping a desktop app on Windows now asks its windows to close (WM_CLOSE) first, because a
  program with windows and no console cannot be reached by Ctrl+Break. After the grace period it is
  ended as before.
- When a desktop build is already open without HomeBase and its second launch exits with code 75 (or
  0 before it answers), the card says "<app> is already open without HomeBase. Close it, then start
  it here so it gets notifications." instead of "stopped".
- The run mode (source or desktop) is stored with each run. The card keeps its mode after HomeBase
  restarts, and the leftover notice names a desktop app. The `Orphan` API object gains an optional
  `mode`.

## [0.10.0] - 2026-12-15

- HomeBase can start an installed desktop build of an app instead of its start command. A new
  optional `desktop` block in `homebase.json` names the program per OS: `windows` under
  `%LOCALAPPDATA%\Programs\` or `%ProgramFiles%\`, `macos` as an app bundle under `/Applications`
  or `~/Applications`. When the block names a program for this OS and the file is installed, Start
  runs it with `--port N`: no git update, no tool check, no browser tab. Otherwise Start runs the
  start command as before. The clone stays the app's home.
- The desktop path is part of the approval and is shown in the review dialog. An app without it keeps
  its fingerprint and its approval.
- The app list gains `runMode` and `desktopAvailable`. A running desktop app shows "Running in its
  own window" and keeps Open, and its update line reads "Desktop app, updates itself".
- An older HomeBase refuses a `homebase.json` with the `desktop` block.
- The Go toolchain moves to 1.27.5, which fixes six standard-library vulnerabilities that
  govulncheck reports for 1.27.4 (GO-2026-7037, 7038, 7039, 7049, 7051 and 7052).

## [0.9.2] - 2026-12-10

- A README was added at the repository root. It covers requirements, starting HomeBase on Windows,
  macOS and Linux, adding an app with `homebase.json`, updates, GitHub sign-in, notifications,
  security and development.
- The fetch failure test in `gitops` is formatted with gofmt and no longer shadows the built-in
  `real`, so the lint step passes again on all three systems.

## [0.9.1] - 2026-12-10

- The app card now shows the real reason an update was skipped after a failed fetch: "offline"
  only for network failures, a new message when the repository's git config blocks fetching its
  SSH remote (use an https remote), and another when git failed for any other reason. The SSH
  block itself is unchanged.

## [0.9.0] - 2026-12-10

- Apps that sign you in with their own one-time link can now be opened from HomeBase. An app adds
  an optional `"open": "/homebase/open"` to its `homebase.json`; when you press Open, or Start,
  HomeBase asks the running app for a sign-in link and takes you there, instead of showing the
  app's "open it with the start script" message. If the app does not answer, you get the plain
  address as before.
- The sign-in link is used once for the redirect. HomeBase never logs it, stores it or shows it on
  the page. `open` is not part of the approval, like `health`. Details are in
  `docs/app-protocol.md`.

## [0.8.0] - 2026-12-08

- Apps can now notify each other. An app that wants messages adds a `notifications` block to its
  `homebase.json` (the message types it takes, a webhook path and which apps may send to it). Every
  app HomeBase starts can send; HomeBase delivers while the receiver runs and keeps the message
  for the receiver's inbox when it does not. Details are in `docs/notifications-protocol.md`.
- Each run of an app gets its own secret for this, in `HOMEBASE_HUB_TOKEN` (with
  `HOMEBASE_HUB_URL`). It lives in memory only and ends with the run. The GitHub token still never
  reaches an app.
- The approval dialog shows which apps may notify an app, which types it takes and its webhook. A
  change to that list needs approval again; apps without the block keep their approval.
- A new Notifications button on the page lists the messages between apps and whether each was
  delivered, waiting for retry or still queued. It shows titles only.
- Messages stay on this computer: apps reach HomeBase only on `127.0.0.1:4300`, and a web page
  cannot call it.

## [0.7.0] - 2026-12-07

- The default apps folder is now `Connector/` in the HomeBase repository. Only its `.gitkeep` is
  tracked and everything put in it is ignored by git. The start scripts pass it with the new
  `--apps-dir` flag; a folder saved in Settings still wins, and the bare binary keeps
  `~/HomeBase/apps`.

## [0.6.2] - 2026-12-07

- The GitHub token now reaches git: askpass mode starts from the environment, and answers only
  the exact github.com prompts.
- An authenticated fetch reads the clone's own git config first and offers the token only when
  every key is on an allowlist; it fetches the checked URL directly, with https only, submodules,
  credential helpers and proxies off.
- Git runs with repository hooks and fsmonitor off; a `.git` that is a file is never opened.
- A refused GitHub sign-in spends its state; a cancelled request cannot lose a rotated refresh
  token; a finished clone is never moved over a folder created meanwhile (Linux).
- Approval is bound to the app's folder path, so existing apps are approved once more.
- Start commands refuse control and Unicode format characters, and the approval dialog shows each
  argument on its own.
- Opening a log panel can no longer deadlock the server or repeat log lines; a running app whose
  homebase.json breaks can still be stopped; Stop during an update never kills git mid-write.
- Leftover cleanup never stops a process with an unknown start time; registry timers stop before
  the database closes.
- The page refetches app state after every event stream reopen, and the run list only when a run
  starts or ends.

## [0.6.1] - 2026-12-06

- A Start reads the clone's git state with two git commands instead of four.

## [0.6.0] - 2026-12-06

- End-to-end tests: the `e2e` build gains `--fake`, a fake GitHub and an in-memory vault, and
  Playwright covers adding, running and restarting an app, update skips, the last working version,
  a changed command, the quit dialog and Add from GitHub.
- Add from GitHub refuses repository names that cannot be a folder on Windows.
- CI also vets the `e2e` build.

## [0.5.0] - 2026-12-06

- GitHub sign-in with HomeBase's own GitHub App (state, PKCE and token refresh), or a personal
  access token, set up from Settings.
- Add from GitHub: search the repositories the account can reach and clone one into the apps
  folder with live progress; a failed clone leaves nothing behind.
- git gets the GitHub token for github.com remotes only, for one command at a time.

## [0.4.0] - 2026-12-06

- Every Start fetches the app's branch and fast-forwards a clean clone first; the card shows the
  outcome, or why the update was skipped (local changes, another branch, diverged, offline, no
  access).
- "Run last working version" after an update breaks an app: it runs the last commit that came up,
  and the next Start returns the folder to its branch.
- A start command changed by an update asks for approval again before it runs.

## [0.3.0] - 2026-12-06

- Start, Stop, Restart, Open and Details for each app: the app runs in its own process group or
  Windows job, is checked until it answers, and stops with its whole process tree.
- Apps are reached at `<id>.localhost:4300` through the proxy, with a "Starting" page until they
  are up; apps with their own port are sent to it.
- Live logs per app, kept for the last run, and the run history.
- Quit dialog that stops every app, and a notice to stop apps left from an earlier run.
- The start script no longer passes arguments through a shell on Windows.

## [0.2.0] - 2026-12-06

- Apps folder watching: every folder in the apps folder is listed with its `homebase.json`
  validated, and changes reach the page over SSE without a refresh.
- Approval: an app runs only after its exact start command, origin and port were approved; a
  change asks again.
- Settings drawer to change the apps folder and sign out of all browsers.
- Origin URLs with a user name or token are shown and fingerprinted without it.

## [0.1.0] - 2026-12-06

- HomeBase server on 127.0.0.1:4300 with the embedded page, launch token, sessions and the
  security middleware, start scripts for macOS, Windows and Linux, and CI on three systems.
