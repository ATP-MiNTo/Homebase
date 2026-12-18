# HomeBase: Technical Specification

Status: draft
Last updated: 2026-12-06
Requirements: [PRD.md](PRD.md). App protocol: [app-protocol.md](app-protocol.md).

This spec is the implementation contract for v1. Where it differs from the PRD, the PRD decisions
log is updated to match. Feature docs in `docs/features/` are written with each feature and become
the source of truth for it once built.

## 1. Summary

A single Go binary that runs on the owner's machine, binds `127.0.0.1:4300` only, and serves:

- the HomeBase page, a Vite + React static build embedded with `go:embed`, at
  `http://homebase.localhost:4300`
- a JSON API and a Server-Sent Events stream on the same origin
- a reverse proxy that routes `http://<id>.localhost:4300` to each running app

The backend owns every secret, every git command and every process. The browser holds no token and
can only ask the backend for a fixed set of named operations. As in PRDashboards, the browser and
the backend are treated as if they were on different machines (section 11).

## 2. Stack

| Layer | Choice | Notes |
|---|---|---|
| Backend language | Go 1.26+ (toolchain 1.27.5) | Single binary, `net/http` with Go 1.22+ routing patterns |
| HTTP router | `net/http` `ServeMux` | No framework. Middleware in `internal/api/mw`, copied from PRDashboards |
| API contract | OpenAPI 3.0.3 in `api/openapi.yaml` | Go server interface via `oapi-codegen` (pinned as a `tool`), TS types via `openapi-typescript`. Generated code is committed; `pnpm gen` regenerates it |
| Proxy | `net/http/httputil.ReverseProxy` | Websockets pass through (`Upgrade` handled by the standard library) |
| Folder watching | `github.com/fsnotify/fsnotify` | Apps folder and each app root, not recursive |
| Git | The `git` CLI through `os/exec` | Uses the owner's own git config, credentials, SSH keys and LFS. No go-git |
| Storage | SQLite via `modernc.org/sqlite` | Pure Go, no cgo. WAL. Embedded migrations. Same pattern as PRDashboards |
| Secrets | `github.com/zalando/go-keyring` | Keychain holds one key that seals `vault.enc`; passphrase file fallback. Copied from PRDashboards `internal/secrets` |
| Single instance | `github.com/gofrs/flock` | Lock file in the data dir |
| Frontend | Vite 8, React 19, TypeScript | Static build, embedded. No server rendering |
| Frontend data | TanStack Query 5 | SSE pushes invalidations and log lines |
| Frontend styling | CSS Modules + CSS custom properties | All visual values are tokens (section 14.2) so a redesign touches tokens and `ui/` only |
| Package manager | pnpm 10 (web), Go modules (server) | Lockfiles committed, versions pinned |
| Tests | Go `testing` + `-race`, Vitest + Testing Library, Playwright | Section 15 |

Node 22 is needed to build the page only, not at runtime.

## 3. Repository layout

```text
api/openapi.yaml              API contract (source of truth)
api/oapi-codegen.yaml         oapi-codegen settings
api/hub-openapi.yaml          Notification hub API for apps (machine to machine), with hub-oapi-codegen.yaml
go.work                       Workspace file, `use ./server`
server/                       Go module github.com/ATP-MiNTo/HomeBase/server
  cmd/homebase/               main: flags, wiring, browser launch, `git-askpass` subcommand
  internal/api/               handlers, static page server, generated code (gen/), middleware (mw/)
  internal/auth/              GitHub sign-in, PAT entry, sessions, launch tokens (from PRDashboards)
  internal/secrets/           keychain-keyed vault and passphrase fallback (from PRDashboards)
  internal/netguard/          outbound host allowlist transport (from PRDashboards)
  internal/logging/           redacting slog handler (from PRDashboards), rotating log file
  internal/store/             SQLite access, migrations/, typed queries
  internal/manifest/          homebase.json parsing and validation (pure)
  internal/approval/          start command fingerprint and approval check (pure)
  internal/update/            update decision from git state (pure)
  internal/proxyrules/        Host, Origin and Location rewriting (pure)
  internal/hubrules/          notification envelope, who may notify whom, retry schedule, signature (pure)
  internal/hub/               notification hub: per-run tokens, /hub/v1 API, delivery to webhooks
  internal/registry/          apps folder watcher, discovery, in-memory app list
  internal/gitops/            git commands: fetch, status, fast-forward, checkout, clone
  internal/supervisor/        app lifecycle: tool check, port, start, health, logs, stop
  internal/proc/              process groups: proc_unix.go, proc_windows.go
  internal/proxy/             reverse proxy for <id>.localhost:4300
  internal/tools/             required tool detection and version compare
  internal/github/            repository listing for Add from GitHub
  internal/events/            SSE hub
  internal/autostart/         login item: LaunchAgent, XDG autostart entry, Run key value
  internal/tray/              tray icon: menu model, controller, systray adapter (build tag notray: none)
  internal/fake/              fake GitHub and test app (build tag e2e only)
  web.go                      go:embed of web/
  web/                        go:embed target, filled by the web build (only .gitkeep committed)
web/                          Vite + React app
  src/theme/                  tokens.css (every colour, size, radius, font, shadow, motion)
  src/ui/                     presentational components; use tokens only
  src/screens/                Home, AppDetail, AddFromGitHub, Settings; use ui/ and api/ only
  src/api/                    generated types, typed fetch client, query hooks, SSE client
e2e/                          Playwright specs (boundary flows only)
scripts/                      start.sh, start.command, start.cmd and check scripts
docs/                         PRD, TECH_SPEC, app-protocol, architecture, features/
VERSION, CHANGELOG.md, CLAUDE.md
```

