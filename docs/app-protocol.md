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
| `desktop` | no | Names the installed desktop build of the app per OS (`windows`, `macos`, `linux`), so HomeBase starts it instead of the start command. Part of the approval. See [section 6](#6-desktop-mode) |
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

## 6. Desktop mode

An app that ships as an installed desktop program (for example a Tauri or Electron build) can name
that program in `homebase.json`. HomeBase then starts the installed program instead of the `start`
command. The clone stays the app's home: HomeBase still finds it there, approves it and gives it its
id, origin and hub token. This section is the whole contract for the app builder. In it, "the desktop
build" is the installed program.

### When Start uses the desktop build

- The `desktop` block names a path for the OS HomeBase runs on, and that file is installed and usable
  (see the rules below). Then Start runs it: no `git fetch`, no update, no `requires` check and no
  browser tab opened by HomeBase. The program has its own window.
- Otherwise Start runs the `start` command as in section 2, and nothing else changes. A path that is
  not usable is logged as "desktop build not used".
- "Run last working version" is always a source run, because it checks out an older commit of the
  clone.

### The `desktop` block

```json
"desktop": {
  "windows": "%LOCALAPPDATA%\\My App\\My App.exe",
  "macos": "/Applications/My App.app/Contents/MacOS/My App",
  "linux": "/usr/bin/my-app",
  "update": "homebase"
}
```

Use the real installed paths: check each one after installing the build.

At least one of `windows`, `macos` and `linux` is required. `update` is optional and its only accepted
value is the string `"homebase"` (see "Updating the program"); it is not a path, so `{"update":
"homebase"}` alone is invalid. Any other key makes the app invalid, and so does any other value or
type of `update`. A key for another OS is ignored.
Every path has at most 260 characters (`windows`) or 512 (`macos`, `linux`), is valid UTF-8, and has no
control or invisible characters. Prefixes are exact; there is no other variable and no other `~`
expansion (`%ProgramFiles(x86)%` and `~user/` are not accepted).

| Key | Accepted shapes |
|---|---|
| `windows` | `%LOCALAPPDATA%\<folder>\...\<name>.exe` or `%ProgramFiles%\<folder>\...\<name>.exe`. The variable name is not case sensitive. Backslashes only, nonempty segments, no `.` or `..`, none of `: * ? " < > \|`, no `%` after the prefix, ending in `.exe` |
| `macos` | `/Applications/<name>.app/Contents/MacOS/<file>` or `~/Applications/<name>.app/Contents/MacOS/<file>`. Exactly that depth, no `.` or `..` |
| `linux` | `/usr/bin/<file>` (one segment), `/opt/<folder>/.../<file>` (at least two segments), `~/.local/bin/<file>` (one segment) or `~/Applications/<file>` (one segment). Case sensitive, forward slashes only, no backslash, no `%`, nonempty segments, no `.` or `..` |

What HomeBase expands is only the prefixes `%LOCALAPPDATA%\` and `%ProgramFiles%\` (from the
environment; both `%LOCALAPPDATA%` and `%ProgramFiles%` must be set and absolute),
`/Applications`, `~/Applications`, `/usr/bin`, `/opt` and `~/.local/bin` (`~` is the user's home
folder).

HomeBase uses the file only when it is a regular file (and, on Linux, has an execute bit), and after
following links it is still inside the install folder its path starts in. Otherwise the start falls
back to a source run.

The path is part of the approval, for the OS HomeBase runs on. The owner sees "Runs the installed
program at <path>" and approves again when it changes. So is `update`, when the app has a path for
this OS: the owner then also sees "Can replace its own program with updates it verifies itself.
HomeBase restarts it after the install." and approves again when the key is added or removed.

### Where common packagers install

Check the real installed path on each OS: it depends on the packager's settings.

| Packager and install | Value |
|---|---|
| Tauri 2, NSIS `currentUser` (default) | `windows`: `%LOCALAPPDATA%\<productName>\<mainBinaryName>.exe` |
| Tauri 2, MSI, or NSIS `perMachine` | `windows`: `%ProgramFiles%\<productName>\<mainBinaryName>.exe` |
| Electron-builder, NSIS per user | `windows`: `%LOCALAPPDATA%\Programs\<productName>\<productName>.exe` |
| `.app` dragged from a dmg | `macos`: `/Applications/<productName>.app/Contents/MacOS/<mainBinaryName>` |
| Tauri `.deb` or `.rpm` | `linux`: `/usr/bin/<binary>` |
| Electron-builder `.deb` | `linux`: `/opt/<productName>/<binary>` |
| AppImage | `linux`: `~/.local/bin/<name>` (copied there with `chmod +x`, under a stable name without the version) or `~/Applications/<name>` |

### Launch

The program is started without a shell, with the app folder (the clone) as its working directory and
exactly one argument pair, `--port N`. It never gets `--no-browser` and never the manifest's `start`
arguments. Its environment is HomeBase's, without any `HOMEBASE*` variable, plus `HOMEBASE=1`,
`HOMEBASE_URL` and, when the app gets a hub token, `HOMEBASE_HUB_URL` and `HOMEBASE_HUB_TOKEN`
(section 3 says what they mean). When the approved manifest has `"update": "homebase"`, it also gets
`HOMEBASE_DESKTOP_UPDATE=1`. No source run and no install run gets that variable. Its stdout and
stderr go to the app's log in HomeBase, as for a source run, so never print a secret.

### Port and health

- Listen on `127.0.0.1:N`, not `0.0.0.0`, and serve the app's page and `health` on that port.
- HomeBase sends `GET http://127.0.0.1:N<health>` at once and then every second, with a 2 second
  timeout and without following redirects. Any status below 500 means ready, and the checks stop.
- If the program is not ready after 10 minutes, HomeBase stops it and the start fails.
- If another program takes the port before the app is ready and the manifest has no fixed `port`,
  HomeBase starts the program once more on a new port. With a fixed `port` there is no retry.
- The program's window should load `http://127.0.0.1:N/` itself. HomeBase's Open button still goes to
  the app's proxied address (or `127.0.0.1:<port>` with a fixed `port`), or to its sign-in link when
  the app has `open`, as for any app.

### Stop and close

- Windows: HomeBase posts WM_CLOSE to the program's visible top-level windows (the hidden ones when none
  is visible), waits 10 seconds, then ends the whole job. Handle the close and exit. Owned windows and
  tool windows (`WS_EX_TOOLWINDOW`) are not closed, so the main window must be neither. Under HomeBase
  do not hide to the tray on close. A program with no such window is ended at once, without the wait.
