# HomeBase: Product Requirements Document

Status: draft
Last updated: 2026-12-06
App protocol: [app-protocol.md](app-protocol.md)
Technical design: [TECH_SPEC.md](TECH_SPEC.md)

## 1. Overview

HomeBase is a local web page that lists my web app projects and starts any of them in one click.
Each project is cloned into one apps folder that HomeBase watches. A project that carries a
`homebase.json` file at its root is recognised, and after I approve it once, a click updates it from
its origin, builds it when the source changed, starts it, and opens it at a fixed address such as
`http://rightroom.localhost:4300`. HomeBase is a Go program that serves its own page and a proxy in
front of every app, on `127.0.0.1` only.

## 2. Goals

- Start any of my projects without opening a terminal or walking the file system.
- One update rule for every project: safe fast-forward from origin, or skip and say why.
- Each app keeps the same address forever, so its browser data is never lost to a port change.
- Two apps that want the same port can run at the same time.
- A short, written protocol so any project can join HomeBase by adding one file.
- One command to start HomeBase itself on macOS, Windows and Linux.

## 3. Non-Goals (v1)

- Developing inside the apps folder. Clones there belong to HomeBase; I develop elsewhere.
- Dev servers with live reload. Apps are served as built versions.
- Installing Go, Node, pnpm or git for me.
- Hosting, remote access, multiple users or sync between computers.
- Native window. (A tray icon is built, see [features/tray.md](features/tray.md), and so is start at login, see [features/start-at-login.md](features/start-at-login.md).)
- Safari support (`*.localhost` names are not confirmed to work there).
- Docker or other container runtimes.

## 4. User and Environment

One user, the owner. macOS, Windows or Linux, with git, and with the tools each app declares (today
Go 1.26+, Node 22+ and pnpm 10). The page opens in Chrome, Edge or Firefox. HomeBase starts from a
script or a double-click and stays running while apps are in use.

## 5. Functional Requirements

### 5.1 Apps folder and discovery

- One apps folder, the `Connector` folder in the HomeBase repository by default (the start scripts
  pass it; the bare binary falls back to `~/HomeBase/apps`), changeable in settings. Its contents
  are gitignored. Each child folder is one app.
- HomeBase watches only the top level of the folder and waits 1 second after the last change
  before reading it, so a clone in progress is read once, when it ends.
- A child folder is an app candidate when it has `.git` and `homebase.json`. Folders without
  `homebase.json` are listed as "Not set up" with a link to [app-protocol.md](app-protocol.md).
- `homebase.json` is validated against the protocol. An invalid file is shown with the exact field
  and reason, and the app cannot start.
- Two apps with the same `id` are both blocked until one is renamed or removed.
- Removing a folder removes the app from the list. Its browser data is untouched.

### 5.2 Trust and approval

- A newly recognised app is shown as "New, review before running" with its name, origin URL,
  branch and start command for each OS.
- It runs only after I approve it. Approval is stored per app folder with the approved start
  commands.
- If an update changes the start command for my OS, the app asks for approval again before it runs.

### 5.3 Adding apps

- Manual: I clone into the apps folder myself; discovery picks it up.
- From GitHub: after sign-in, "Add from GitHub" lists repositories I can access, filtered by name.
  Picking one clones it into the apps folder over HTTPS. The token is passed to git for that
  command only and never written into the remote URL or git config.
- A clone that fails (no access, network) leaves no partial folder behind.

### 5.4 GitHub sign-in

- Reuses the PRDashboards sign-in code: a GitHub App for HomeBase with read-only Contents and
  Metadata permissions, user access tokens, and a personal access token as fallback.
- HomeBase has its own GitHub App, callback URL and keychain entry. It does not share tokens with
  PRDashboards.
- Sign-in is optional. Without it, public repositories and anything my own git credentials can
  reach still clone and update.

### 5.5 Updating

Runs every time I click an app to start it.

