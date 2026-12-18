# HomeBase Notifications Protocol

Version 1. How one app notifies another through HomeBase. For authors of apps that HomeBase runs.
How a project joins HomeBase at all is in [app-protocol.md](app-protocol.md). Design notes for
HomeBase itself are in [features/notifications.md](features/notifications.md).

Messages go between different apps on this computer, never from an app to itself. HomeBase
delivers them while the receiver runs, and keeps them for its inbox while it does not.

## 1. Declare what your app receives

An app that only sends needs nothing in `homebase.json`. To receive, add `notifications`:

```json
{
  "protocol": 1,
  "id": "illusion",
  "name": "Project Illusion",
  "branch": "main",
  "start": { "unix": ["sh", "scripts/start.sh"], "windows": ["cmd", "/c", "scripts\\start.cmd"] },
  "notifications": {
    "accepts": ["task.done", "alert"],
    "webhook": "/homebase/notify",
    "from": ["prdashboards"]
  }
}
```

| Field | Required | Rule |
|---|---|---|
| `accepts` | yes | 1 to 32 unique message types, each `^[a-z0-9]+(?:[.-][a-z0-9]+)*$`, at most 64 characters |
| `webhook` | yes | Path on your app that takes `POST`ed messages. Starts with `/`, no `//`, at most 256 characters, no spaces or `#` |
| `from` | yes | A list of 1 to 64 app ids (each up to 32 characters, like `id`) that may notify you, or exactly `["*"]` for every app |

`protocol` stays `1`: the field is optional and additive. An invalid block makes the whole manifest
invalid, with the field named, for example `notifications.accepts[1]`.

## 2. What HomeBase sets

| Variable | Value |
|---|---|
| `HOMEBASE_HUB_URL` | `http://127.0.0.1:4300/hub/v1` |
| `HOMEBASE_HUB_TOKEN` | A secret for this run of your app, 43 characters of base64url |

The token is new on every start and stops working when your app stops. Treat it like a password:
do not log it, send it anywhere or write it to disk. It identifies your app as the sender, and its
holder can read your inbox. HomeBase also signs the messages it sends to you with it (section 5).

## 3. Find receivers

```sh
curl -sS "$HOMEBASE_HUB_URL/receivers?type=task.done" \
  -H "Authorization: Bearer $HOMEBASE_HUB_TOKEN"
```

```json
{ "receivers": [{ "id": "illusion", "name": "Project Illusion", "accepts": ["task.done", "alert"], "running": true }] }
```

The list holds the apps whose `from` allows you, never yourself. `type` keeps those that accept it.
`running` says whether the app can take a message now; a message to one that is not running is kept
for its inbox.

## 4. Send a message

```sh
curl -sS -X POST "$HOMEBASE_HUB_URL/messages" \
  -H "Authorization: Bearer $HOMEBASE_HUB_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"to":"illusion","type":"task.done","title":"Build finished","body":"All 214 tests passed","data":{"build":1042}}'
```

Node 22:

```js
const res = await fetch(`${process.env.HOMEBASE_HUB_URL}/messages`, {
  method: 'POST',
  headers: {
    Authorization: `Bearer ${process.env.HOMEBASE_HUB_TOKEN}`,
    'Content-Type': 'application/json',
  },
  body: JSON.stringify({ to: 'illusion', type: 'task.done', title: 'Build finished' }),
});
if (res.status !== 202) throw new Error(`hub: ${res.status} ${await res.text()}`);
```

Go:

```go
body := strings.NewReader(`{"to":"illusion","type":"task.done","title":"Build finished"}`)
req, _ := http.NewRequest(http.MethodPost, os.Getenv("HOMEBASE_HUB_URL")+"/messages", body)
req.Header.Set("Authorization", "Bearer "+os.Getenv("HOMEBASE_HUB_TOKEN"))
req.Header.Set("Content-Type", "application/json")
resp, err := http.DefaultClient.Do(req) // check resp.StatusCode == 202
```

Request body:

