# HomeBase App Protocol

Version 1. How a project joins HomeBase. Background: [PRD.md](PRD.md).

## 1. Add `homebase.json` at the repo root

```json
{
  "protocol": 1,
  "id": "illusion",
  "name": "Project Illusion",
  "branch": "main",
  "start": {
    "unix": ["sh", "scripts/start.sh"],
    "windows": ["cmd", "/c", "scripts\\start.cmd"]
  },
  "health": "/",
  "requires": { "node": ">=22", "pnpm": ">=10" }
}
```

| Field | Required | Rule |
|---|---|---|
| `protocol` | yes | `1` |
| `id` | yes | `a-z`, `0-9` and `-`, 1 to 32 characters. Becomes `<id>.localhost:4300`. Never change it: the address, and the app's browser data, change with it |
| `name` | yes | Shown in the list |
| `branch` | yes | The branch HomeBase updates from |
| `start.unix` | yes | Command and arguments for macOS and Linux, run from the repo root without a shell |
| `start.windows` | yes | Same, for Windows |
| `health` | no | Path that answers below 500 when the app is ready. Default `/` |
| `requires` | no | Tools and minimum versions. Known: `git`, `go`, `node`, `pnpm` |
| `port` | no | Fixed port. The app is then not proxied and opens at `127.0.0.1:<port>`. Only for apps tied to a port, such as an OAuth callback |
| `open` | no | Path HomeBase calls to get a sign-in link when the owner opens the app, for apps with their own one-time sign-in. Same rules as `health`. Not part of the approval. See [section 5](#5-apps-with-their-own-sign-in) |
| `desktop` | no | Names the installed desktop build of the app per OS, so HomeBase starts it instead of the start command. Part of the approval. See [section 6](#6-desktop-builds) |
| `notifications` | no | Lets other apps notify this one: `accepts` (message types), `webhook` (path) and `from` (sender ids or `["*"]`). Additive; the protocol stays `1`. See [notifications-protocol.md](notifications-protocol.md) |

## 2. Start script rules

- Accept `--port N` and listen on `127.0.0.1:N`. With `port` set in `homebase.json`, HomeBase still
  passes it.
- Accept `--no-browser`. HomeBase opens the page itself: at the app's address, or, for an app with
  an `open` path, at the sign-in link the app answers to it ([section 5](#5-apps-with-their-own-sign-in)).
- Keep your Host and Origin checks for `127.0.0.1:N`. The proxy sends `Host: 127.0.0.1:N`; the
  browser's address is in `X-Forwarded-Host` and `HOMEBASE_URL` if you need it for absolute URLs.
- Serve a built version. Build only when the source changed.
- Never run git. HomeBase fetches and updates.
- Exit non-zero on any failure, with the reason on stderr.
- Write progress to stdout and errors to stderr. No prompts and no interactive input.
- Stop cleanly when the process is ended.

## 3. What HomeBase sets

| Variable | Value |
|---|---|
| `HOMEBASE` | `1` |
| `HOMEBASE_URL` | The address the app is opened at, for example `http://illusion.localhost:4300` |
| `HOMEBASE_HUB_URL` | `http://127.0.0.1:4300/hub/v1`, where the app sends messages to other apps |
| `HOMEBASE_HUB_TOKEN` | A secret for this run of the app. It identifies the app to the hub and signs the messages HomeBase sends to it; it ends with the run. Do not log or share it. See [notifications-protocol.md](notifications-protocol.md) |

Any other `HOMEBASE_*` variable is removed from the environment, so HomeBase's GitHub token never
reaches an app. The hub token is the only HomeBase secret an app gets.

## 4. Approval

A new app runs only after the owner approves it in HomeBase. A change to the start command for the
current OS, the id, the origin, the port, the `desktop` path for the current OS or the `notifications` block needs approval again. `health` and `open` are not part of
the approval: they only name a path on the app's own port.

## 5. Apps with their own sign-in

An app that protects its page with a one-time sign-in link, which its start script normally opens,
cannot do that under HomeBase (`--no-browser`). Add `"open": "/homebase/open"` to `homebase.json`.
When the owner presses Open, or Start, HomeBase asks the running app for a link and sends the
browser there.

Request, from HomeBase to `http://127.0.0.1:<port><open>`:

| | |
|---|---|
| Method and body | `POST` with the body `{}` |
| `Content-Type` | `application/json` |
| `X-HomeBase-Timestamp` | Unix seconds, now |
| `X-HomeBase-Signature` | `sha256=` and the hex HMAC-SHA256 of `timestamp + "." + body`, keyed with your `HOMEBASE_HUB_TOKEN`: the scheme of [notifications-protocol.md](notifications-protocol.md#5-receive-messages) |

HomeBase waits 5 seconds, does not follow redirects and does not use a proxy. Verify the signature
over the raw body before you answer, and refuse a timestamp more than 5 minutes from now: any
program on the computer can call your port.

Answer `200` with `{"path": "/auth/launch#t=<one-time token>"}`. HomeBase reads at most 4 KiB. The
path must start with exactly one `/` (not `//`), be at most 2048 bytes and have no control
character, space or backslash; `?` and `#` are fine. HomeBase redirects the browser to your own
address (`HOMEBASE_URL`, or `127.0.0.1:<port>` with a fixed `port`) plus the path. It never takes
the address from your answer.

When the call fails (not `200`, bad JSON, a bad path, no answer, the app not running) HomeBase
opens the plain address and logs a warning with your app id and a short reason, never the answer.
The page then shows whatever your app shows without a link.

The path holds a secret. HomeBase does not log, store or publish it. Do the same: never print the
sign-in link to stdout or stderr when `HOMEBASE=1`, because HomeBase shows app output in its log
panel and keeps it in `last.log`. Make the token single use and short lived.

Node:

```js
import { createHmac, timingSafeEqual } from 'node:crypto';

app.post('/homebase/open', express.raw({ type: '*/*', limit: '1kb' }), (req, res) => {
  const ts = String(req.get('x-homebase-timestamp') ?? '');
  const want = 'sha256=' + createHmac('sha256', process.env.HOMEBASE_HUB_TOKEN)
    .update(`${ts}.`).update(req.body).digest('hex');
  const got = String(req.get('x-homebase-signature') ?? '');
  const fresh = Math.abs(Date.now() / 1000 - Number(ts)) < 300;
  if (!fresh || got.length !== want.length || !timingSafeEqual(Buffer.from(got), Buffer.from(want))) {
    return res.sendStatus(401);
  }
  res.json({ path: `/auth/launch#t=${newOneTimeToken()}` });
});
```

Go:

```go
func open(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<10))
	ts := r.Header.Get("X-HomeBase-Timestamp")
	sec, perr := strconv.ParseInt(ts, 10, 64)
	mac := hmac.New(sha256.New, []byte(os.Getenv("HOMEBASE_HUB_TOKEN")))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if err != nil || perr != nil || time.Since(time.Unix(sec, 0)).Abs() > 5*time.Minute ||
		!hmac.Equal([]byte(want), []byte(r.Header.Get("X-HomeBase-Signature"))) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"path": "/auth/launch#t=" + newOneTimeToken()})
}
```

## 6. Desktop builds

An app that ships as an installed desktop program (for example a Tauri build) can say where the
program is. The clone stays the app's home: HomeBase still finds it there, approves it and gives it
its id and hub token. Add a `desktop` object with a path for each OS that has an installed build:

```json
"desktop": {
  "windows": "%LOCALAPPDATA%\\Programs\\Project Illusion\\project-illusion.exe",
  "macos": "/Applications/Project Illusion.app/Contents/MacOS/project-illusion"
}
```

| Key | Rule |
|---|---|
| `windows` | At most 260 characters, ending in `.exe`. Starts with exactly `%LOCALAPPDATA%\Programs\` or `%ProgramFiles%\`. Backslashes only, no `..`, no other `%`, no control or invisible characters |
| `macos` | Exactly `/Applications/<name>.app/Contents/MacOS/<file>` or `~/Applications/<name>.app/Contents/MacOS/<file>`. At most 512 characters, no `..`, no control or invisible characters |

At least one key is required and no other key is allowed.

- When `desktop` names a path for this OS and the file exists, Start runs it: no `git fetch`, no
  update, no `requires` check, and no browser tab opened by HomeBase. The program updates itself.
- When the block has no path for this OS, or the file is not installed, Start runs the `start`
  command as in section 2. Nothing else changes.
- The program gets exactly `--port N` and the variables of section 3, with the app folder as its
  working directory. Listen on `127.0.0.1:N` and answer `health` as usual. It is not given
  `--no-browser`, because it opens its own window; the proxy and `open` work as for any app.
- HomeBase expands `%LOCALAPPDATA%`, `%ProgramFiles%` and `~` itself. The file must be a regular file,
  and after following links it must still be inside that install folder, or it is not used.
- The path is part of the approval. The owner sees "Runs the installed program at <path>".
- Stop on Windows asks the program's top-level windows to close (WM_CLOSE) and waits up to 10 seconds
  before ending it. Handle the close request and exit. On macOS and Linux it gets SIGTERM.
- If the app is already open without HomeBase, a second launch usually hands over to that copy and
  exits. Exit with code 75 in that case. Exit 0 before the first health answer is read the same way.
  HomeBase then shows "<app name> is already open without HomeBase. Close it, then start it here so it
  gets notifications." The copy that was already open has no hub token, so it cannot get notifications.
- A HomeBase from before this field refuses a `homebase.json` with a `desktop` object (unknown field),
  and lists the app as invalid. Use it only with a HomeBase that has it.
