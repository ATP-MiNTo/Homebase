# Security middleware and Host routing

Status: Built. PRD: [6.2](../PRD.md#62-security). Spec: [9.1](../TECH_SPEC.md#91-routing), [11](../TECH_SPEC.md#11-security). Related: [app-shell.md](app-shell.md), [notifications.md](notifications.md).

## Purpose

Treats the browser as a remote client. Routes each request by Host and checks every HomeBase API
request before a handler runs.

## Data model

- Cookie `hb_session`: host-only on `homebase.localhost`, `HttpOnly`, `SameSite=Strict`.
- Header `X-HB-CSRF` on every write.
- Problem codes: `misdirected_host`, `cors_not_allowed`, `cross_site`, `bad_origin`,
  `rate_limited`, `unauthenticated`, `bad_csrf`, `unsupported_media_type`, `body_too_large`,
  `invalid_body`, `invalid_request`, `not_found`, `internal_error`. The hub adds the codes listed in
  [notifications.md](notifications.md).

## Code map

- [server/internal/api/server.go](../../server/internal/api/server.go) - Host router and the
  middleware chain.
- [server/internal/api/mw](../../server/internal/api/mw) - guards, session, CSRF, rate limit, body
  and schema validation, security headers, access log, panic recovery. Copied from PRDashboards.
- [server/internal/logging/redact.go](../../server/internal/logging/redact.go) - redacting log
  handler.

## Key flows

1. Host `homebase.localhost:4300`: access log, recover, security headers, no CORS, Sec-Fetch-Site
   and Origin, session, rate limit, require session, CSRF, schema validation, then the mux.
2. Host `127.0.0.1:4300`: only `GET /auth/launch` (redirected to `homebase.localhost`),
   `POST /api/session`, `GET /oauth/github/callback` and `/hub/v1/*`; anything else gets `421`.
   `/hub/v1/*` goes to the notification hub's own chain: Host `127.0.0.1:4300` again, no `Origin`
   and no `Sec-Fetch-Site` (403), a bearer token (401), a per-app rate limit (429), then body and
   schema validation against `api/hub-openapi.yaml`. It is not part of `mw.Protected`, so the
   browser session and CSRF checks do not apply to it. See [notifications.md](notifications.md).
   One navigation route is off the OpenAPI spec and inside this chain: `GET /api/apps/{id}/open`
   (redirect or "Starting" page for apps with their own sign-in link,
   [open-sign-in.md](open-sign-in.md)). It needs the session, accepts only `Sec-Fetch-Site:
   same-origin` (a link from another site, or a typed address, gets `403`), has no CSRF check
   because it is a `GET`, and sends the sign-in path only in a no-store `Location` header.
3. Host `<id>.localhost:4300`: the app proxy, which carries no HomeBase checks.
4. Any other Host gets `421`, which blocks DNS rebinding.

## Outside calls

None. (The hub's loopback calls to apps are in [notifications.md](notifications.md) and
[open-sign-in.md](open-sign-in.md).)

## Rules and invariants

- The hub's token is in memory only and ends with the app's run. A page cannot reach `/hub/v1`:
  browsers add `Origin` or `Sec-Fetch-Site` to what a page sends, and the hub refuses both.
- Origin on writes is exactly `http://homebase.localhost:4300`; `POST /api/session` also accepts
  `http://127.0.0.1:4300`.
- Writes: 30 per minute per session; failed session creation: 10 per minute.
- JSON bodies at most 64 KiB, one value, validated against `api/openapi.yaml` with
  `additionalProperties: false`.
- Response headers of TECH_SPEC 11.4 on HomeBase's own responses; `Cache-Control: no-store` on
  `/api/*` and `/events`. The page build has no inline script or style (checked by
  `web/scripts/check-inline.mjs`).
- Git gets the GitHub token only through askpass for one command, and only for the exact
  `https://github.com` prompts (see [github.md](github.md)). Every git command runs with repository hooks off (`core.hooksPath` set to an empty
  directory) and `core.fsmonitor=false`, so nothing in a repository runs with the token or before approval is checked again.
- The app folder's `.git/config` is untrusted. A fetch reads it once and offers the token only
  when every key is on an allowlist and `remote.origin.url` is a single `https://github.com/` URL;
  otherwise it runs hardened (all transports but https off, no submodules) without the token. The fetch uses
  the checked URL, and no git runs in a folder whose `.git` is not a directory (a network share
  could be reached before approval). The `-c http.*` overrides do not beat URL-scoped keys, so the
  allowlist read right before the fetch is the protection; a leftover process of the app's earlier
  run could rewrite `.git/config` between the read and the fetch (accepted: it runs as the user),
  and smudge filters in the repository config still run on merge and checkout after approval
  (accepted: approved app code runs as the user). See [github.md](github.md). `homebase` acts as the askpass helper only when `HOMEBASE_GIT_TOKEN` is
  set and its one argument is a `Username for ` or `Password for ` prompt. `git status` calls use
  `--no-optional-locks`.

## Tests

- [server/internal/api/mw/mw_test.go](../../server/internal/api/mw/mw_test.go).
- [server/internal/api/api_test.go](../../server/internal/api/api_test.go) - every check passing and
  failing through the full handler.
- [server/internal/logging/redact_test.go](../../server/internal/logging/redact_test.go).
