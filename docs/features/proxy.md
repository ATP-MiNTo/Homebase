# Proxy and addresses

Status: Built. PRD: [5.8](../PRD.md#58-addresses-and-proxy). Spec: [9](../TECH_SPEC.md#9-proxy). Related: [running.md](running.md), [security.md](security.md).

## Purpose

Each app is reached at `http://<id>.localhost:4300`, so its address and browser data stay the same
whatever port it runs on. Apps keep their strict Host and Origin checks for `127.0.0.1:<port>`.

## Data model

None. Routes come from the supervisor's memory (`Manager.Route`).

## Code map

- [server/internal/proxyrules/proxyrules.go](../../server/internal/proxyrules/proxyrules.go) -
  pure header rewrites (`ToApp`, `Location`, `SetCookie`) and host names.
- [server/internal/proxy/proxy.go](../../server/internal/proxy/proxy.go) - the handler,
  `httputil.ReverseProxy` with `Rewrite`, and HomeBase's own small pages.
- `StartingPage` in the same file is also used by the open route of apps with their own sign-in
  ([open-sign-in.md](open-sign-in.md)).
- [server/internal/api/server.go](../../server/internal/api/server.go) - Host routing sends
  `<id>.localhost:4300` here.

## Key flows

1. `Proxy.ServeHTTP` parses the id from Host and asks `Route`.
2. A running, approved, proxied app: the request goes to `127.0.0.1:<port>` with `Host`,
   `X-Forwarded-Host`, `X-Forwarded-Proto`, `Origin` and `Referer` rewritten; the response's
   `Location` and `Set-Cookie` are mapped back. Bodies stream; websockets pass through.
3. An app with its own port that is running: `303` to `http://127.0.0.1:<port>` with the same path.
4. An app updating or building: "Starting <name>" with a one-second reload, `503`.
5. Any other known app: "<name> is not running" with a link to HomeBase, `503`. Unknown id: `404`.
6. The app does not answer: `502` with a "Not answering" page.

## Outside calls

None.

Open: the page's Open link goes to `app.address`, which is `http://<id>.localhost:4300` or, for
an app with a fixed port, `http://127.0.0.1:<port>`. An app with its own sign-in link
(`opensWithSignIn`) is opened through `GET /api/apps/<id>/open` instead, which redirects to the app
and its sign-in path ([open-sign-in.md](open-sign-in.md)). `Route` carries `Address` and `HasOpen`
for it.

## Rules and invariants

- The only upstream is `127.0.0.1:<port of a running, approved app>`; nothing else is reachable.
- Connect timeout 5 s, no total timeout; `FlushInterval: -1`.
- The HomeBase session cookie is host-only on `homebase.localhost` and never reaches an app.
- HomeBase's own pages have `default-src 'none'`, no scripts and no styles.

## Tests

- [server/internal/proxyrules/proxyrules_test.go](../../server/internal/proxyrules/proxyrules_test.go)
- [server/internal/proxy/proxy_test.go](../../server/internal/proxy/proxy_test.go)
