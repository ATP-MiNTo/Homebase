# Quit and leftover apps

Status: Built. PRD: [5.9](../PRD.md#59-quitting-homebase). Spec: [8.6](../TECH_SPEC.md#86-stop), [8.8](../TECH_SPEC.md#88-orphans). Related: [running.md](running.md).

## Purpose

Quit stops every app HomeBase started, then exits. The page's Quit button and the tray icon's
Quit item ([tray.md](tray.md)) lead to the same cancel. Apps left running by an earlier HomeBase run
that died are found at start and can be stopped from the page.

## Data model

- An install run (`runs.mode` `install`, see [desktop-apps.md](desktop-apps.md)) is a run like the others
  and is listed by `Running()`.
- `runs` rows without `ended_at` are the candidates for leftovers. Each carries its `mode`;
  `Orphan.mode` (`source` or `desktop`) is optional in the API and the page writes
  "<folder> (desktop app)" for a desktop leftover.
- API: `POST /api/quit` (202), `GET /api/orphans`, `POST /api/orphans/stop` (204).

## Code map

- [server/cmd/homebase/run.go](../../server/cmd/homebase/run.go) - on quit, Ctrl+C or shutdown,
  `StopAll` runs before the HTTP server shuts down.
- [server/internal/supervisor/lifecycle.go](../../server/internal/supervisor/lifecycle.go) -
  `StopAll` stops every app in parallel and waits.
- [server/internal/supervisor/runtime.go](../../server/internal/supervisor/runtime.go) -
  `scanOrphans`, `Orphans`, `StopOrphans`.
- [web/src/screens/QuitDialog.tsx](../../web/src/screens/QuitDialog.tsx) - the dialog;
  [Home.tsx](../../web/src/screens/Home.tsx) shows the leftover notice.

## Key flows

1. Quit opens the dialog with the running apps; focus starts on Quit. Enter confirms; Esc or a
   backdrop click cancels and focus returns to the Quit button.
2. `POST /api/quit` answers 202, then cancels the root context; `run` calls `StopAll`, shuts the
   server down and exits. The page shows that HomeBase stopped and closes its event stream.
3. The tray's "Quit HomeBase" item calls the same root cancel as `POST /api/quit`, without the
   dialog; its label already names the apps that will stop.
4. At start, `scanOrphans` reads every open run once: a live pid with the same start time is a
   leftover; the rest are closed in one statement.
5. "Stop leftover apps" ends each tree in parallel (`proc.StopGroup`: the process group on Unix,
   `taskkill /T` on Windows) and closes their runs in one statement.

## Outside calls

None.

## Rules and invariants

- A pid is trusted only with its stored start time, so a reused pid is never stopped.
- A leftover desktop app is ended like any other: SIGTERM then SIGKILL on Unix, `taskkill /T /F` on
  Windows, with no WM_CLOSE (its window cannot be asked once HomeBase has lost the run).
- `StopAll` does not stop an install run: it waits for it, up to what is left of its 10-minute limit
  (`Manager.QuitLimit`). `run` adds that time to the stop and wait timeouts, and the tray adds it to
  "Stop all apps" (`Config.StopExtra`), so quitting during an install does not cut it short. The quit
  dialog has no new text. If HomeBase still ends first, the install run keeps going, and the next start
  leaves it alone while its process is alive (`scanOrphans`).
- On Windows the Job Object ends the whole tree when HomeBase dies, so leftovers are rare there.

## Tests

- [server/internal/supervisor/lifecycle_test.go](../../server/internal/supervisor/lifecycle_test.go)
  (`TestOrphansFromAnEarlierRun`, including the mode of a leftover)
- [web/src/screens/Home.test.tsx](../../web/src/screens/Home.test.tsx) (the leftover notice names a
  desktop app)
- [web/src/screens/Run.test.tsx](../../web/src/screens/Run.test.tsx) (quit dialog keys)
- [e2e/specs/quit.spec.ts](../../e2e/specs/quit.spec.ts) - Esc, backdrop and Enter, then HomeBase
  and its apps are gone.
