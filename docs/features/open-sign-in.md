# Open apps with their own sign-in

Status: Built. PRD: [5.6](../PRD.md#56-running). Spec: [8](../TECH_SPEC.md#8-running-apps), [11.5](../TECH_SPEC.md#115-outbound-calls). Related: [running.md](running.md), [proxy.md](proxy.md), [notifications.md](notifications.md), [security.md](security.md), [approval.md](approval.md), [../app-protocol.md](../app-protocol.md).

## Purpose

Some apps protect their page with their own one-time sign-in link, which their start script
normally opens in the browser. HomeBase starts apps with `--no-browser`, so the plain address would
show the app's "open it with the start script" message. An app that lists an `open` path in
`homebase.json` can instead hand HomeBase a sign-in link when the owner presses Open (or Start).
HomeBase asks the running app for it over loopback and sends the browser there.

The PRD and spec have no section for this; it is an addition to the app protocol (`open` in
`homebase.json`, protocol stays 1). The guide for app authors is
[app-protocol.md](../app-protocol.md#5-apps-with-their-own-sign-in).

## Data model

- `homebase.json` `open` (optional): a path, same rules as `health` (`manifest.validPath`:
  starts with `/`, no `//`, at most 256 characters, no control character, space, `#` or `\`),
  error code `manifest_bad_open`. Not part of the approval fingerprint ([approval.md](approval.md)),
  like `health`: it only picks a path on the app's own port, and the app can only answer with a
  path.
- `App.opensWithSignIn` (boolean, always sent when the manifest is valid) in
  [api/openapi.yaml](../../api/openapi.yaml). The path itself is not exposed.
- Nothing is stored. The sign-in path the app answers is never written to SQLite, a log, an SSE
  event or an API JSON body.

## Code map

- [server/internal/manifest/manifest.go](../../server/internal/manifest/manifest.go) -
  `Manifest.Open`, `CodeOpen`.
- [server/internal/hubrules/hubrules.go](../../server/internal/hubrules/hubrules.go) -
  `ValidOpenPath` (pure rules for the app's answer) and `Signature`.
- [server/internal/hub/open.go](../../server/internal/hub/open.go) - `Service.OpenPath` and
  `OpenError`: the signed call to the app. It lives in `hub` because only `hub` holds the app's
  token and the loopback client.
- [server/internal/hub/service.go](../../server/internal/hub/service.go) - `Apps.Opener`.
- [server/internal/supervisor/runtime.go](../../server/internal/supervisor/runtime.go) -
  `Manager.Opener` (port and open path of a ready, running, approved app, from memory) and the
  `Address` and `HasOpen` fields of `Route`.
- [server/internal/api/open_route.go](../../server/internal/api/open_route.go) - `openApp`, the
  browser route. [services.go](../../server/internal/api/services.go) - `OpenService`;
  [server.go](../../server/internal/api/server.go) mounts it.
- [server/internal/proxy/proxy.go](../../server/internal/proxy/proxy.go) - `StartingPage`, shared
  with the open route.
- [server/cmd/homebase/run.go](../../server/cmd/homebase/run.go) - `openService` joins the
  supervisor and the hub.
- [server/internal/testutil/testapp](../../server/internal/testutil/testapp) - `--open-path PATH`.
- Web: `openRoute` and `openAddress` in
  [appStatus.ts](../../web/src/screens/appStatus.ts), the Open link of
  [AppCard.tsx](../../web/src/screens/AppCard.tsx) and `openAfter` in
  [Home.tsx](../../web/src/screens/Home.tsx).

## Key flows

1. Open on a running app with `opensWithSignIn`: the card's link is
   `/api/apps/<id>/open` (new tab, `noopener noreferrer`). Other apps keep `app.address`.
2. Start or "Run last working version" on such an app: the page opens an empty tab inside the click
   and, once the start is accepted, points it at `/api/apps/<id>/open` instead of
   `http://<id>.localhost:4300` ([running.md](running.md)).
3. `GET /api/apps/<id>/open` (`openApp`) asks `Manager.Route(id)` (memory):
   - unknown app: `404` problem `unknown_app`;
   - `updating` or `building`: `200` "Starting <name>" page that reloads every second
     (`proxy.StartingPage`), so the tab lands on the sign-in link once the app is up;
   - running, with an open path: `OpenPath`, then `303` to `Route.Address` + the path;
   - anything else (no open path, stopped, failed, needs approval, stopping): `303` to
     `Route.Address`, where the proxy shows its usual page for an app that is not running.
4. `Service.OpenPath` asks `Apps.Opener` for the port and path, takes the app's own hub token, and
   sends `POST http://127.0.0.1:<port><open>` with body `{}`, `Content-Type: application/json`,
   `X-HomeBase-Timestamp` (unix seconds, now) and `X-HomeBase-Signature`
   (`hubrules.Signature(token, timestamp, "{}")`). It reads at most 4 KiB of a `200` answer
   `{"path": "..."}` and checks the path with `hubrules.ValidOpenPath`.
5. Any failure (not running, no token, no connection, timeout, non-200, bad JSON, bad path) logs
   one warning with the app id and a short reason, and the route answers `303` to the plain
   address.

## Outside calls

Per press of Open, or per tab opened after Start, at most one `POST` to `127.0.0.1:<port><open>`
of an app HomeBase started, with no proxy, no redirects and a 5 second limit (the hub's loopback
client). No retry. No outside host. The page does not poll: the "Starting" page reloads itself and
each reload is one route call that makes no call to the app until the app is running.

## Rules and invariants

- The address of the redirect is `proxyrules.AppAddress(id, manifest port)`, never taken from the
  app's answer. The answer only supplies a path: exactly one leading `/` (not `//`), at most 2048
  bytes, no control character, space or backslash. `?` and `#` are allowed. This keeps a
  malicious answer from naming another host.
- The path holds a secret. It is only put in the `Location` header of the `303`, which is
  `Cache-Control: no-store`. It is not logged (the access log records the route path, not
  `Location`), stored, published over SSE or returned in a JSON body. Warnings carry the app id
  and a fixed reason text.
- The route is a browser navigation under `mw.Protected` like the rest of `/api`: Host
  `homebase.localhost:4300`, session (401), `Sec-Fetch-Site` same-origin when present (403, so a
  typed address, a link from another site or another app's page is refused), rate limit. It is a
  `GET`, so there is no CSRF token. A click or a script on the HomeBase page sends `same-origin`; a
  meta refresh of the starting page does too.
- It is not in `api/openapi.yaml`: like `GET /oauth/github/start` it answers with a redirect or a
  small HTML page, which the generated strict server does not express cleanly beside a JSON
  problem. The validator passes paths missing from the spec. `GET /api/apps/{id}/open` is
  registered on the mux in [server.go](../../server/internal/api/server.go).
- The app is called only when it is approved, its run is ready and `running`, and the manifest of
  that run has `open` (`Manager.Opener`). The only request data used is the app id.
- The app's hub token signs the call, as for webhook deliveries
  ([notifications-protocol.md](../notifications-protocol.md#5-receive-messages)). It never leaves
  memory and is not logged.
- `open` is not in the fingerprint. An update that adds or changes it takes effect at the next
  start, when the manifest is read again.

## Tests

- [server/internal/manifest/manifest_test.go](../../server/internal/manifest/manifest_test.go)
- [server/internal/approval/approval_test.go](../../server/internal/approval/approval_test.go) -
  `Input` has no `Open` field.
- [server/internal/hubrules/hubrules_test.go](../../server/internal/hubrules/hubrules_test.go) -
  `ValidOpenPath`.
- [server/internal/hub/open_test.go](../../server/internal/hub/open_test.go) - signed call, every
  failure, no secret in the log, timeout, no redirect.
- [server/internal/supervisor/hub_test.go](../../server/internal/supervisor/hub_test.go) -
  `TestOpener` with the test app's `--open-path`.
- [server/internal/api/open_test.go](../../server/internal/api/open_test.go) - the route.
- [web/src/screens/Run.test.tsx](../../web/src/screens/Run.test.tsx) - the Open link and the tab
  after Start.
