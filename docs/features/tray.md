# Tray icon

Status: Built. PRD: [3](../PRD.md#3-non-goals-v1), [5.9](../PRD.md#59-quitting-homebase). Spec: [4.2](../TECH_SPEC.md#42-binary), [8.6](../TECH_SPEC.md#86-stop). Related: [quit.md](quit.md), [app-shell.md](app-shell.md), [running.md](running.md), [open-sign-in.md](open-sign-in.md), [proxy.md](proxy.md).

## Purpose

While HomeBase runs it shows an icon in the system tray (Windows, Linux) or the menu bar (macOS).
The menu says whether HomeBase runs, lists the running apps with an Open item each, opens the page,
stops every app and quits. The page and the apps still open in the browser; there is no native
window.

The PRD listed the tray as a non-goal; phase 1 is this icon and its menu. Start at login
([start-at-login.md](start-at-login.md)) runs HomeBase with `--no-browser`, so the tray icon is all
a sign-in shows.

The menu logic is a pure model behind a small `UI` interface, so the tray library
(`fyne.io/systray` v1.12.2) can be swapped later, for example for the tray of Wails v3.

## Data model

Nothing is stored. Inputs are the in-memory app list (`gen.AppList`) and the events hub.

- Icon state: `Failed` when any app is `failed`, else `Running` when an app is building, updating
  or running, else `Idle`.
- Menu, top to bottom: a disabled status line (`HomeBase is running`, `HomeBase is running, 2 apps`,
  `HomeBase is running, 1 app failed`, both counts when both apply), `Open <name>` per building,
  updating or running app in list order, `Open HomeBase`, `Stop all apps` (disabled when nothing
  runs), `Quit HomeBase` (`Quit HomeBase and stop N apps` when apps run). The tooltip repeats the
  status line. After Quit is chosen the status reads `HomeBase is quitting` and every action is
  disabled.
- Flag `--no-tray`; build tag `notray`.

## Code map

- [server/internal/tray/model.go](../../server/internal/tray/model.go) - `Build`, `View`, `Item`,
  `State`: the pure menu model.
- [server/internal/tray/ui.go](../../server/internal/tray/ui.go) - `UI` (icon, tooltip, menu,
  click callback) and `Host` (event loop).
- [server/internal/tray/controller.go](../../server/internal/tray/controller.go) - `Controller`:
  follows the hub, renders, runs the actions.
- [server/internal/tray/adapter_systray.go](../../server/internal/tray/adapter_systray.go) - the
  `fyne.io/systray` adapter and the embedded icons. Build tag `!notray && (cgo || !darwin)`.
- [server/internal/tray/adapter_none.go](../../server/internal/tray/adapter_none.go) - no tray:
  `Available` is false and `NewHost` returns nil. Build tag `notray || (darwin && !cgo)`.
- [server/internal/tray/icons](../../server/internal/tray/icons) - `idle`, `running` and `failed` as
  44 px colour PNG, macOS template PNG (`_template`) and ICO (16 and 32 px, Windows).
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
4. `Controller.Run` subscribes once to the hub, renders from `apps.List()` and waits. An `apps` or
   `app-status` frame arms a timer (200 ms); when it fires the list is read again, `Build` makes the
   view, and only the parts that changed reach the `UI`. Other frames are ignored. A dropped
   subscription is replaced after one second, with a render.
5. Open HomeBase opens `launchURL(launcher.Current())`. Open `<app>` opens the app's `address`
   from the last list.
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
- The launch URL holds a token. It goes only to the browser opener and is never logged.
- No polling: one hub subscription. Renders are at most one per 200 ms, and a view equal to the last
  one changes nothing on screen. The list is read from memory.
- `--no-tray`, the `notray` tag, a build without cgo on macOS and a second instance all leave
  HomeBase exactly as it is without a tray. The e2e suite always passes `--no-tray`.
- Build needs: Windows and Linux need no C compiler or system package (Linux talks to the
  StatusNotifier D-Bus interface in Go). macOS needs cgo (Xcode command line tools).
- Linux: the icon shows only where a StatusNotifier host exists (KDE, or GNOME with the AppIndicator
  extension). Without a session bus the tray does nothing and HomeBase runs as before.
- The package is not in the coverage gate: the model and controller are above 90%, but the gate
  measures the whole package and the adapter needs a real tray.

## Tests

- [server/internal/tray/model_test.go](../../server/internal/tray/model_test.go) - menu table tests.
- [server/internal/tray/controller_test.go](../../server/internal/tray/controller_test.go) -
  coalescing, skipped identical renders, resubscribe, clicks, bounded Stop all, Quit (with `-race`).
- [server/internal/tray/adapter_systray_test.go](../../server/internal/tray/adapter_systray_test.go)
  - the embedded icons decode.
- [server/internal/tray/internal/iconsgen/main_test.go](../../server/internal/tray/internal/iconsgen/main_test.go)
  - the committed icons equal the generator's output.
- [server/cmd/homebase/tray_test.go](../../server/cmd/homebase/tray_test.go) - `execute` with a
  fake host: no tray for `--no-tray` and a second instance, quit when `run` returns, cancel when
  the tray ends, a tray that never shows. [main_test.go](../../server/cmd/homebase/main_test.go) -
  `--no-tray`.
- Not covered: the real tray. It is checked by hand on each OS.
