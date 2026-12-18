# HomeBase

A local web page that lists my web app projects and starts any of them in one click. Background:
[docs/PRD.md](docs/PRD.md), [docs/TECH_SPEC.md](docs/TECH_SPEC.md),
[docs/app-protocol.md](docs/app-protocol.md) and [docs/architecture.md](docs/architecture.md).

## Repo map

Built in 0.15.0: M1 (server, page shell, security, scripts, CI), M2 (apps folder, manifest,
approval, list, settings), M3 (start, stop, health, logs, proxy, quit, leftover apps), M4
(update on start, rollback), M5 (GitHub sign-in, Add from GitHub, clone) and M6 (e2e fakes,
Playwright flows), the notification hub that lets apps notify each other (0.8.0), desktop launch
mode, where an app's installed desktop build runs instead of its start command (0.10.0), the
tray icon (0.11.0), start at login with a log file (0.12.0), and the status-aware tray icon with a
notification dot (0.13.0), Linux desktop builds (0.14.0), and desktop apps that install their own
updates through HomeBase (0.15.0).
RightRoom-3D is not yet on the protocol.

- `api/openapi.yaml` - API contract. Go and TS types are generated from it, never edited by hand.
  `api/hub-openapi.yaml` is the apps' own contract for the notification hub (Go types only).
- `server/` - Go module. `cmd/homebase` (main), `internal/{api,auth,secrets,netguard,logging,store,
  events,manifest,approval,update,proxyrules,hubrules,hub,registry,supervisor,gitops,settings,proc,
  tools,proxy,github,tray,autostart,notices}`.
  `internal/testutil/testapp` is the small app the process tests run.
- `web/` - Vite + React + TypeScript page, TanStack Query, embedded into the binary.
  `src/theme` tokens, `src/ui` presentational components, `src/screens`, `src/api`.
- `e2e/` - Playwright specs for boundary flows only. `global-setup.ts` builds the `-tags e2e`
  binary and the test app; `support/homebase.ts` starts one HomeBase with `--fake` per test.
- `Connector/` - default apps folder (the start scripts pass `--apps-dir`); contents gitignored,
  only `.gitkeep` tracked.
- `scripts/` - `start.sh`, `start.command`, `start.cmd`, `start.mjs` and check scripts.
- `docs/` - PRD, tech spec, app protocol, notifications protocol, architecture and one doc per
  feature in `docs/features/`.

## Feature docs

- `docs/features/<feature>.md` is the source of truth for each feature, and
  `docs/architecture.md` for cross-cutting rules and the feature index.
- Read the feature docs a task touches before starting, and follow them.
- A change to a feature's behaviour, data, flows, files or tests updates its doc in the same PR.
- A new feature adds a doc from the template in `docs/features/README.md` and updates the index.
- When code and doc disagree, fix the one that is wrong in the same PR.

## Commands

```sh
scripts/start.sh [--data-dir DIR] [--apps-dir DIR] [--no-browser] [--no-tray]   # build if needed, run, open the browser
pnpm install                    # once, from the repo root (workspace: web, e2e)
pnpm gen                        # regenerate Go and TS code from api/openapi.yaml and api/hub-openapi.yaml
go test -race ./...             # from server/ (needs cgo for -race; CI runs it on three systems)
golangci-lint run               # lint, from server/
node scripts/check-coverage.mjs # 90% gate for manifest, approval, update, proxyrules, hubrules
pnpm typecheck                  # also: lint, format:check, test:web, build
pnpm docs-check                 # feature docs, links, index
pnpm version-check              # VERSION and CHANGELOG; add `--base origin/main` to compare
pnpm e2e                        # Playwright against the -tags e2e binary (PW_CHANNEL=msedge uses an installed browser)
```

## Security

- Bind `127.0.0.1:4300` only. The port is fixed and never moves.
- The browser is a remote client: Host, Sec-Fetch-Site, Origin, session, CSRF, rate limit, body
  size and schema checks on every API request. No CORS.
- The proxy serves only `<id>.localhost:4300` names of approved, running apps.
- Nothing in an app folder runs before approval. Commands run without a shell, fixed arguments.
- Tokens only in the vault (keychain key) or the passphrase file. Never in logs, API responses,
  git config, URLs or an app's environment. The one exception is an app's own per-run hub token
  (`HOMEBASE_HUB_TOKEN`): memory only, never stored, logged or returned, revoked when the run ends.
- `GET /api/apps/{id}/open` redirects to an app's own sign-in link. The link's path is a secret:
  only in the `Location` header, never logged, stored, published or put in a JSON body.
- `/hub/v1` is for apps only: Host `127.0.0.1:4300`, bearer token, no `Origin` or `Sec-Fetch-Site`,
  its own rate limit and schema. It is not part of `mw.Protected`.
- No `dangerouslySetInnerHTML`, no inline scripts or styles in the build.
- Test fakes only behind the `e2e` build tag.

## Calls and storage

- No N+1 work: the app list is served from memory, the database is read once at start, runs are
  trimmed in the insert transaction, multi-row changes go in one transaction.
- Network calls only on a click: one `git fetch` per start, one paginated repository list per
  "Add from GitHub" (cached 5 minutes).
- No polling from the page: data changes arrive over one SSE connection.
- Health checks at most once per second per starting app, stopped once it is up.

## Package boundaries

`manifest`, `approval`, `update`, `proxyrules` and `hubrules` are pure: no network, no file system,
no processes, no clock. Only `gitops` runs git. Only `supervisor` and `proc` start or stop app
processes. Only `store` touches SQLite. Only `auth` and `github` make outbound HTTP calls, through
`netguard`; `hub` also calls out (webhooks and the `open` path), but only to the loopback port of an app HomeBase started, and it calls the supervisor in-process for `self/update`. Only `autostart` writes login items (LaunchAgent, autostart entry, Run key). Only `tray` touches the system tray; it calls the supervisor, launcher and `notices` in-process, never the HTTP API. Only `notices` counts new notifications, in memory. `web/src/screens` never call `fetch`; `web/src/ui` never imports from `api/`.

## Testing

- Go table tests for pure packages, 90% line coverage gate. Git and process tests against real
  temporary repositories and a test app. All Go tests with `-race` in CI.
- Vitest + Testing Library for key UI.
- Playwright only for boundary flows, against the `e2e` build with fakes. No test calls GitHub.

## Versioning

Every merged change bumps `VERSION` and adds a dated entry to `CHANGELOG.md`. No "Unreleased"
section. A feature raises the minor number; a fix, docs or chore raises the patch number.

## Commits and pull requests

- Conventional Commits (`feat:`, `fix:`, `docs:`, `test:`, `chore:`, `refactor:`), no markdown.
- Branch names: `type/short-title-in-kebab-case`. No tickets.
- The owner pushes and opens pull requests. PR body: `# Overview`, `# Change`, `Note:`.
- No AI attribution in commits, PR text, code or docs.