| Field | Required | Rule |
|---|---|---|
| `to` | yes | A receiver's app id, or `*` for every receiver that accepts the type from you. `*` with nobody to send to is an error |
| `type` | yes | A type the receiver accepts |
| `priority` | no | `low`, `normal` (default) or `high` |
| `title` | yes | 1 to 200 characters, no control characters |
| `body` | no | At most 4000 characters; line breaks and tabs allowed |
| `data` | no | A JSON object, at most 16 KiB |

The whole request is at most 64 KiB, `application/json`, with no other fields. You cannot set the
sender: HomeBase takes it from your token.

The answer is `202`:

```json
{
  "id": "0f6c2d5e8a7b49c3b1d2e3f4a5b6c7d8",
  "createdAt": "2026-12-08T10:00:00Z",
  "deliveries": [{ "to": "illusion", "id": "0f6c2d5e8a7b49c3b1d2e3f4a5b6c7d8", "status": "delivering" }]
}
```

| Delivery status | Meaning |
|---|---|
| `delivering` | The receiver runs; HomeBase is calling its webhook |
| `queued` | Kept for the receiver; it gets it when it next runs, or reads its inbox |
| `inbox_full` | Refused: the receiver already has 500 undelivered messages (`id` is empty) |

Each receiver gets its own copy with its own `id`. `id` at the top is the first stored delivery's.
`202` means HomeBase stored the message, not that the receiver handled it.

## 5. Receive messages

HomeBase posts the envelope to your webhook:

```json
{ "version": 1, "id": "0f6c2d5e8a7b49c3b1d2e3f4a5b6c7d8", "from": "prdashboards", "to": "illusion",
  "type": "task.done", "priority": "normal", "title": "Build finished", "body": "All 214 tests passed",
  "data": { "build": 1042 }, "createdAt": "2026-12-08T10:00:00Z" }
```

`body` and `data` are left out when the sender sent none. Headers:

| Header | Value |
|---|---|
| `Content-Type` | `application/json` |
| `X-HomeBase-Message-Id` | The envelope's `id` |
| `X-HomeBase-Timestamp` | Unix seconds of this call. Every try, retry and push of a saved message gets a fresh one, so you can refuse old timestamps |
| `X-HomeBase-Signature` | `sha256=` and the hex HMAC-SHA256 of `timestamp + "." + body`, keyed with your `HOMEBASE_HUB_TOKEN` |

