# App shell, launch and session

Status: Built. PRD: [5.8](../PRD.md#58-addresses-and-proxy). Spec: [4](../TECH_SPEC.md#4-running-homebase), [14](../TECH_SPEC.md#14-frontend). Related: [security.md](security.md).

## Purpose

Starts HomeBase with one command, opens the page at `http://homebase.localhost:4300` and signs the
browser in with a one-time launch token. The page is a Vite + React build embedded in the binary.

## Data model

- `launch.token` in the data dir (0600): `{port, token}`, the newest launch token, rotated every
  60 s and after use.
- `sessions` table: SHA-256 of each session id, created, last issued and expiry times.
- Vault item `session.key`: the cookie signing key.
- `logs/homebase.log` in the data dir (0600): the JSON log, also written to stdout; at 5 MB it
  moves to `homebase.log.1` (see [start-at-login.md](start-at-login.md)).
- API: `POST /api/session {launchToken}` sets `hb_session`; `GET /api/session` returns
  `{csrf, version}`.

## Code map

- [scripts/start.mjs](../../scripts/start.mjs) - checks Go and Node, rebuilds when the source hash
  changed, runs `bin/homebase`. `start.sh`, `start.command` and `start.cmd` call it. The binary
  is a console program on every system, so Ctrl+C in the terminal reaches it; a `-H windowsgui`
  build was weighed and not shipped (see [start-at-login.md](start-at-login.md)).
- [server/cmd/homebase/main.go](../../server/cmd/homebase/main.go) - flags (including
  `--no-tray`, see [tray.md](tray.md)) and the `git-askpass` subcommand.
- [server/cmd/homebase/run.go](../../server/cmd/homebase/run.go) - start order, single instance,
  shutdown, the log file next to stdout.
- [server/internal/auth/launch.go](../../server/internal/auth/launch.go) and
  [session.go](../../server/internal/auth/session.go) - launch tokens and signed sessions.
- [server/web.go](../../server/web.go) and
  [server/internal/api/static.go](../../server/internal/api/static.go) - embedded page.
- [web/src/App.tsx](../../web/src/App.tsx) - opens the session, then renders Home.
- [web/src/api/client.ts](../../web/src/api/client.ts) - the only `fetch`, CSRF header, ETag cache.
- [web/src/theme/tokens.css](../../web/src/theme/tokens.css) and [web/src/ui](../../web/src/ui) -
  every visual value and the presentational components.

## Key flows

1. `scripts/start.*` runs `start.mjs`, which builds when needed and runs `bin/homebase`.
2. `run` prepares the data dir, takes `homebase.lock`, opens `logs/homebase.log`, opens secrets and SQLite, binds
   `127.0.0.1:4300`, writes `launch.token` and opens
   `http://homebase.localhost:4300/auth/launch#t=<token>`.
3. The page reads the fragment, posts it to `POST /api/session`, removes it from the address bar,
   then reads `GET /api/session` for the CSRF token.
4. A second start finds the lock taken, reads `launch.token` and opens the browser on the running
   instance. It shows no tray icon.
5. Unless `--no-tray` is given, the running instance shows a tray icon ([tray.md](tray.md)); `run`
   starts on a goroutine so the tray can own the main thread.

## Outside calls

None.

## Rules and invariants

- The port is fixed at 4300. A busy port stops HomeBase with a message; it never moves.
- The launch token travels in the URL fragment only, so it never reaches a server log.
- Data dir mode 0700, private files 0600 (ACL checked on Windows).
- The page holds no token besides the CSRF token, in memory.
- Sessions slide for 30 days and end 14 days after creation at the latest, as in PRDashboards.

## Tests

- [server/internal/auth/launch_test.go](../../server/internal/auth/launch_test.go),
  [session_test.go](../../server/internal/auth/session_test.go).
- [server/cmd/homebase/main_test.go](../../server/cmd/homebase/main_test.go) - flags and askpass.
- [server/internal/api/api_test.go](../../server/internal/api/api_test.go) - session flow.
