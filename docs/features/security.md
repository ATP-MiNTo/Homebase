# Security middleware and Host routing

Status: Built. PRD: [6.2](../PRD.md#62-security). Spec: [9.1](../TECH_SPEC.md#91-routing), [11](../TECH_SPEC.md#11-security). Related: [app-shell.md](app-shell.md).

## Purpose

Treats the browser as a remote client. Routes each request by Host and checks every HomeBase API
request before a handler runs.

## Data model

- Cookie `hb_session`: host-only on `homebase.localhost`, `HttpOnly`, `SameSite=Strict`.
- Header `X-HB-CSRF` on every write.
- Problem codes: `misdirected_host`, `cors_not_allowed`, `cross_site`, `bad_origin`,
  `rate_limited`, `unauthenticated`, `bad_csrf`, `unsupported_media_type`, `body_too_large`,
  `invalid_body`, `invalid_request`, `not_found`, `internal_error`.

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
   `POST /api/session` and `GET /oauth/github/callback`; anything else gets `421`.
3. Host `<id>.localhost:4300`: the app proxy, which carries no HomeBase checks.
4. Any other Host gets `421`, which blocks DNS rebinding.

## Outside calls

None.

## Rules and invariants

- Origin on writes is exactly `http://homebase.localhost:4300`; `POST /api/session` also accepts
  `http://127.0.0.1:4300`.
- Writes: 30 per minute per session; failed session creation: 10 per minute.
- JSON bodies at most 64 KiB, one value, validated against `api/openapi.yaml` with
  `additionalProperties: false`.
- Response headers of TECH_SPEC 11.4 on HomeBase's own responses; `Cache-Control: no-store` on
  `/api/*` and `/events`. The page build has no inline script or style (checked by
  `web/scripts/check-inline.mjs`).

## Tests

- [server/internal/api/mw/mw_test.go](../../server/internal/api/mw/mw_test.go).
- [server/internal/api/api_test.go](../../server/internal/api/api_test.go) - every check passing and
  failing through the full handler.
- [server/internal/logging/redact_test.go](../../server/internal/logging/redact_test.go).