1. `git fetch` the branch named in `homebase.json`.
2. If the working tree is clean, the current branch is that branch, and the update is a fast-forward,
   fast-forward to it.
3. Otherwise skip the update, show why (local changes, other branch, diverged, offline, no access, SSH remote blocked by the repo's git config, git fetch failed)
   and start the version already there.

HomeBase never stashes, resets, discards changes, switches branches or force-updates.

### 5.6 Running

- HomeBase picks a free port, then runs the start command from `homebase.json` for my OS with
  `--port <port> --no-browser`.
- Start output is shown live in the app's log panel and kept for the last run.
- The app counts as up when a `GET` of its health path on `127.0.0.1:<port>` answers with a status
  below 500. HomeBase waits up to 10 minutes for the first build, then marks the start as failed.
- When up, HomeBase opens the app's address in a new tab. An app with its own one-time sign-in link
  can list an `open` path in `homebase.json`; HomeBase then opens the sign-in link it answers.
- Several apps can run at once. Each has Start, Stop, Restart, Open and Logs.
- Stop ends the app's whole process tree, on Windows too.
- If an app exits on its own, it is marked stopped with its exit code and last log lines.
- Missing tools from `requires` are reported before the start, with the tool, the needed version,
  the found version and an install link.

### 5.7 Rollback

- After each successful start, HomeBase records the commit as the app's last working version.
- If a start after an update fails, the error and log are shown with "Run last working version",
  which checks out that commit (detached) and starts it. The next successful update returns the
  app to its branch.

### 5.8 Addresses and proxy

- HomeBase listens on `127.0.0.1:4300`. Its page is at `http://homebase.localhost:4300`.
- Each app is reached at `http://<id>.localhost:4300`. The proxy forwards to the app's current
  port, including websockets.
- The proxy sends the app `Host: 127.0.0.1:<port>` and maps the app's own proxy Origin to match,
  so apps keep their strict Host and Origin checks and need no changes to run behind HomeBase.
- An app whose `homebase.json` sets a direct port (for example PRDashboards on 4317 for its OAuth
  callback) is started on that port and opened at `http://127.0.0.1:<port>`, not through the proxy.
- If port 4300 is taken, HomeBase does not start and names the program holding it where the OS
  allows. It never moves to another port.

### 5.9 Quitting HomeBase

- "Quit HomeBase" on the page opens a dialog listing the apps that will stop.
- Enter confirms. Esc or a click outside the dialog cancels.
- On confirm, HomeBase stops every app it started, then exits.
- Closing the browser tab does not stop HomeBase. Ctrl+C in the terminal or an OS shutdown stops the
  apps without a dialog.
- On start, HomeBase finds processes it started in an earlier run that are still alive and offers
  to stop them.

### 5.10 Settings

- Apps folder path.
- Start HomeBase when I sign in, on or off.
- GitHub sign-in and sign-out.
- Per app: forget approval, clear logs, open folder.

## 6. Non-Functional Requirements

### 6.1 Performance

- Discovery reads each `homebase.json` once when its folder appears or changes. The list is served
  from memory. No per-app polling.
- Network calls happen only on a click: one `git fetch` per start, one repository list per "Add from
  GitHub", paginated.
- Health checks poll at most once per second per starting app and stop once it is up.
- HomeBase's page opens in under one second with ten apps listed.

### 6.2 Security

- Bind `127.0.0.1` only. The browser is a remote client: Host, Sec-Fetch-Site, Origin, session and
  CSRF checks on every HomeBase API request. No CORS.
- The proxy serves only `<id>.localhost:4300` names of approved apps. It is not a generic proxy.
- Tokens only in the OS keychain or the encrypted fallback. Never in logs, files in the apps folder,
  API responses or git config. The GitHub token never reaches an app. An app gets one HomeBase
  secret, its own per-run notification hub token, which lives in memory only and ends with the run.
- Apps on this computer may notify each other only through HomeBase, which checks the sender and
  the receiver's approved allow-list ([notifications-protocol.md](notifications-protocol.md)).
- Start commands run without a shell, with fixed arguments, from the app folder.
- Nothing in an app folder runs before approval.

### 6.3 Reliability

- One app failing to update, build or start never affects other apps or HomeBase.
- Every action reports its result: updated, skipped with reason, started, failed with log.
- Scripts and behaviour are the same on macOS, Windows and Linux.

## 7. Risks and Open Items

| Risk | Response |
|---|---|
| An app builds absolute URLs from the Host it receives, which behind the proxy is `127.0.0.1:<port>` | App reads `HOMEBASE_URL` or `X-Forwarded-Host`; check each app when it joins |
| PRDashboards' GitHub and Jira callbacks are fixed to 4317 | Direct port in `homebase.json`; not proxied |
| Moving an app behind the proxy changes its address, so existing browser data (RightRoom-3D IndexedDB, Project Illusion settings) looks empty | Export data before the first HomeBase run; note in each app's README |
| RightRoom-3D's launcher runs git, a dev server and has no `--port` | Change it to the protocol before it joins: no git, built version, `--port`, `--no-browser` |
| Running code from cloned repositories | Approval before first run and on start command change |
| Stopping process trees differs per OS | Platform code for Windows; tested on all three systems |
| A long first build looks like a hang | Live log and build status while starting |

Open: the 10 minute first-build timeout is a guess, not measured.

## 8. Milestones

| Milestone | Content | Done when |
|---|---|---|
| M1 | Repo, scripts, CI, Go server with embedded page, port 4300, security checks | `scripts/start.*` opens an empty HomeBase page on all three systems |
| M2 | Apps folder watching, `homebase.json` validation, list, approval | A manual clone appears as New, and runs nothing until approved |
| M3 | Start, stop, logs, health check, proxy with websockets, direct ports, quit dialog | Project Illusion and PRDashboards run side by side from one click each |
| M4 | Updating and rollback | A clean clone fast-forwards; a dirty one is skipped with a reason; a failed build offers the last working version |
| M5 | GitHub sign-in and Add from GitHub | A private repository clones from the page and runs |
| M6 | RightRoom-3D on the protocol, hardening, orphan cleanup | All three projects run together without a terminal |

## 9. Success Criteria

- I start any of my projects from one page, with no terminal and no file browsing.
- An app's data is still there the next day, whichever ports were free.
- A project joins HomeBase by adding one file and following [app-protocol.md](app-protocol.md).

## 10. Decisions Log

| Decision | Choice |
|---|---|
| App form | Local Go program serving its own web page |
| Stack | Go server, Vite + React + TS page embedded, SQLite, OS keychain |
| UI | Design tokens and a `ui/` component layer, so redesigns do not touch logic |
| Proxy Host | Rewritten to `127.0.0.1:<port>`; apps keep their own Host checks |
| Tests | Like PRDashboards: Go `-race`, 90% gate on pure packages, Playwright boundary flows |
| Platforms | macOS, Windows, Linux |
| Browsers | Chrome, Edge, Firefox |
| Name | HomeBase |
| Recognition | `homebase.json` at the repo root |
| Apps folder | HomeBase-owned clones, separate from development folders |
| Who updates | HomeBase, never the app's scripts |
| Update rule | Fetch, fast-forward only if clean and on the branch, else skip with reason |
| Branch | Set in `homebase.json` |
| Failed build after update | Show error, offer the last working version |
| Run mode | Built version, no dev servers |
| Ports | Dynamic behind a proxy; fixed `<id>.localhost:4300` names; direct port allowed |
| HomeBase port | 4300, fixed |
| GitHub sign-in | In v1, PRDashboards code reused, own GitHub App |
| Quit | Dialog listing apps; Enter confirms, Esc or outside click cancels |
| Workflow | Conventional Commits, `type/short-title` branches, no tickets, owner pushes |

## 11. Technical Design

Stack, process model, proxy, storage and the API plan are in [TECH_SPEC.md](TECH_SPEC.md).