- macOS and Linux: SIGTERM to the process group, then SIGKILL after 10 seconds. Handle SIGTERM and exit.
  On macOS the app must quit, not just close its window.
- A leftover run from an earlier HomeBase is ended with SIGTERM and then SIGKILL on macOS and Linux and
  with `taskkill /T /F` on Windows.
- Quitting HomeBase stops a desktop run the same way as Stop.

### Already open

If a copy of the program is already running (a single-instance program), the second launch must exit
before it answers `health`, with code 75 (preferred) or 0. HomeBase then shows "<name> is already open
without HomeBase. Close it, then start it here so it gets notifications." and does not retry. Any other
exit code before the program is ready is the normal failure. An exit after ready is a normal stop (code
0) or a failure. With a fixed `port` the copy that was already open may answer the health check first,
so prefer no fixed `port`.

### Updating the program

HomeBase never downloads, checks or installs an update. The app owns its updater, its installer and
its keys. Without the opt-in below, do not install an update or restart the program from inside it
when `HOMEBASE=1`, because a restart ends the run HomeBase is watching and loses the hub token; checking
for an update and telling the user is fine. With the opt-in, the app can ask HomeBase to run its
installer mode. Source runs are unchanged: they update through git on every Start.

1. **Opt-in.** `"desktop": { "update": "homebase", ... }`, part of the approval. HomeBase then sets
   `HOMEBASE_DESKTOP_UPDATE=1` on the app's desktop runs. Without it the route below answers 403.
2. **Request.** After the app has its update saved and verified, it sends
   `POST /hub/v1/self/update` with `{"version": "1.2.3"}` ([notifications-protocol.md](notifications-protocol.md)
   has the route, its limits and its errors). The version is digits and dots, at most 32 characters,
   and is only shown to the owner. Any answer other than 202 means "not now": keep the update and ask
   again on a later start. After 202 the app is stopped at once, so finish saving first.
3. **Stop.** HomeBase stops the run as for Stop (section "Stop and close"): handle the close and exit.
4. **Install run.** When the program has exited, HomeBase runs the approved program with exactly one
   argument, `--install-update`, the app folder as working directory, no `--port`, no hub token, no
   `HOMEBASE_DESKTOP_UPDATE` and no shell. On Windows it runs in a fresh job object that does not end
   its processes when HomeBase exits, with no breakaway; on macOS and Linux in its own process group.
   Its output goes to the app's log.
5. **Install mode rules.** No window, no server, no network, no credential store opened, no user
   scripts, plugins or shell commands, no relaunch by the installer, no admin prompt (a permission
   failure is a failure code). Take the single-instance lock first and exit 75 when another copy is
   open. Write a few fixed log lines, never paths from the network, release notes or secrets.