Boundaries:

- `manifest`, `approval`, `update`, `proxyrules` and `hubrules` are pure: no network, no file
  system, no processes, no clock. They carry the 90% coverage gate.
- Only `gitops` runs git. Only `supervisor` and `proc` start or stop app processes. Only `store`
  touches SQLite. Only `auth` and `github` make outbound HTTP calls, through `netguard`, and `hub`
  calls the loopback port of apps HomeBase started (11.5): webhooks, and the `open` path of apps
  with their own sign-in link ([open-sign-in.md](features/open-sign-in.md)).
- `web/src/screens` never call `fetch` and never hold business rules. `web/src/ui` never imports
  from `api/`.

## 4. Running HomeBase

### 4.1 Launch scripts

`scripts/start.sh`, `start.command` and `start.cmd`, following PRDashboards' scripts:

1. Check that Go and Node match `server/go.mod` and `.nvmrc`; stop with a clear message if not.
2. Rebuild only when a hash of `web/`, `server/`, `api/` and the lockfiles changed
   (`.build-hash`): `pnpm install --frozen-lockfile`, `pnpm -C web build`, copy `web/dist` to
   `server/web`, `go build -trimpath -ldflags "-X main.version=$VERSION" -o bin/homebase`.
3. Run `bin/homebase` with the script's arguments.

The binary is a console program on every system; a `-H windowsgui` build would stop Ctrl+C from
reaching it (see [features/start-at-login.md](features/start-at-login.md)).

The scripts never run git.

### 4.2 Binary

```text
homebase [--data-dir ~/.homebase] [--apps-dir DIR] [--no-browser] [--no-tray]
homebase git-askpass <prompt>     # internal, used by git (section 7.5)
homebase --fake ...               # e2e build only (`-tags e2e`)
```

- Listens on `127.0.0.1:4300` only. The port is fixed and has no flag: every app's browser data is
  tied to it. A busy port exits with a message naming the holder where the OS allows (section 8.7).
- Single instance: exclusive lock on `<data-dir>/homebase.lock`. A second start reads
  `<data-dir>/launch.token`, opens the browser on a fresh launch URL, and exits.
- Data dir mode 0700; every file in it 0600, checked at start as in PRDashboards.
- Start order: data dir, mode check, lock, secrets, SQLite, bind port, orphan scan (8.8), apps
  folder scan, open browser.
- Shutdown on SIGINT, SIGTERM, Windows console close, or `POST /api/quit`: stop every running app
  (8.6), close the database, remove `launch.token`.
- Tray icon ([features/tray.md](features/tray.md)): unless `--no-tray` is given or the binary is
  built with `-tags notray` (or on macOS without cgo), the main goroutine runs the tray's event
  loop on the main OS thread and `run` runs on another goroutine. `run` reports the data dir lock
  before the tray starts, so a second instance shows none. When `run` returns the tray quits and
  the process exits with run's code; when the tray ends, `run` is cancelled. Tray Quit takes the
  same path as `POST /api/quit`. The tray is `fyne.io/systray`: no C compiler on Windows and
  Linux, cgo on macOS.
- Logs go to stdout and to `<data-dir>/logs/homebase.log` as JSON, through the redacting handler.
  The file is 0600, opened after the lock, and capped at 5 MB with one rotation to
  `homebase.log.1`, at open and when a line would cross the cap.
- Start at login ([features/start-at-login.md](features/start-at-login.md)): the Settings toggle
  writes a login item (`internal/autostart`) that runs this binary with `--no-browser`, plus
  `--data-dir` and `--apps-dir` when they were given. It is the only record; there is no database
  row.

### 4.3 Launch token and session

Copied from PRDashboards: a one-time 256-bit launch token in `launch.token` (0600), rotated every
60 s and after use. The browser opens `http://homebase.localhost:4300/auth/launch#t=<token>`; the
page posts it to `POST /api/session` and receives the session cookie (11.3).