The same signature scheme signs the call HomeBase makes to an app's `open` path
([app-protocol.md](app-protocol.md#5-apps-with-their-own-sign-in)).

Verify the signature over the raw bytes before you trust a message: any program on the computer can
call your webhook port. Reject old timestamps if you like. Answer `2xx` to accept it.

Node:

```js
import { createHmac, timingSafeEqual } from 'node:crypto';

function verify(rawBody, headers) {
  const want = 'sha256=' + createHmac('sha256', process.env.HOMEBASE_HUB_TOKEN)
    .update(`${headers['x-homebase-timestamp']}.`).update(rawBody).digest('hex');
  const got = String(headers['x-homebase-signature'] ?? '');
  return got.length === want.length && timingSafeEqual(Buffer.from(got), Buffer.from(want));
}
```

Go:

```go
func verify(r *http.Request, body []byte) bool {
	mac := hmac.New(sha256.New, []byte(os.Getenv("HOMEBASE_HUB_TOKEN")))
	mac.Write([]byte(r.Header.Get("X-HomeBase-Timestamp") + "."))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(r.Header.Get("X-HomeBase-Signature")))
}
```

Delivery is at least once. Pushes go out in the order sent, but a message that failed all its tries
is delivered later (on your next start or from the inbox), so do not rely on strict ordering. A
failed call (not `2xx`, no answer within 5 seconds) is tried again after 1 s, 4 s and 15 s. After
that the message stays in your inbox. Use `id` to ignore a message you already handled and
`createdAt` to order messages.

## 6. Read your inbox when you start

Messages sent while you were not running, or that failed all tries, wait in your inbox. HomeBase
also pushes them to your webhook once you are ready, so reading the inbox is for apps that cannot
take a webhook or want to catch up before they listen.

```sh
curl -sS "$HOMEBASE_HUB_URL/inbox?limit=50" -H "Authorization: Bearer $HOMEBASE_HUB_TOKEN"
curl -sS -X POST "$HOMEBASE_HUB_URL/inbox/ack" \
  -H "Authorization: Bearer $HOMEBASE_HUB_TOKEN" -H "Content-Type: application/json" \
  -d '{"ids":["0f6c2d5e8a7b49c3b1d2e3f4a5b6c7d8"]}'
```

`GET /inbox` returns `{"messages": [envelope, ...]}`, oldest first, `limit` 1 to 200 (default 50).
`POST /inbox/ack` takes 1 to 200 ids and answers `{"acknowledged": [ids]}` with the ones it marked
as delivered; ids that are not yours, unknown or already delivered are left out.

### Update the program (desktop apps)

A desktop app whose approved manifest has `desktop.update` can ask HomeBase to install an update of its
own program ([app-protocol.md](app-protocol.md#updating-the-program)). The route acts only on the caller;
the request has no app id.

```sh
curl -sS -X POST "$HOMEBASE_HUB_URL/self/update" \
  -H "Authorization: Bearer $HOMEBASE_HUB_TOKEN" -H "Content-Type: application/json" \
  -d '{"version":"1.2.3"}'
```

`version` is required: digits and dots (`^[0-9]+(\.[0-9]+)*$`), at most 32 characters, no other
property. It is only shown to the owner. The answer is 202 with no body; the app is stopped next, so
save everything first. Any other answer means "not now".

## 7. Errors

Errors are `application/problem+json` with a stable `code` and, when it helps, the `field`.

| Status | Code | When |
|---|---|---|
| 400 | `invalid_body`, `invalid_request` | The request does not match the schema |
| 401 | `unauthenticated` | Missing, wrong or ended token |
| 403 | `hub_sender_not_allowed` | The receiver's `from` does not list you |
| 403 | `bad_origin`, `cross_site` | The request has an `Origin` or `Sec-Fetch-Site` header: browsers cannot call the hub |
| 404 | `hub_unknown_receiver` | No approved app with this id receives notifications |
| 403 | `hub_update_not_approved` | `self/update`: the approved manifest does not have `desktop.update` |
| 409 | `hub_not_desktop_run` | `self/update`: your run is not a desktop run |
| 409 | `hub_run_not_ready` | `self/update`: your run has not answered health yet, or is stopping |
| 409 | `hub_update_in_progress` | `self/update`: an install is already running or pending for you |
| 413 | `body_too_large` | Body over 64 KiB (1 KiB for `self/update`) |
| 415 | `unsupported_media_type` | Not `application/json` |
| 421 | `misdirected_host` | Host is not `127.0.0.1:4300` |
| 422 | `hub_invalid_message` | A title, body or data rule failed; `field` names it |
| 422 | `hub_same_app` | `to` is you |
| 422 | `hub_type_not_accepted` | The receiver does not accept this `type` |
| 422 | `hub_no_receivers` | `to` is `*` and no app accepts this from you |
| 429 | `hub_inbox_full` | The receiver has 500 undelivered messages |
| 429 | `hub_update_too_soon` | `self/update`: an install run started for you less than 10 minutes ago; wait `Retry-After` seconds |
| 429 | `rate_limited` | Over 10 requests per second (burst 30); wait `Retry-After` seconds |

## 8. Limits

| Limit | Value |
|---|---|
| Request body | 64 KiB (`self/update`: 1 KiB, checked before the schema) |
| Install runs | One per app every 10 minutes, one request per run |
| Title, body, data | 200 characters, 4000 characters, 16 KiB |
| Undelivered messages per receiver | 500 |
| Rate per app | 10 per second, burst 30 |
| Kept after delivery | The newest 1000 delivered messages, all apps together |
| Undelivered kept | 7 days |
| Webhook | 5 seconds per call, tries after 1 s, 4 s and 15 s |

## 9. Approval

`notifications` is part of what the owner approves. The approval dialog shows who may notify the
app, which types it takes and its webhook path. Changing `accepts`, `webhook` or `from` needs the
owner's approval again, like a changed start command. Until then the app does not run and receives
nothing.