6. **Exit codes in install mode.**

   | Code | Meaning | HomeBase then |
   |---|---|---|
   | `0` | The install ran, or was handed to an installer | Starts the app normally |
   | `76` | Nothing to install, or the saved file does not verify | Starts the app normally |
   | `75` | Already open, nothing touched | Starts nothing; shows the "already open" message |
   | other | Failed before anything was installed | Failed, "The update did not install (code N)." with the last log lines; starts nothing |

7. **HomeBase waits for the whole tree.** After the program exits, HomeBase waits until the job or
   process group is empty, up to 10 minutes. The program's own exit is never the end of the install,
   because many installers close the running program before they copy files. So the program may start an
   installer and exit at once, or wait for it if it can; both work. After 10 minutes HomeBase ends the
   tree and shows Failed, "The update did not finish in 10 minutes."
8. **After the tree is empty.** On 0 or 76 HomeBase starts the app through the normal desktop launch
   (new port, new hub token). If the program file is missing or unusable then, the card shows Failed,
   "The program is missing after the update.", and HomeBase does not fall back to a source run.
9. **The app reports its own result.** HomeBase cannot know whether an installer succeeded. The app
   decides on its next start, for example by comparing its version with the saved update, and shows
   what is new or offers the update again.
10. **While it installs.** The card shows Updating, "Installing update 1.2.3". Stop and Restart are
    refused (the page hides them); the install ends by itself. Quit waits for it, up to what is left of
    the 10 minutes. HomeBase starts at most one install run per app every 10 minutes (kept in memory), and
    one request per run. If HomeBase itself ends during an install, the install run keeps going, and the
    next HomeBase leaves it alone while its process is alive.

HomeBase writes "install requested" and "install finished" to its own log with the app id, the version
and the exit code, so the owner can see when a program changed.

#### Security rules for app builders

The contract has to be safe for apps that hold credentials and for apps that may run shell commands
later. HomeBase enforces its half; these are the rules for the app's half.

| Risk | Rule |
|---|---|
| A web page or another app triggers an update | Send the request from the native side, with the bearer token of the running app. The route refuses requests with `Origin` or `Sec-Fetch-Site`, acts only on the caller and has no app id in the request. Never expose the request to page JavaScript |
| The request steers what runs | Send only a version string. No path, URL, argument or environment comes from the app: HomeBase runs only the approved path with the fixed argument `--install-update`, without a shell |
| Restart loops | One update per run and at most one install run per app every 10 minutes. Do not ask again at once after a 409 or 429 |
| Secrets reach the installer | The install run gets no hub token and no port. Start the installer with a minimal environment and never pass your own credentials, tokens or config to it |
| A tampered installer runs | Verify the installer's signature with a key built into the program. Write the verified bytes to the app's own per-user folder (never the shared temp folder), verify again right before launch, and start it by absolute path, without a shell, with fixed arguments. HomeBase never handles installer bytes, keys or release URLs |
| Install mode does more than install | Do nothing beyond rule 5. Log fixed lines only |
| An elevated installer escapes the job | Per-user installs only. An installer that asks for elevation is outside the contract |
| A HomeBase crash leaves a process running | Only the install run's job lacks the end-on-close limit, so only the approved program and its installer can outlive HomeBase. Normal runs end with HomeBase |

The approval covers the path, not the file's contents, which is already true of desktop mode. For an app
that holds credentials, trust in an update rests on the app's own signing key. Keep that key out of the
repository and out of CI logs, and prefer an offline or hardware-held key.

### Notifications

They work as for a source run ([notifications-protocol.md](notifications-protocol.md)). HomeBase posts
to the app's own webhook path (for example `/homebase/notify`) on its port, signed with
`X-HomeBase-Signature: sha256=` and the hex HMAC-SHA256 of `timestamp + "." + body` keyed with
`HOMEBASE_HUB_TOKEN`, with `X-HomeBase-Timestamp` and `X-HomeBase-Message-Id`. The app sends messages by
posting to `HOMEBASE_HUB_URL` with `Authorization: Bearer $HOMEBASE_HUB_TOKEN`. The hub refuses a
request that has an `Origin` or `Sec-Fetch-Site` header, so call it from the native or back-end side,
not from the page JavaScript in the webview.

### Compatibility

A HomeBase from before this field refuses a `homebase.json` with a `desktop` object (unknown field) and
lists the app as invalid. A HomeBase from before 0.14.0 refuses the `linux` key the same way, so use it
only with 0.14.0 or later. A HomeBase from before 0.15.0 refuses
`desktop.update` the same way (unknown key), so use it only with 0.15.0 or later.