## 5. Apps folder and manifest

### 5.1 Discovery

- Apps folder: `settings.apps_dir`. Until one is saved the default is `--apps-dir`, which the start
  scripts set to `<repo>/Connector`; without the flag it is `~/HomeBase/apps`. Created on first start.
- `registry` watches the apps folder (create, remove, rename) and each app root (for
  `homebase.json` changes only). Folders starting with `.` are ignored; clones in progress live in
  `.homebase-tmp/`.
- Events are debounced per folder for 1 s. Then the folder is read once: `.git` present,
  `homebase.json` present, manifest parsed and validated, origin URL read with
  `git config --get remote.origin.url`.
- The app list lives in memory and is the only source for `GET /api/apps`. A change bumps a
  version number and sends the SSE event `apps`.
- A full rescan runs at start and when `apps_dir` changes. fsnotify overflow also triggers a rescan.

### 5.2 Manifest validation

`internal/manifest` decodes with `DisallowUnknownFields`, max 16 KiB, one JSON value, then checks:

| Field | Rule |
|---|---|
| `protocol` | Exactly `1` |
| `id` | `^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$`, not `homebase` |
| `name` | 1 to 60 characters, no control characters |
| `branch` | Valid git ref name (`git check-ref-format --branch` rules, implemented in Go) |
| `start.unix`, `start.windows` | 1 to 32 strings, each 1 to 512 characters, no control or Unicode format (Cf) characters. First item is the program |
| `health` | Starts with `/`, no `//`, max 256 characters. Default `/` |
| `requires` | Keys from `git`, `go`, `node`, `pnpm`; values `>=X`, `>=X.Y` or `>=X.Y.Z` |
| `port` | Integer 1024 to 65535, not 4300 |
| `notifications` | Optional object, additive to protocol 1: `accepts` 1 to 32 unique types (`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`, at most 64 characters), `webhook` a path under the `health` rules, `from` 1 to 64 app ids or exactly `["*"]`. All three required inside it. Code `manifest_bad_notifications` with the exact key, such as `notifications.from[1]` |

Errors carry the field path and a code (`manifest_unknown_field`, `manifest_bad_id`, ...).

### 5.3 States

`not_set_up` (no manifest), `invalid` (manifest error), `duplicate_id`, `needs_approval`,
`stopped`, `updating`, `building`, `running`, `stopping`, `failed`. Only `stopped` and `failed`
accept Start.

## 6. Approval

- Fingerprint: SHA-256 over the canonical JSON of `{id, folder, origin URL, start command for this
  OS, port}` and, when the manifest has one, its `notifications` block. Computed by
  `internal/approval`; without the block the value is the same as before it existed.
- `apps.approved_fingerprint` stores the fingerprint the owner approved. Start is refused with
  `approval_required` when the current fingerprint differs.
- After an update (7.3) the manifest is read again; a changed fingerprint moves the app to
  `needs_approval` and the start stops there.
- An `id` change is treated as a new app; the page warns that its address and browser data change.

## 7. Git

All commands run as `git -C <app dir> ...` without a shell, with `GIT_TERMINAL_PROMPT=0`,
`LC_ALL=C` and a timeout (fetch and clone 5 min, others 30 s).

### 7.1 Reading state

| Fact | Command |
|---|---|
| Clean tree | `git status --porcelain=v1 -z --untracked-files=normal`, empty output |
| Current branch | `git symbolic-ref --quiet --short HEAD` (fails when detached) |
| Head commit | `git rev-parse HEAD` |
| Ahead and behind | `git rev-list --left-right --count HEAD...origin/<branch>` |

### 7.2 Update decision

`internal/update.Decide(state) Outcome` is pure. Inputs: fetch error kind, clean, current branch,
detached head, head commit, the stored rollback commit, ahead count, behind count. Outcomes:

