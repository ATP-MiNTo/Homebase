# Running apps

Status: Built. PRD: [5.6](../PRD.md#56-running). Spec: [8](../TECH_SPEC.md#8-running-apps). Related: [updating.md](updating.md), [desktop-apps.md](desktop-apps.md), [proxy.md](proxy.md), [quit.md](quit.md), [approval.md](approval.md), [notifications.md](notifications.md), [open-sign-in.md](open-sign-in.md).

## Purpose

Start, stop and restart approved apps, watch them until they are ready, keep their logs and show
why a start failed. The update before each start is in [updating.md](updating.md).

Differs from the spec: the page opens the app's tab when Start is pressed, not when the app is up.
A tab opened later is not a user click, and browsers block it. The tab shows HomeBase's
"Starting" page (see [proxy.md](proxy.md)) and becomes the app when it is ready.

## Data model

- `runs` rows: pid, process group or job pid, process start time, port, commit, update outcome,
  start, ready and end times, exit code, mode (`source` or `desktop`). Last 50 per app.
- `apps.last_good_commit`: the commit of the last run that became ready.
- `<data-dir>/logs/<id>/last.log`: the log of the current or last run, at most 5 MB.
- `App` fields: `state`, `message`, `exitCode`, `lastLines` (last 50 lines of a failed run),
  `commit`, `update`, `opensWithSignIn` ([open-sign-in.md](open-sign-in.md)), and `runMode`,
  `desktop` and `desktopAvailable` ([desktop-apps.md](desktop-apps.md)).
- API: `POST /api/apps/{id}/start|stop|restart` (202), `GET|DELETE /api/apps/{id}/logs`,
  `GET /api/apps/{id}/runs`, `GET /api/tools`.
- SSE: `app-status` for every state change; `log {id, lines, reset}` every 100 ms for apps whose
  log is open (`/events?logs=<id>`), starting with a snapshot.

## Code map

- [server/internal/proc](../../server/internal/proc) - `Start` in a process group (Unix,
  `Setpgid`, Linux `Pdeathsig`) or a Job Object (Windows: created suspended, assigned, resumed
  with `NtResumeProcess`), `Process.Stop` (SIGTERM or CTRL_BREAK, 10 s, then kill the group or
  job; for a `GUI` program on Windows WM_CLOSE to its app windows first, CTRL_BREAK when it has none), `StartTime`, `Alive`, `StopGroup`, `PortHolder`.
- [server/internal/tools/tools.go](../../server/internal/tools/tools.go) - cached tool versions,
  `Check` against `requires`, detected again once when a check fails.
- [server/internal/supervisor/lifecycle.go](../../server/internal/supervisor/lifecycle.go) -
  `Start`, `Stop`, `Restart`, `StopAll`, `launch`, `spawn`, `health`, `finish`.
- [server/internal/supervisor/logs.go](../../server/internal/supervisor/logs.go) - `lineSink`
  (8 KiB cut, token scrub) and `logBuffer` (5,000-line ring, last.log, pending SSE lines).
- [server/internal/supervisor/runtime.go](../../server/internal/supervisor/runtime.go) - views,
  `Logs`, `LogSnapshot`, `ClearLogs`, `Runs`, `Tools`, `Route`, orphans.
- [server/internal/api/handlers_run.go](../../server/internal/api/handlers_run.go) - endpoints.
- [server/internal/testutil/testapp](../../server/internal/testutil/testapp) - the app the tests
  run.
- [web/src/screens/AppCard.tsx](../../web/src/screens/AppCard.tsx),
  [AppDrawer.tsx](../../web/src/screens/AppDrawer.tsx) and
  [Home.tsx](../../web/src/screens/Home.tsx) - actions, live log, runs.

## Key flows

1. Start: the page opens an empty tab inside the click, posts start, then points the tab at
   `http://<id>.localhost:4300`. For an app with its own sign-in link (`opensWithSignIn`) it points
   the tab at `/api/apps/<id>/open` instead ([open-sign-in.md](open-sign-in.md)), which shows the
   same "Starting" page and then redirects to the sign-in link.
2. `Manager.begin` refuses unless the app is approved, valid, unique and stopped or failed; sets
   `updating` and returns 202.
   An app whose manifest names an installed desktop build for this OS, found on disk, makes a desktop
   run instead: no update, no tool check, no git, and no tab opened by the page. See
   [desktop-apps.md](desktop-apps.md); the steps below describe a source run.
3. `prepare` runs the update ([updating.md](updating.md)); `launch` checks approval again, runs `Tools.Check`, reads the head commit, then `spawn` picks
   the port (a free one, or the manifest port, failing with the holder named when it is taken),
   starts the command with `--port N --no-browser` (a desktop run starts the installed program with
   `--port N` only), `HOMEBASE=1`, `HOMEBASE_URL`, and the run's own
   `HOMEBASE_HUB_URL` and `HOMEBASE_HUB_TOKEN` ([notifications.md](notifications.md)), and stores
   the run.
4. `health` sends `GET http://127.0.0.1:<port><health>` every second (2 s timeout) until a status
   below 500, then stops checking: state `running`, run marked ready, `last_good_commit` stored.
   After 10 minutes the start fails and the process tree is stopped.
5. The process ends: the run gets its exit code; a stop gives `stopped`; exit 0 gives `stopped`
   with the code; anything else `failed` with the last 50 lines. A desktop run that ends before its
   first health answer with code 75 or 0 is the "already open" handoff: `failed` with "<name> is
   already open without HomeBase. Close it, then start it here so it gets notifications." and is not
   retried ([desktop-apps.md](desktop-apps.md)). A proxied app that ended before it
   was ready because another program took its port starts once more on a new port.
6. Stop: `stopping`, then `Process.Stop`; a start still updating or checking tools is cancelled.
   Git writes of the update (`FastForward`, `Checkout`, `CheckoutDetach`) run on a context that
   Stop does not cancel, so git is never killed mid-write and leaves no `index.lock`; the start
   ends as stopped right after the write. A fetch is cancelled at once.

## Outside calls

None. Tool versions run local commands once per HomeBase run.

## Rules and invariants

- Only `proc` and `supervisor` start or stop app processes; commands run without a shell.
- Nothing runs unless the stored approval matches the current fingerprint, checked at the click
  and again right before the process starts.
- The app's environment never carries `HOMEBASE_*` variables from outside, so a git token can never
  reach it. The only HomeBase secret an app gets is its own hub token, which `spawn` issues and
  `finish` revokes (also before a retry on a new port) and which lives in memory only.
- The supervisor tells its `Observer` (the notification hub) when a run becomes ready and when it
  ends, after releasing its lock; the observer only queues work.
- Health checks run at most once per second per starting app and stop once it is up.
- Log lines are scrubbed of token shapes before they are kept, written or sent; they are sent only
  to tabs that opened that app's log. A tab's first log frame is a snapshot that also takes the
  unsent lines, so they are not sent twice.
- `events.Hub.Subscribe` builds snapshots without holding the hub lock (the snapshot takes the
  manager's lock, and the manager publishes while holding it). The subscriber is registered first
  and holds live frames until the snapshot is queued, so order is replay, snapshot, live. A line
  published just before the snapshot may appear in both; the snapshot resets the panel.
- A run keeps the manifest that started it. A folder whose `homebase.json` changes or breaks while
  the app runs does not affect the run; Stop, Route, logs and quit find a busy app by its run,
  before any other folder that claims its id. `StopAll` goes by runs, so no app is left running at
  quit. The folder's new entry is applied at once (the update flow depends on it) and governs the
  next start.

- A run may be an install run (`--install-update`, desktop apps that opt in): no port, no health check,
  no hub token, Stop and Restart refused with `ErrInstalling` while it lasts, and `proc` waits for the
  whole tree. [desktop-apps.md](desktop-apps.md) has the flow.

## Tests

- [server/internal/proc/proc_test.go](../../server/internal/proc/proc_test.go)
- [server/internal/tools/tools_test.go](../../server/internal/tools/tools_test.go)
- [server/internal/supervisor/lifecycle_test.go](../../server/internal/supervisor/lifecycle_test.go)
- [server/internal/supervisor/desktop_test.go](../../server/internal/supervisor/desktop_test.go) -
  also the already-open handoff and the stored run mode
- [server/internal/supervisor/hub_test.go](../../server/internal/supervisor/hub_test.go)
- [server/internal/supervisor/logs_test.go](../../server/internal/supervisor/logs_test.go)
- [server/internal/api/apps_test.go](../../server/internal/api/apps_test.go)
- [web/src/screens/Run.test.tsx](../../web/src/screens/Run.test.tsx)
- [e2e/specs/run.spec.ts](../../e2e/specs/run.spec.ts) - drop, review, start, stop and start again
  with the app's browser data kept.
