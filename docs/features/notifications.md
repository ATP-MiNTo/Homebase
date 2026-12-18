# Notifications between apps

Status: Built. PRD: [6.2](../PRD.md#62-security). Spec: [11.5](../TECH_SPEC.md#115-outbound-calls), [13](../TECH_SPEC.md#13-api). Related: [approval.md](approval.md), [running.md](running.md), [security.md](security.md), [storage.md](storage.md), [../notifications-protocol.md](../notifications-protocol.md).

## Purpose

One app can notify another app on this computer. HomeBase already starts every app and knows which
ones run, so it is the hub: apps send to HomeBase, HomeBase delivers to the receiver's webhook, or
keeps the message until the receiver reads its inbox. Only apps HomeBase started take part, only
across apps (never an app to itself), and only where the receiver's approved `homebase.json` allows
the sender. HomeBase stays on `127.0.0.1:4300`. The envelope does not depend on the transport, so a
LAN listener or a broker could carry it later.

The PRD has no section for this; it is an addition to the app protocol (`notifications` in
`homebase.json`, protocol stays 1). The guide for app authors is
[notifications-protocol.md](../notifications-protocol.md).

## Data model

- `homebase.json` `notifications` (optional): `accepts` (1 to 32 unique message types),
  `webhook` (path, same rules as `health`), `from` (1 to 64 sender ids, or exactly `["*"]`). All
  three are required inside the block. It is part of the approval fingerprint
  ([approval.md](approval.md)).
- Table `notifications` (migration `0002_hub.sql`, STRICT): `id` (random 128 bit hex, primary
  key), `from_app`, `to_app`, `type`, `priority`, `envelope` (the JSON a receiver gets), `status`
  (`queued` or `delivered`), `attempts`, `last_error` (a short reason, never a response body),
  `created_at`, `delivered_at`. Indexes `(to_app, status, created_at)` and `(status, created_at)`.
  Delivered rows beyond the newest 1000 and queued rows older than 7 days are deleted in the
  transaction of every insert. A receiver may have at most 500 queued rows.
- Envelope (`hubrules.Envelope`): `version` 1, `id`, `from` (set from the token, never from the
  body), `to`, `type`, `priority` (`low`, `normal`, `high`), `title` (1 to 200 characters, no
  control characters), `body` (at most 4000 characters), `data` (a JSON object, at most 16 KiB),
  `createdAt` (RFC 3339).
- Hub tokens: 32 random bytes, base64url, one per run of an app, in memory only. Never stored,
  logged or returned by any API.
- Hub API: [api/hub-openapi.yaml](../../api/hub-openapi.yaml), generated into
  `server/internal/hub/gen`. Browser API: `GET /api/notifications?limit=` in
  [api/openapi.yaml](../../api/openapi.yaml) (`Notification`: id, from, to, type, title, status,
  attempts, lastError, createdAt, deliveredAt) and `App.notifications` for the approval dialog.
- SSE: `notification {count}` when messages are stored or change status. `news {count}` carries the
  number of new notifications (below) whenever it may have changed.
- New notifications: a notification is new while its `created_at` is after the later of now minus
  the window (10 to 120 minutes, default 30) and the time the owner last opened Notifications.
  Package `notices` keeps the newest 1000 times of the last 2 hours in memory, loaded once at start with one
  bounded query (`NotificationTimesSince`). `notices` stores `notify_window_minutes` and
  `notifications_seen_at` in the `settings` table. The tray shows the count
  ([tray.md](tray.md)); the window is set in [settings.md](settings.md).
- `POST /api/notifications/seen` (no body, 204) marks everything seen as of the server's now.
- Problem codes of the hub: `hub_invalid_message` (422), `hub_same_app` (422),
  `hub_unknown_receiver` (404), `hub_type_not_accepted` (422), `hub_sender_not_allowed` (403),
  `hub_no_receivers` (422), `hub_inbox_full` (429), plus the codes of
  [security.md](security.md).

## Code map

- [server/internal/hubrules](../../server/internal/hubrules) - pure rules: `Validate`,
  `NewEnvelope`, `Resolve` (direct and broadcast), `Eligible`, `Visible`, `RetryDelay`,
  `Signature`, `HubURL`. Coverage gate 90%.
- [server/internal/manifest/manifest.go](../../server/internal/manifest/manifest.go) -
  `Notifications`, `checkNotifications`, code `manifest_bad_notifications`.
- [server/internal/approval/approval.go](../../server/internal/approval/approval.go) -
  `Input.Notifications`, left out of the hash when nil.
- [server/internal/hub/tokens.go](../../server/internal/hub/tokens.go) - `Tokens`: `Issue`,
  `Revoke`, `Lookup` (sha256 map, then a constant-time compare), `secret`.
- [server/internal/hub/service.go](../../server/internal/hub/service.go) - `Service`: `Send`,
  `Receivers`, `Inbox`, `Ack`, the observer queue (`AppRunning`, `AppStopped`), `Close`.
- [server/internal/hub/worker.go](../../server/internal/hub/worker.go) - one worker per receiver:
  bounded queue, ordered webhook delivery, retries, status writes.
- [server/internal/hub/handler.go](../../server/internal/hub/handler.go) - `/hub/v1/` chain and
  handlers over the generated strict server.
- [server/internal/supervisor](../../server/internal/supervisor) - `TokenIssuer` and `Observer` in
  `Config`, `appEnv`, `Receivers`, `Receiver`.
- [server/internal/store/notifications.go](../../server/internal/store/notifications.go) -
  `InsertNotifications`, `QueuedFor`, `MarkDelivered`, `RecordAttempt`, `ListNotifications`,
  `NotificationTimesSince`.
- [server/internal/notices/notices.go](../../server/internal/notices/notices.go) - `Tracker`:
  `Load`, `Added`, `MarkSeen`, `SetWindow`, `State`.
- [server/internal/api](../../server/internal/api) - mount of the hub on the loopback host,
  `handlers_notifications.go` (`ListNotifications`, `MarkNotificationsSeen`).
- [server/internal/testutil/testapp](../../server/internal/testutil/testapp) - `--hub-record FILE`
  and `--hub-webhook PATH`: a receiver that verifies the signature and records bodies.
- Web: [NotificationsDrawer.tsx](../../web/src/screens/NotificationsDrawer.tsx) (toolbar button
  "Notifications"), `useNotifications` and the `notification` event in
  [hooks.ts](../../web/src/api/hooks.ts), the "Can be notified by" rows of
  [ApprovalDialog.tsx](../../web/src/screens/ApprovalDialog.tsx).

## Key flows

1. Start: `spawn` asks `Tokens.Issue(id)` for a fresh token and puts `HOMEBASE_HUB_URL` and
   `HOMEBASE_HUB_TOKEN` in the app's environment. `finish` revokes it when the run ends, also
   before a retry on a new port.
2. Ready: `ready` calls `Observer.AppRunning(id)` after it released the manager's lock. The
   service queues the event; its goroutine loads the receiver's queued rows with one query
   (`QueuedFor`) and hands them, oldest first, to the receiver's worker. Messages already on the
   worker are skipped.
3. Send (`POST /hub/v1/messages`): the chain checks Host, refuses Origin and Sec-Fetch-Site,
   resolves the bearer token to an app id, applies that app's rate limit, then validates the body
   against the hub spec. `Service.Send` applies `hubrules.Validate` and `hubrules.Resolve` over
   `Manager.Receivers()` (memory), makes one envelope per receiver, and inserts all rows in one
   transaction (`InsertNotifications`, which counts every receiver's queue in one query). Rows go
   to the workers of running receivers; the answer is 202 with one delivery per receiver:
   `delivering`, `queued` or `inbox_full`. Right after the insert the service calls
   `notices.Added(now, stored)` in process, which publishes `news`.
4. Delivery: the worker takes up to 32 messages, posts each to
   `http://127.0.0.1:<port><webhook>` (the port from the running app, the path from its approved
   manifest) with `X-HomeBase-Message-Id`, `X-HomeBase-Timestamp` and `X-HomeBase-Signature`
   (`sha256=` HMAC-SHA256 of `timestamp + "." + body`, keyed with the receiver's own token). 2xx
   marks the batch delivered in one statement (`MarkDelivered`). Anything else counts an attempt
   (`RecordAttempt`) and retries after 1 s, 4 s and 15 s. When all four tries fail the row stays
   `queued`; the worker leaves the messages behind it queued too and moves on.
5. Inbox: `GET /hub/v1/inbox` returns the caller's queued messages oldest first with one query;
   `POST /hub/v1/inbox/ack` marks them delivered in one statement, only rows addressed to the
   caller.
6. Stop: `finish` revokes the token and calls `Observer.AppStopped(id)`; the worker stops and its
   unsent messages stay queued.
7. The page: the toolbar opens `NotificationsDrawer`, which reads `GET /api/notifications`; a
   `notification` event invalidates the query, and only a mounted drawer refetches. When it opens
   it calls `POST /api/notifications/seen` once, which clears the tray's dot. A launch link with
   `open=notifications` in its fragment opens the drawer on arrival ([tray.md](tray.md)).

## Outside calls

HomeBase calls no outside host. The hub posts to webhooks on `127.0.0.1` at the port of an app
HomeBase started, with no proxy and no redirects, 5 seconds per call, once per message and try.
The address never comes from a request. The hub makes one more kind of call on the same loopback
client: `POST` to an app's `open` path when the owner opens it, with the same signature and token
([open-sign-in.md](open-sign-in.md)).

## Rules and invariants

- `hub` is the only package besides `auth` and `github` that makes HTTP calls, and only to loopback
  app ports from `Manager.Receiver` (webhooks) and `Manager.Opener` (`Service.OpenPath`, see
  [open-sign-in.md](open-sign-in.md)).
- The hub answers on Host `127.0.0.1:4300` only, refuses any request with `Origin` or
  `Sec-Fetch-Site` (a browser page cannot call it), and needs a valid bearer token. `/hub` is not
  part of `mw.Protected`; the browser chain does not apply to it.
- Bodies are at most 64 KiB, `application/json`, validated against `api/hub-openapi.yaml` with
  `additionalProperties: false`. A sender cannot set `from`.
- Per-app rate limit: 10 requests per second, burst 30; 429 with `Retry-After`.
- `POST /hub/v1/self/update` is the one route that acts on the app's own run
  ([desktop-apps.md](desktop-apps.md)): body at most 1 KiB (413 before the schema), `version` digits and
  dots up to 32 characters, nothing else. The hub calls `Manager.RequestSelfUpdate` through the
  `Updater` interface in `hub.Config`, in-process; it never starts or stops a process. It maps the
  supervisor's errors: 409 `hub_not_desktop_run`, 403 `hub_update_not_approved`, 409 `hub_run_not_ready`,
  409 `hub_update_in_progress`, 429 `hub_update_too_soon` with `Retry-After`.
- Receivers are approved apps with a unique id; the notifications block is part of the fingerprint,
  so a changed allow-list, type list or webhook needs approval again.
- Tokens exist only in memory and in the environment of the run they belong to; a token ends with
  its run. They are never written to SQLite, logs, API responses or `last_error`. The GitHub token
  never reaches an app; the app's own hub token is the only HomeBase secret it gets.
- The observer is called outside the manager's lock and only queues work. The hub closes after
  `stopApps` and before the database (`run`).
- Delivery is at least once. Pushes to a receiver go out in the order sent, but a message that
  failed all its tries stays queued and is delivered later (next start or inbox), so order is not
  strict: a receiver orders by `createdAt`. A receiver may see a message twice (a webhook that
  answered after the timeout, or a message read from the inbox while its push was retried) and
  dedupes by `id`.
- `notices` is in memory and safe for concurrent use. Each change (`Added`, `MarkSeen`,
  `SetWindow`) publishes one `news` event; nothing polls. `hub` calls it only through a small
  interface and only after a successful insert.
- Statuses are written in batches or single statements, never one query per message in a loop. The
  page never polls.

## Tests

- [server/internal/hub/hub_test.go](../../server/internal/hub/hub_test.go) - also `TestSelfUpdate*`

- [server/internal/hubrules/hubrules_test.go](../../server/internal/hubrules/hubrules_test.go)
- [server/internal/manifest/manifest_test.go](../../server/internal/manifest/manifest_test.go)
- [server/internal/approval/approval_test.go](../../server/internal/approval/approval_test.go)
- [server/internal/store/notifications_test.go](../../server/internal/store/notifications_test.go)
- [server/internal/notices/notices_test.go](../../server/internal/notices/notices_test.go) - count,
  window change, seen, pruning, expiry, invalid window, defaults.
- [server/internal/hub/hub_test.go](../../server/internal/hub/hub_test.go) - `notices.Added` after
  the insert, tokens, guards, rate
  limit, receivers, delivery and signature, retries, inbox and ack, broadcast, allow-list, full
  inbox, flush on running, close.
- [server/internal/supervisor/hub_test.go](../../server/internal/supervisor/hub_test.go) - token
  and observer around a real run, receivers, approval of a changed block, the test app.
- [server/internal/api/notifications_test.go](../../server/internal/api/notifications_test.go)
- [web/src/screens/NotificationsDrawer.test.tsx](../../web/src/screens/NotificationsDrawer.test.tsx)
  (including the one seen call), [client.test.ts](../../web/src/api/client.test.ts) (the launch
  link's `open`) and [Home.test.tsx](../../web/src/screens/Home.test.tsx)