| Situation | Outcome |
|---|---|
| Fetch failed | `skip: offline` (network), `skip: no_access`, `skip: blocked` (SSH origin refused by HomeBase's hardened fetch) or `skip: fetch_failed` (any other git failure) |
| Local changes | `skip: local_changes` |
| Detached at the stored rollback commit, tree clean | `return_to_branch`, then fast-forward |
| Detached elsewhere, or on another branch | `skip: other_branch` |
| Behind 0 | `up_to_date` |
| Ahead > 0 and behind > 0 | `skip: diverged` |
| Ahead 0, behind > 0 | `fast_forward` |

`fast_forward` runs `git merge --ff-only origin/<branch>`. `return_to_branch` runs
`git checkout <branch>` and is the only branch change HomeBase ever makes. Nothing stashes, resets,
cleans or force-updates.

### 7.3 Start sequence

1. `git fetch --no-tags origin <branch>`.
2. Read state (7.1), decide (7.2), apply.
3. Read `homebase.json` again; check approval (section 6).
4. Hand over to the supervisor (8).

The outcome and reason are stored on the run and shown on the app card.

### 7.4 Rollback

- After a run reaches `running`, its commit is stored as `apps.last_good_commit`.
- If a start after a fast-forward ends `failed`, the page offers "Run last working version":
  require a clean tree, `git checkout --detach <last_good_commit>`, store it as
  `apps.rollback_commit`, start.
- The next start with a clean tree takes the `return_to_branch` path.

### 7.5 Credentials

- By default git uses the owner's own credentials (SSH agent, credential manager, `gh`).
- When signed in to GitHub and the origin is `https://github.com/...`, HomeBase adds, for that one
  command only: `-c credential.helper=` (so the token is never saved by a credential helper),
  `GIT_ASKPASS=<path to homebase> git-askpass`, and the token in the child's environment as
  `HOMEBASE_GIT_TOKEN`. The askpass subcommand answers `x-access-token` for the username prompt and
  the token for the password prompt, and nothing for any other prompt.
- The token is never put in a URL, an argument, git config, a log or the app's environment.

### 7.6 Clone

`POST /api/clone {owner, repo}`:

1. Target `<apps_dir>/<repo>`; refuse with `folder_exists` if it exists.
2. `git clone --no-tags https://github.com/<owner>/<repo>.git <apps_dir>/.homebase-tmp/<random>`
   with the credentials of 7.5.
3. On success rename into place; discovery picks it up. On failure delete the temp folder.

One clone at a time. Progress (git's `--progress` lines) streams as the SSE event `clone`.

## 8. Running apps

### 8.1 Tool check

`internal/tools` runs `git --version`, `go version`, `node --version` and `pnpm --version` at most
once per HomeBase run, caches the result, and runs a tool again only when a start fails its
`requires` check. Missing or old tools fail the start with `tool_missing` or `tool_too_old`,
naming the tool, the needed and the found version, and an install link.

### 8.2 Ports

- Proxied app: bind `127.0.0.1:0`, read the port, close, pass it to the app. If the app exits
  before it is ready and the port is in use by another process, retry once with a new port.
- App with `port` in its manifest: check the port is free; if not, fail with `port_busy` and the
  holder (8.7). Never another port.

### 8.3 Process start

- Command: the manifest's start for the OS, plus `--port <port> --no-browser`. Working directory:
  the app root. No shell.
- Environment: HomeBase's own environment, minus `HOMEBASE_GIT_TOKEN` and any variable starting
  with `HOMEBASE_` from outside, plus `HOMEBASE=1`,
  `HOMEBASE_URL=http://<id>.localhost:4300` (or `http://127.0.0.1:<port>` for a direct port),
  and the run's own `HOMEBASE_HUB_URL=http://127.0.0.1:4300/hub/v1` and `HOMEBASE_HUB_TOKEN`
  (11.5). The GitHub token never reaches an app; the hub token is the only HomeBase secret it gets.
- Unix: `Setpgid: true`, so the app and its children share one process group. Linux also sets
  `Pdeathsig: SIGTERM` on the direct child. The install run of a desktop app (`proc.Spec.Install`)
  has no `Pdeathsig`.
- Windows: the child starts with `CREATE_SUSPENDED | CREATE_NEW_PROCESS_GROUP`, is assigned to a Job
  Object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, then resumed (`NtResumeProcess`), so no child
  can start outside the job. If HomeBase dies, Windows ends the whole
  tree. The one exception is the install run of a desktop app (`--install-update`, see
  [features/desktop-apps.md](features/desktop-apps.md)): its job has no `KILL_ON_JOB_CLOSE`, is kept
  until the tree is empty and reports `JOB_OBJECT_MSG_ACTIVE_PROCESS_ZERO` on a completion port.
- The run is stored (`runs` table) with pid, process group or job, port and commit before the
  health check starts.

### 8.4 Health

`GET http://127.0.0.1:<port><health>` once per second, 2 s timeout each, until a status below 500.
First-build limit 10 minutes. On success: state `running`, `last_good_commit` stored, SSE
`app-status`, and the page opens the app's address in a new tab. For an app with an `open` path
in `homebase.json`, the tab goes to `GET /api/apps/<id>/open`, which asks the app for its sign-in
link and redirects there ([open-sign-in.md](features/open-sign-in.md)).

### 8.5 Logs

- stdout and stderr are read line by line (lines over 8 KiB are cut and marked) into a ring buffer
  of 5,000 lines per app, and written to `<data-dir>/logs/<id>/last.log`, capped at 5 MB.
- Lines go to the page over SSE in batches every 100 ms, only for apps whose log panel is open.
- Logs pass through the redacting handler before they are stored or sent.

### 8.6 Stop

- Unix: `SIGTERM` to the process group, wait 10 s, then `SIGKILL` to the group.
- Windows: `CTRL_BREAK_EVENT` to the process group, wait 10 s, then `TerminateJobObject`.
- Several apps stop in parallel. The run ends with its exit code; SSE `app-status`.
- An app that exits on its own is `failed` (non-zero) or `stopped` (zero), with its last 50 log
  lines on the card.

### 8.7 Port holder

Best effort, for messages only: `lsof -nP -iTCP:<port> -sTCP:LISTEN` on macOS, `/proc/net/tcp`
and `/proc/<pid>/comm` on Linux, `GetExtendedTcpTable` and the process name on Windows.

### 8.8 Orphans

At start, every run without an end time is checked: if its pid is alive and its start time matches
the stored one, it is listed as an orphan. The page offers "Stop leftover apps" (8.6). Runs whose
process is gone are closed with exit code unknown.

## 9. Proxy

### 9.1 Routing

- Requests with Host `homebase.localhost:4300` go to the HomeBase page, API and events.
- Requests with Host `<id>.localhost:4300` go to the proxy, only when `<id>` is an approved,
  proxied app in state `running`. Otherwise the proxy answers a small HomeBase page: "Not running"
  with a Start link to HomeBase, or `404` for an unknown id. No other target is ever possible.
- Requests with Host `127.0.0.1:4300` are allowed only for `/auth/launch`, `POST /api/session` and
  `GET /oauth/github/callback` (10.1). Everything else gets `421`.

### 9.2 Rewriting

`internal/proxyrules` (pure) turns the browser's request into the app's request and back:

| Header | Browser → app | App → browser |
|---|---|---|
| `Host` | `127.0.0.1:<port>` | n/a |
| `X-Forwarded-Host` | `<id>.localhost:4300` | n/a |
| `X-Forwarded-Proto` | `http` | n/a |
| `Origin` | `http://<id>.localhost:4300` becomes `http://127.0.0.1:<port>`; any other value unchanged | n/a |
| `Referer` | Same mapping as `Origin`, for the scheme, host and port only | n/a |
| `Location` | n/a | `http://127.0.0.1:<port>/...` and `http://localhost:<port>/...` become `http://<id>.localhost:4300/...`; others unchanged |
| `Set-Cookie` | n/a | A `Domain` attribute is removed, so the cookie stays on `<id>.localhost` |
| `Cookie` | The HomeBase session cookie is never present (host-only on `homebase.localhost`); passed as is | n/a |

Apps keep their own strict Host and Origin checks unchanged.

### 9.3 Transport

- Websockets pass through. Upstream connect timeout 5 s; no total timeout (streams and websockets).
- Response bodies are streamed (`FlushInterval: -1`), never buffered.
- Upstream errors answer `502` with the HomeBase "Not running" page and a log line.

## 10. GitHub sign-in

### 10.1 Flow

Copied from PRDashboards `internal/auth` (5.2 and 5.4 of its spec): a GitHub App with user access
tokens, authorization code flow with `state` and PKCE S256, token refresh with rotation, and a
personal access token as fallback.

- HomeBase has its own GitHub App, client ID and secret, entered once on `/setup` and kept in the
  vault.
- App permissions: Contents read, Metadata read. Nothing else.
- Callback URL to register: `http://127.0.0.1:4300/oauth/github/callback`. The callback is
  cookie-less: it checks the shape of `code`, `state` and `error` and answers `303` to
  `http://homebase.localhost:4300/oauth/finish/?...`, where the page posts them to
  `POST /api/oauth/complete` with the session. Same split as PRDashboards.

### 10.2 Repository list

- GitHub App token: `GET /user/installations`, then
  `GET /user/installations/{id}/repositories?per_page=100` for each installation, paginated.
- PAT: `GET /user/repos?per_page=100&affiliation=owner,collaborator,organization_member`,
  paginated.
- The merged list is cached in memory for 5 minutes and filtered on the server by `q`. Opening
  "Add from GitHub" twice within 5 minutes makes no call. "Refresh" bypasses the cache.

## 11. Security

### 11.1 Principle

As in PRDashboards: loopback is not trust. Every request is authenticated, every input validated.
Additionally, HomeBase runs code from repositories, so nothing in an app folder runs before
approval.

### 11.2 Threat model

| Threat | Example | Control |
|---|---|---|
| Other devices | Café Wi-Fi | Bind `127.0.0.1` only |
| Malicious website | A page posts to `homebase.localhost:4300/api/apps/x/start` | `SameSite=Strict` host-only session cookie, exact Origin, `Sec-Fetch-Site`, CSRF header, no CORS |
| A proxied app's page | `illusion.localhost:4300` script calls HomeBase's API | Different origin: Origin must equal `http://homebase.localhost:4300`; the session cookie is host-only and never sent to app hosts |
| DNS rebinding | `evil.example` resolves to 127.0.0.1 | Host allowlist (9.1) |
| Untrusted repository code | A cloned repo's start command | Approval of the exact fingerprint (section 6); no shell |
| Changed start command after update | A pull changes `homebase.json` | Fingerprint changes, approval needed again |
| Token theft | Logs, git config, app environment | Vault only; askpass per command; `credential.helper=` empty; env stripped for apps (an app gets only its own hub token); redacting logs |
| A page calls the hub | A website posts to `127.0.0.1:4300/hub/v1/messages` | Bearer token a page does not have; any request with `Origin` or `Sec-Fetch-Site` is refused; Host must be `127.0.0.1:4300` |
| An app impersonates or floods another | App A sends as app B, or fills B's queue | `from` comes from the token, never the body; receiver's approved allow-list; per-app rate limit; 500 queued per receiver |
| Open proxy | `?target=` tricks | No target from the request: only approved ids map to ports HomeBase picked |
| Path tricks in clone | `owner` or `repo` with `../` | Both validated against GitHub's name rules before use; target path checked to stay inside `apps_dir` |
| Supply chain | Compromised dependency | Pinned versions, lockfiles, `govulncheck`, `pnpm audit` |

Out of scope: malware running as the same OS user.

### 11.3 Sessions and request checks

Copied from PRDashboards 8.3 and 8.4, with these values:

- Cookie `hb_session`, host-only on `homebase.localhost`, `HttpOnly`, `SameSite=Strict`, 30 days
  sliding. CSRF header `X-HB-CSRF`.
- Host allowlist: `homebase.localhost:4300`; `127.0.0.1:4300` for the three routes in 9.1.
- Origin for non-GET: exactly `http://homebase.localhost:4300` (or `http://127.0.0.1:4300` for
  `POST /api/session`).
- Write rate limit 30 per minute per session; `POST /api/session` 10 per minute.
- JSON bodies max 64 KiB, validated against the OpenAPI schema with `additionalProperties: false`.

Proxied requests skip these checks; they belong to the app.

### 11.4 Response headers

On HomeBase's own responses (not proxied ones):

```text
Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self';
  img-src 'self' data: https://avatars.githubusercontent.com; font-src 'self'; connect-src 'self';
  frame-ancestors 'none'; base-uri 'none'; form-action 'self'
X-Content-Type-Options: nosniff
Referrer-Policy: no-referrer
Cross-Origin-Opener-Policy: same-origin
Cross-Origin-Resource-Policy: same-origin
Cache-Control: no-store            (on /api/* and /events)
```

The Vite build emits no inline scripts (`build.modulePreload.polyfill: false`), so no hashes are
needed. A build check fails if `dist/index.html` contains an inline script.

### 11.5 Outbound calls

`netguard` allows `api.github.com` and `github.com` only, TLS 1.2+, 10 s connect, 30 s total. Git
makes its own connections and is not routed through `netguard`.

The notification hub (`internal/hub`) is the one other caller. It posts only to
`http://127.0.0.1:<port><webhook>` of a running, approved app (and, when the owner opens an app
that declares `open`, `POST http://127.0.0.1:<port><open>` with the same signature): the port is the one HomeBase gave
the run and the path comes from the approved `homebase.json`, never from a request. No proxy, no
redirects, 5 s per call. Each run of an app gets its own 32-byte token, in memory only; the hub
signs what it sends to the app with it (`X-HomeBase-Signature`) and accepts it as the app's
`Authorization: Bearer`. `/hub/v1` is on the loopback Host only, refuses `Origin` and
`Sec-Fetch-Site`, and has its own chain (token, per-app rate limit 10/s burst 30, 64 KiB body,
schema from `api/hub-openapi.yaml`). See [features/notifications.md](features/notifications.md) and
[notifications-protocol.md](notifications-protocol.md).

## 12. Storage

### 12.1 Secrets

PRDashboards' vault: keychain service `homebase`, item `vault.key`; `vault.enc` in the data dir.
Items: `github.oauth.client`, `github.token`, `session.key`.

### 12.2 SQLite schema

WAL, `foreign_keys=ON`, one writer connection, a read-only pool, multi-row changes in one
transaction, no per-row loops.

| Table | Key | Purpose |
|---|---|---|
| `schema_migrations` | `version` | Applied migrations |
| `settings` | `key` | `apps_dir` and other settings as typed JSON |
| `apps` | `folder` | Folder name, `id`, `approved_fingerprint`, `approved_at`, `last_good_commit`, `rollback_commit`, `first_seen_at` |
| `runs` | `id` | `app_folder`, `pid`, `pgid_or_job`, `proc_start_time`, `port`, `commit`, `update_outcome`, `started_at`, `ready_at`, `ended_at`, `exit_code` |
| `notifications` | `id` | Messages between apps: `from_app`, `to_app`, `type`, `priority`, `envelope`, `status` (`queued`, `delivered`), `attempts`, `last_error`, `created_at`, `delivered_at`. Newest 1000 delivered and queued rows up to 7 days kept, at most 500 queued per receiver |
| `sessions` | `id_hash` | As PRDashboards |
| `oauth_states` | `state_hash` | As PRDashboards |

Indexes: `apps(id)`, `runs(app_folder, started_at DESC)`, `runs(ended_at)` (orphan scan),
`notifications(to_app, status, created_at)`, `notifications(status, created_at)`.
`runs` keeps the last 50 rows per app, trimmed in the transaction that inserts a new run.

## 13. API

Source of truth: `api/openapi.yaml`. Errors are `application/problem+json` with a stable `code`.

| Method and path | Purpose |
|---|---|
| `POST /api/session`, `GET /api/session` | Launch token for a session; session info and CSRF token |
| `POST /api/sessions/revoke-all` | Sign out every browser |
| `GET /api/apps` | App list with state, address, last run and update outcome, from memory (ETag) |
| `GET /events` | SSE: `apps`, `app-status`, `log`, `clone`, `notification`. `?logs=<id>,<id>` picks the log streams |
| `POST /api/apps/{id}/approve` | Approve; body carries the fingerprint shown, rejected if it changed |
| `DELETE /api/apps/{id}/approval` | Forget approval |
| `POST /api/apps/{id}/start` | Update (7.3) and start; `202`, progress over SSE |
| `POST /api/apps/{id}/start-last-good` | Rollback start (7.4) |
| `POST /api/apps/{id}/stop`, `POST /api/apps/{id}/restart` | Stop (8.6); restart without an update |
| `GET /api/apps/{id}/logs` | Ring buffer of the current or last run |
| `DELETE /api/apps/{id}/logs` | Clear stored logs |
| `GET /api/apps/{id}/runs` | Last 50 runs |
| `POST /api/apps/{id}/reveal` | Open the folder in the OS file manager |
| `GET /api/orphans`, `POST /api/orphans/stop` | Leftover processes from an earlier run (8.8) |
| `GET /api/tools` | Detected tool versions (8.1) |
| `GET/PUT /api/settings` | Settings and the login item state; changing `apps_dir` triggers a rescan |
| `PUT /api/settings/start-at-login` | Turn the login item on or off; returns its state |
| `GET /api/setup`, `PUT /api/setup/github` | GitHub App client credentials (write only) and callback URL |
| `GET /api/apps/{id}/open` (not in the OpenAPI file: a redirect) | Open an app with its own sign-in link |
| `GET /oauth/github/start`, `GET /oauth/github/callback`, `POST /api/oauth/complete` | Sign-in (10.1) |
| `GET /api/accounts`, `DELETE /api/accounts/github` | Connection state, sign out |
| `PUT /api/github/pat` | Store a personal access token |
| `GET /api/github/repos?q=&refresh=` | Repository list (10.2) |
| `POST /api/clone` | Clone into the apps folder (7.6); `202`, progress over SSE |
| `GET /api/notifications?limit=` | Delivery log of messages between apps, newest first (titles only) |
| `POST /api/quit` | Stop all apps and exit; the page asks first (PRD 5.9) |

The apps' own API is `api/hub-openapi.yaml` on `127.0.0.1:4300/hub/v1`: `GET /receivers`,
`POST /messages`, `GET /inbox`, `POST /inbox/ack`, with bearer-token auth (11.5).

Codes include `approval_required`, `manifest_invalid`, `duplicate_id`, `tool_missing`,
`tool_too_old`, `port_busy`, `local_changes`, `folder_exists`, `not_running`, `busy`.

## 14. Frontend

### 14.1 Screens

- Home: header (HomeBase, Add from GitHub, Settings, Quit), then sections "New, review before
  running", "Apps", "Not set up". Each app card: name, address, status pill, branch, last update
  outcome, Start or Stop, Open, Logs, and "Run last working version" when offered.
- App detail drawer: live log, run history, manifest summary, start command, approval actions,
  Open folder.
- Approval dialog: name, origin URL, branch, the exact start command for this OS, port. Approve or
  cancel.
- Quit dialog: lists running apps. Focus starts on Quit; Enter confirms; Esc or a click on the
  backdrop cancels. Focus is trapped while open and returns to the Quit button on cancel.
- Add from GitHub: search box, list, Clone with progress.
- Settings: apps folder, GitHub setup and sign-in, sign out of all browsers.

### 14.2 Built for redesign

- `src/theme/tokens.css` holds every colour, font, size, spacing step, radius, shadow and motion
  duration as CSS custom properties, with light and dark sets. Nothing else hard-codes a visual
  value; a Stylelint rule fails the build on raw colours or pixel sizes outside `tokens.css`.
- `src/ui/` components (Button, Card, StatusPill, Dialog, Drawer, LogView, ...) take data through
  props and use tokens only.
- `src/screens/` compose `ui/` components and read data through `src/api/` hooks only.
- A redesign changes `tokens.css` and `ui/`; screens, API code and tests of behaviour stay as they
  are.

### 14.3 Behaviour

- One SSE connection. Events: `apps` (list version), `app-status`, `log` (batched lines for open
  log panels), `clone` (progress). Each invalidates or updates the matching query.
- The page reconnects SSE with backoff and refetches the list on reconnect.
- Keyboard: every action is reachable by keyboard; dialogs follow the WAI-ARIA dialog pattern.

## 15. Testing

| Layer | Tool | Scope |
|---|---|---|
| Pure logic | Go table tests | `manifest`, `approval`, `update`, `proxyrules`, `hubrules`. Coverage gate 90% lines |
| Git | Go tests against temporary repositories made with the real `git` | Fetch, every update outcome in 7.2, rollback and return, clone into temp and rename |
| Processes | Go tests with a small test app built by the test | Start, health, logs, stop of a process tree, exit on its own, Windows job kill, orphan detection. Run on all three OS in CI |
| Proxy | Go + `httptest` | Routing, every rewrite in 9.2, websockets, streaming, unknown and stopped ids |
| HTTP layer | Go + `httptest` | Every check in 11.3, passing and failing |
| Notification hub | Go + `httptest` and the test app | Tokens, guards, rate limit, receivers, delivery and signature, retries, inbox and ack, broadcast, allow-list, flush on running |
| Store | Go with a temp SQLite file | Migrations from empty, run trimming |
| UI | Vitest + Testing Library | App card states, approval dialog, quit dialog keys (Enter, Esc, backdrop), log view batching |
| End to end | Playwright | Below |

All Go tests run with `-race`. No test calls the real GitHub.

Playwright runs the `-tags e2e` binary with `--fake`, which starts a fake GitHub (from
PRDashboards' `internal/fake`) and serves local bare repositories as clone sources:

1. A folder dropped into the apps folder appears as New; approve; Start; the test app opens at its
   `<id>.localhost:4300` address and keeps its browser data across a restart on a different port.
2. Update skipped for local changes, with the reason shown.
3. A failing build after an update offers "Run last working version", which starts.
4. A changed start command after an update asks for approval again.
5. Quit dialog: Enter quits and stops apps; Esc and a backdrop click cancel.
6. GitHub sign-in, Add from GitHub, clone of a private fake repo.

The fakes exist only with the `e2e` build tag.

## 16. CI

GitHub Actions on every pull request:

1. `go vet`, `golangci-lint`, `go test -race -coverprofile` with the coverage gate, `govulncheck`,
   on Ubuntu, macOS and Windows.
2. `pnpm install --frozen-lockfile`, typecheck, ESLint, Stylelint, Prettier check, Vitest,
   `pnpm -C web build`, inline-script check.
3. OpenAPI drift check.
4. Docs check: headings, links, feature index.
5. Version check: `VERSION` changed and `CHANGELOG.md` has a dated entry.
6. Playwright e2e on Ubuntu.

## 17. Versioning and conventions

- `VERSION` semver, `0.x` until the owner says `1.0.0`. Every merged change bumps `VERSION` and adds
  a dated `CHANGELOG.md` entry; no "Unreleased" section. A feature raises the minor number; a fix,
  docs or chore raises the patch number.
- Conventional Commits, no markdown in commit messages. Branches `type/short-title-in-kebab-case`.
  No tickets.
- The owner pushes and opens pull requests. PR body: `# Overview`, `# Change`, `Note:`.
- No AI attribution in commits, PR text, code or docs.

## 18. Milestones

| Milestone | Content |
|---|---|
| M1 | Repo, scripts, CI on three OS, Go server, embed, security middleware, session, launch token, Host routing, empty Home |
| M2 | Store, secrets, apps folder watching, manifest validation, list, approval dialog |
| M3 | Supervisor, proc (Unix and Windows), tool check, health, logs, proxy with rewriting, direct ports, quit dialog, orphans |
| M4 | gitops, update decision, rollback |
| M5 | GitHub sign-in, repository list, clone |
| M6 | RightRoom-3D on the protocol, hardening, e2e flows |

## 19. Later

- Prebuilt binaries.
- Branch picker in the page.
- Dev mode with live reload for an app.
- Updating HomeBase itself from the page.
