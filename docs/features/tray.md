# Tray icon

Status: Built. PRD: [3](../PRD.md#3-non-goals-v1), [5.9](../PRD.md#59-quitting-homebase). Spec: [4.2](../TECH_SPEC.md#42-binary), [8.6](../TECH_SPEC.md#86-stop). Related: [notifications.md](notifications.md), [settings.md](settings.md), [quit.md](quit.md), [app-shell.md](app-shell.md), [running.md](running.md), [open-sign-in.md](open-sign-in.md), [proxy.md](proxy.md).

## Purpose

While HomeBase runs it shows an icon in the system tray (Windows, Linux) or the menu bar (macOS).
The icon is an "H tile" that shows the state at a glance, with a red dot while notifications are new.
The menu says whether HomeBase runs, shows the new notifications, lists the running apps with an
Open item each, opens the page, stops every app and quits. The page and the apps still open in the browser; there is no native
window.

The PRD listed the tray as a non-goal; phase 1 is this icon and its menu. Start at login
([start-at-login.md](start-at-login.md)) runs HomeBase with `--no-browser`, so the tray icon is all
a sign-in shows.

The menu logic is a pure model behind a small `UI` interface, so the tray library
(`fyne.io/systray` v1.12.2) can be swapped later, for example for the tray of Wails v3.

## Data model

Nothing is stored here. Inputs are the in-memory app list (`gen.AppList`), the events hub and the
count of new notifications from `notices` ([notifications.md](notifications.md)).

- Icon state: `Failed` when any app is `failed`, else `Running` when an app is building, updating
  or running, else `Idle`. Looks: idle is a grey outline of the tile with the H, running a green
  tile with the H cut out, failed a red tile with an exclamation mark cut out.
- Dot: shown on `Idle` and `Running` when at least one notification is new (`View.Dot`), never on
  `Failed`: red hides it. It is a red circle in the top right corner with a gap around it.
- New notifications: N notifications created after the later of now minus the window (10 to 120
  minutes, set in [settings.md](settings.md)) and the time the owner last opened Notifications.
- Menu, top to bottom: a disabled status line (`HomeBase is running`, `HomeBase is running, 2 apps`,
  `HomeBase is running, 1 app failed`, both counts when both apply), then, while N > 0,
  `Notifications: N new` (id `notifications`, enabled), `Open <name>` per building, updating or
  running app in list order, `Open HomeBase`, `Stop all apps` (disabled when nothing runs),
  `Quit HomeBase` (`Quit HomeBase and stop N apps` when apps run). The tooltip repeats the status
  line, plus `, N new notifications` (`, 1 new notification`) when N > 0. After Quit is chosen the
  status reads `HomeBase is quitting`, the Notifications item goes and every action is disabled.
- Flag `--no-tray`; build tag `notray`.

## Code map

- [server/internal/tray/model.go](../../server/internal/tray/model.go) - `Build`, `View`, `Item`,
  `State`: the pure menu model.
- [server/internal/tray/ui.go](../../server/internal/tray/ui.go) - `UI` (`SetIcon(state, dot)`,
  tooltip, menu, click callback) and `Host` (event loop).
- [server/internal/tray/controller.go](../../server/internal/tray/controller.go) - `Controller`:
  follows the hub, renders, arms the expiry timer, runs the actions.
- [server/internal/notices](../../server/internal/notices) - the count of new notifications
  (`State`), see [notifications.md](notifications.md).
- [server/internal/tray/adapter_systray.go](../../server/internal/tray/adapter_systray.go) - the
  `fyne.io/systray` adapter and the embedded icons. Build tag `!notray && (cgo || !darwin)`.
- [server/internal/tray/adapter_none.go](../../server/internal/tray/adapter_none.go) - no tray:
  `Available` is false and `NewHost` returns nil. Build tag `notray || (darwin && !cgo)`.
- [server/internal/tray/icons](../../server/internal/tray/icons) - `idle`, `idle_dot`, `running`,
  `running_dot` and `failed` (red hides the dot, so no `failed_dot`), each as 44 px colour PNG,
  macOS template PNG (`_template`, black with alpha, the dot opaque) and ICO (16, 20, 24 and 32 px,
  Windows). The adapter picks the file stem, plus `_dot` when the dot shows.
  [internal/iconsgen](../../server/internal/tray/internal/iconsgen/main.go) writes them; run
  `go generate ./internal/tray` from `server/`.
- [server/cmd/homebase/tray.go](../../server/cmd/homebase/tray.go) - `execute` and `trayLink`: the
  main-thread wiring. [main.go](../../server/cmd/homebase/main.go) locks the main thread in `init`
  and parses `--no-tray`; [run.go](../../server/cmd/homebase/run.go) reports the lock and starts
  the controller.

## Key flows

1. `main` calls `execute` with `tray.NewHost()`. With no host (the `notray` build, or macOS without
   cgo) or with `--no-tray`, `execute` is `run` as before.
2. Otherwise `run` starts on a goroutine and the main goroutine waits. `run` calls `acquired` once
   it holds `homebase.lock`; only then does the main goroutine call `Host.Run`, which blocks on the
   tray's event loop (macOS needs the main thread). A second instance returns from `run` before the
   lock, so it never shows a tray.
3. The host calls `ready` when the tray is shown. `run` then starts `Controller.Run` (after the
   server is listening) with the supervisor, the events hub, the launcher and `quit`.
4. `Controller.Run` subscribes once to the hub, renders from `apps.List()` and `notices.State` and
   waits. An `apps`, `app-status` or `news` frame arms a timer (200 ms); when it fires the list and
   the count are read again, `Build` makes the view, and only the parts that changed reach the
   `UI` (the icon only when the state or the dot changed). Other frames, including `notification`,
   are ignored. A dropped subscription is replaced after one second, with a render.
   After every render one more timer is armed (and the previous one replaced) for the moment the
   count next drops, `State`'s `expires`, so the dot clears when the window runs out. No ticking:
   with nothing new there is no timer.
5. Open HomeBase opens `launchURL(launcher.Current())`. Open `<app>` opens the app's `address`
   from the last list. The Notifications item opens the same URL with `&open=notifications` added
   to the fragment (`.../auth/launch#t=<token>&open=notifications`); the page reads `open` before
   it clears the fragment and opens the Notifications drawer, which marks everything seen and so
   clears the dot. Only the exact value `notifications` is honoured.
6. Stop all apps calls `StopAll` in a goroutine with a timeout of twice `supervisor.StopGrace`; a
   click while it runs is ignored.
7. Quit marks the menu as quitting and calls the root `quit`, the same cancel `POST /api/quit`
   calls. `run` stops the apps, shuts the server down and returns; `execute` then calls
   `Host.Quit`, the loop ends and the process exits with run's code.
8. If the tray ends on its own after it was shown, `execute` cancels `run`, so HomeBase stops the
   same way. If it never shows, HomeBase keeps running and prints one line.

## Outside calls

None.

## Rules and invariants

- The tray calls the supervisor and launcher in-process. It never uses the HTTP API, the session or
  the CSRF token, and no new route exists.
- Open `<app>` uses the app's plain address for every app, including those with their own sign-in
  link. `GET /api/apps/{id}/open` sits behind the session middleware, which accepts only
  `Sec-Fetch-Site: same-origin`; a navigation that starts outside the browser sends `none` and would
  be refused. The browser reaches the app through the proxy as usual.
- The launch URL holds a token. It goes only to the browser opener and is never logged. The extra
  `open` parameter is not secret.
- No polling: one hub subscription and at most one timer for the end of the window. Renders are at
  most one per 200 ms, and a view equal to the last one changes nothing on screen. The list and
  the count are read from memory. `Config.Now` is the clock, for tests.
- `--no-tray`, the `notray` tag, a build without cgo on macOS and a second instance all leave
  HomeBase exactly as it is without a tray. The e2e suite always passes `--no-tray`.
- Build needs: Windows and Linux need no C compiler or system package (Linux talks to the
  StatusNotifier D-Bus interface in Go). macOS needs cgo (Xcode command line tools).
- Linux: the icon shows only where a StatusNotifier host exists (KDE, or GNOME with the AppIndicator
  extension). Without a session bus the tray does nothing and HomeBase runs as before.
- The package is not in the coverage gate: the model and controller are above 90%, but the gate
  measures the whole package and the adapter needs a real tray.

## Tests

- [server/internal/tray/model_test.go](../../server/internal/tray/model_test.go) - menu table tests,
  the dot, the Notifications item and the tooltip.
- [server/internal/tray/controller_test.go](../../server/internal/tray/controller_test.go) -
  coalescing, skipped identical renders, resubscribe, `news` frames, the expiry timer, clicks (the
  Notifications link), bounded Stop all, Quit (with `-race`).
- [server/internal/tray/adapter_systray_test.go](../../server/internal/tray/adapter_systray_test.go)
  - the embedded icons decode and the icon names.
- [server/internal/tray/internal/iconsgen/main_test.go](../../server/internal/tray/internal/iconsgen/main_test.go)
  - the committed icons equal the generator's output.
- [server/cmd/homebase/tray_test.go](../../server/cmd/homebase/tray_test.go) - `execute` with a
  fake host: no tray for `--no-tray` and a second instance, quit when `run` returns, cancel when
  the tray ends, a tray that never shows. [main_test.go](../../server/cmd/homebase/main_test.go) -
  `--no-tray`.
- Not covered: the real tray. It is checked by hand on each OS.
