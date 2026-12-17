# HomeBase

HomeBase is a local web page that lists the web app projects in one folder and starts any of them
in one click. It is a single Go binary that serves the page at `http://homebase.localhost:4300`,
binds `127.0.0.1:4300` only, and puts each running app at `http://<id>.localhost:4300`.

- Lists every project in the apps folder that has a `homebase.json`, and shows what each one will
  run before you approve it.
- Start, stop, open and read the log of an app from the page.
- Updates an app on every Start (one `git fetch`, fast-forward only) and can run the last working
  version when an update breaks it.
- Adds apps from GitHub: sign in once, pick a repository, HomeBase clones it into the apps folder.
- Lets apps notify each other through a small local hub, with an inbox for apps that are not
  running.
- Stops every app it started when you quit.

The page works in Chrome, Edge and Firefox. Safari is not supported.

## Requirements

- Go 1.26 or newer (the `go` line of [server/go.mod](server/go.mod)).
- Node 22 or newer, and pnpm 10 (run `corepack enable`).
- git.

Node and pnpm are needed only to build the page. The result is embedded in the binary. On macOS the
menu bar icon needs a C compiler (Xcode command line tools: `xcode-select --install`); without one
HomeBase builds and runs with no icon.

## Getting started

### Windows

```bat
git clone https://github.com/ATP-MiNTo/Homebase.git
cd Homebase
scripts\start.cmd
```

Use an `https` URL to clone. You can also double-click `scripts\start.cmd`.

The script checks Go, Node and pnpm, builds only when the sources changed since the last build,
starts HomeBase and opens the page in your browser. The first start installs the web dependencies
and takes a minute or two. Later starts skip the build.

- Apps folder: `Connector\` inside the repository. Its contents are ignored by git.
- Data folder (database, logs, secrets): `%USERPROFILE%\.homebase`.

### macOS and Linux

```sh
git clone https://github.com/ATP-MiNTo/Homebase.git
cd Homebase
scripts/start.sh
```

On macOS you can also double-click `scripts/start.command`. It does the same as `start.sh`.

### Options

Every option is passed to the start script, which hands it to the binary.

| Option | Default | Meaning |
|---|---|---|
| `--apps-dir DIR` | `Connector/` in the repository | The folder whose subfolders are apps. Once you change it in Settings, the saved folder wins |
| `--data-dir DIR` | `~/.homebase` | Where HomeBase keeps its lock, database, logs and secrets |
| `--no-browser` | off | Print the launch address instead of opening the browser |
| `--no-tray` | off | Do not show the tray or menu bar icon |

The port is fixed at 4300 and has no flag. If something else holds it, HomeBase does not start and
says so; it never moves to another port.

### First start

- The data folder must be private to you. On macOS and Linux HomeBase creates it with mode 0700. On
  Windows it refuses to start when the folder grants access to accounts other than you, SYSTEM and
  Administrators, and prints the `icacls` command that fixes it.
- Secrets go in the OS keychain when one is available. When there is none, HomeBase asks for a
  passphrase in the terminal and keeps its secrets in an encrypted file instead. That prompt needs
  a terminal, so run the script from one the first time.
- The launch address contains a one-time token in its fragment. The browser opens it for you. With
  `--no-browser` HomeBase prints it.

### Tray icon

While HomeBase runs, an icon shows in the system tray (menu bar on macOS). Its menu says whether
HomeBase runs, opens the page or a running app, stops all apps and quits. Start with `--no-tray`
to hide it. On Linux the icon needs a desktop with a StatusNotifier host (KDE, or GNOME with the
AppIndicator extension); elsewhere HomeBase runs without it.

### Start at login

In Settings, tick **Start HomeBase when I sign in**. HomeBase then starts at every sign-in with
only the tray icon, and the page opens from the tray menu. It uses the same binary and the same
`--data-dir` and `--apps-dir` you started it with; if HomeBase moves, turn the box off and on again.
Untick it to remove the login item. On Windows a console window may flash briefly at sign-in, then HomeBase runs in the tray. On macOS
the login item carries the `PATH` HomeBase had when you ticked the box, so Homebrew tools are found.

### Log file

HomeBase writes its log to the terminal and to `logs/homebase.log` in the data folder
(`~/.homebase` by default), readable by you only. At 5 MB the file moves to `homebase.log.1` and a
new one starts, so the log never takes more than about 10 MB.

### Stopping

Press **Quit HomeBase** on the page, or choose it in the tray menu. It lists the apps that will stop, and Enter confirms. Closing
the browser tab does not stop HomeBase. Ctrl+C in the terminal stops HomeBase and every app it
started, without the dialog. If HomeBase ever dies and leaves apps running, the page offers to stop
them at the next start.

## Adding an app

1. Put the project in the apps folder: clone it there, or use Add from GitHub (see below). Each
   subfolder is one app, and it needs a `.git` folder.
2. Add a `homebase.json` at the root of the project (next section).
3. Open HomeBase. The app shows as "New, review before running". Press Review, read what will run
   and approve it.
4. Press Start.

A folder without `homebase.json` is listed as "Not set up". An invalid file is shown with the
exact field and the reason, and the app cannot start. Two apps with the same `id` are both blocked
until one is renamed or removed.

### homebase.json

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

The file is at most 16 KiB and any field not listed here is an error.

| Field | Required | Rule |
|---|---|---|
| `protocol` | yes | The number `1` |
| `id` | yes | 1 to 32 characters of `a-z`, `0-9` and `-`, not starting or ending with `-`, and not `homebase`. It becomes `<id>.localhost:4300`. Never change it: the address, and the app's browser data, change with it |
| `name` | yes | 1 to 60 characters, shown in the list |
| `branch` | yes | The git branch HomeBase updates from. Must be a valid branch name |
| `start.unix` | yes | Command and arguments for macOS and Linux, 1 to 32 items, run from the repository root |
| `start.windows` | yes | The same, for Windows |
| `health` | no | A path that answers with a status below 500 when the app is ready. Default `/` |
| `requires` | no | Minimum tool versions: `git`, `go`, `node`, `pnpm`, each as `">=X"`, `">=X.Y"` or `">=X.Y.Z"` |
| `port` | no | A fixed port from 1024 to 65535, not 4300. The app is then not proxied and opens at `http://127.0.0.1:<port>`. For apps tied to a port, such as an OAuth callback |
| `open` | no | A path HomeBase calls to get a sign-in link (see below) |
| `desktop` | no | Where the installed desktop build is, per OS (`windows`, `macos`, `linux`). When it is installed, Start runs it instead of `start` (see [docs/app-protocol.md](docs/app-protocol.md#6-desktop-mode)) |
| `notifications` | no | Lets other apps notify this one (see Notifications) |

Paths (`health`, `open`, `notifications.webhook`) start with `/`, contain no `//`, no space, no
`#` and no backslash, and are at most 256 characters.

Commands run without a shell, with the arguments exactly as written. Use `["cmd", "/c", ...]` when
a Windows script needs the command interpreter.

### What the start script must do

HomeBase appends `--port N --no-browser` to the start command. The script must:

- Accept `--port N` and listen on `127.0.0.1:N`. The port is an argument, not an environment
  variable.
- Accept `--no-browser`. HomeBase opens the page itself.
- Keep Host and Origin checks for `127.0.0.1:N`. The proxy sends `Host: 127.0.0.1:N`; the address
  the browser used is in `X-Forwarded-Host` and `HOMEBASE_URL`.
- Serve a built version, and build only when the source changed.
- Never run git. HomeBase fetches and updates.
- Exit non-zero on failure with the reason on stderr, ask for no input and stop cleanly when the
  process is ended.

HomeBase sets these environment variables and removes every other `HOMEBASE_*` variable:

| Variable | Value |
|---|---|
| `HOMEBASE` | `1` |
| `HOMEBASE_URL` | The address the app is opened at, for example `http://illusion.localhost:4300` |
| `HOMEBASE_HUB_URL` | `http://127.0.0.1:4300/hub/v1` |
| `HOMEBASE_HUB_TOKEN` | A secret for this run of the app, used by the notification hub. Never log or share it |

The full rules are in [docs/app-protocol.md](docs/app-protocol.md).

### Approval

Nothing in an app folder runs before you approve it. The approval covers the app id, its folder,
its origin URL, the start command for the current OS, the port, the `desktop` path for the current OS and the
`notifications` block. When
any of these change, for example after an update, the app shows "Needs review" and does not run
until you approve again.

`health`, `open`, `name`, `branch` and `requires` are not part of the approval. They only name a
path on the app's own port, a label, a branch to update from, or a tool check.

## Apps with their own sign-in

Some apps protect their page with a one-time sign-in link that their start script normally opens in
the browser. HomeBase starts apps with `--no-browser`, so such an app adds an `open` path:

```json
{ "open": "/homebase/open" }
```

When you press Open, or Start, HomeBase sends a signed `POST` with the body `{}` to
`http://127.0.0.1:<port>/homebase/open`. The signature is in `X-HomeBase-Signature` (with
`X-HomeBase-Timestamp`) and is made with the app's `HOMEBASE_HUB_TOKEN`. The app verifies it and
answers `200` with:

```json
{ "path": "/auth/launch#t=<one-time token>" }
```

HomeBase redirects the browser to the app's own address plus that path. It waits 5 seconds. If
the app does not answer, or answers anything else, HomeBase opens the plain address. HomeBase
never logs, stores or shows the path, and the app must not print it either.

See [docs/app-protocol.md](docs/app-protocol.md#5-apps-with-their-own-sign-in) for the request
rules and code, and [docs/features/open-sign-in.md](docs/features/open-sign-in.md) for how it is
built.

## Updates and rollback

Each time you press Start, HomeBase runs one `git fetch` of the app's branch. If the working tree
is clean, the folder is on that branch and the update is a fast-forward, HomeBase fast-forwards. It
never stashes, resets, cleans or discards local changes.

Otherwise it skips the update, tells you why on the card (local changes, another branch, diverged,
offline, no access, SSH remote blocked by the repo's git config, or the fetch failed) and starts
the app as it is. A changed start command after an update asks for approval again before anything
runs.

If an update breaks the app, the card offers **Run last working version**. It checks out the commit
that last came up and runs it. The next Start returns the folder to its branch and updates again.
The offer is kept in memory, so it is gone after HomeBase restarts.

Use `https` remotes for your apps. HomeBase's GitHub sign-in works only for `https://github.com/`
origins. An SSH origin is skipped whenever the repo's git config has a key HomeBase does not trust
(for example `url.*.insteadOf`, `http.*`, `core.sshCommand` or `credential.*`), and the card says
the repo's git config blocks its SSH remote and to use an https remote. To switch an app:

```sh
git remote set-url origin https://github.com/<owner>/<repo>.git
```

Details are in [docs/features/updating.md](docs/features/updating.md).

## GitHub sign-in and Add from GitHub

Signing in is optional. Without it, public repositories and anything your own git credentials can
reach still clone and update. With it, Add from GitHub lists the repositories you can reach and
clones the one you pick into the apps folder, over https.

Set up a GitHub App once:

1. In GitHub, create a GitHub App with the callback URL
   `http://127.0.0.1:4300/oauth/github/callback`, and the read-only repository permissions
   Contents and Metadata. Nothing else.
2. Install it on the account or organisation that owns your app repositories.
3. In HomeBase, open Settings and enter the app's client ID and client secret.
4. Press the sign-in link in Settings and approve it on GitHub.

If you prefer, paste a classic personal access token with the `repo` scope in Settings instead.
HomeBase only reads with it.

The token is kept only in the encrypted vault. It is given to git for one command at a time, never
written to a URL or git config, never shown on the page and never given to an app. The repository
list is fetched at most once every five minutes, and only when you open Add from GitHub or press
Refresh.

Details are in [docs/features/github.md](docs/features/github.md).

## Notifications between apps

Every app HomeBase starts can send a message to another app. HomeBase delivers it to the receiver's
webhook while the receiver runs, and keeps it in the receiver's inbox when it does not. The
Notifications button on the page shows the messages.

An app that wants to receive adds a `notifications` block. An app that only sends needs nothing.

```json
{
  "notifications": {
    "accepts": ["task.done", "alert"],
    "webhook": "/homebase/notify",
    "from": ["prdashboards"]
  }
}
```

| Field | Required | Rule |
|---|---|---|
| `accepts` | yes | 1 to 32 unique message types, lower case words joined by `.` or `-`, at most 64 characters each |
| `webhook` | yes | The path on the app that takes `POST`ed messages |
| `from` | yes | 1 to 64 app ids that may notify this app, or exactly `["*"]` for every app |

The approval dialog shows who may notify the app, the types it takes and its webhook. Changing the
block needs approval again.

Apps call the hub at `HOMEBASE_HUB_URL` with `HOMEBASE_HUB_TOKEN` as a bearer token. The hub only
accepts requests from other programs on this computer, never from a browser.

| Endpoint | Use |
|---|---|
| `GET /hub/v1/receivers?type=` | Apps that may be notified by you, optionally those that accept a type |
| `POST /hub/v1/messages` | Send a message. Answers `202` |
| `GET /hub/v1/inbox?limit=` | Read your undelivered messages, oldest first. `limit` is 1 to 200, default 50 |
| `POST /hub/v1/inbox/ack` | Mark messages as handled. Body `{"ids": [...]}` |

Send a message:

```sh
curl -sS -X POST "$HOMEBASE_HUB_URL/messages" \
  -H "Authorization: Bearer $HOMEBASE_HUB_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"to":"illusion","type":"task.done","title":"Build finished","body":"All 214 tests passed"}'
```

The message has `to` (an app id, or `*`), `type`, optional `priority` (`low`, `normal`, `high`),
`title` (1 to 200 characters), optional `body` (up to 4000 characters) and optional `data` (a JSON
object up to 16 KiB). The sender is taken from the token.

HomeBase posts each message to the receiver's webhook with three headers:
`X-HomeBase-Message-Id`, `X-HomeBase-Timestamp` and `X-HomeBase-Signature`. The signature is
`sha256=` and the hex HMAC-SHA256 of `timestamp + "." + body`, keyed with the receiver's
`HOMEBASE_HUB_TOKEN`. Verify it over the raw body before you trust a message.

- Delivery is at least once. A call that fails or takes over 5 seconds is tried again after 1, 4
  and 15 seconds. After that the message stays in the inbox. Use the message `id` to ignore
  duplicates.
- A receiver holds at most 500 undelivered messages, kept for 7 days.
- Each app may make 10 requests per second, with a burst of 30. The request body is at most 64 KiB.

The full protocol, with error codes and receiving examples, is in
[docs/notifications-protocol.md](docs/notifications-protocol.md).

## Security

- HomeBase binds `127.0.0.1:4300` only. Every API request checks Host, Origin, session, CSRF, rate
  limit, body size and schema.
- The proxy serves only `<id>.localhost:4300` names of approved, running apps.
- Nothing in an app folder runs before you approve it. Commands run without a shell, with fixed
  arguments.
- Tokens live only in the vault, or the passphrase file. They are never in logs, API answers, git
  config, URLs or an app's environment. The one exception is an app's own per-run hub token, which
  is kept in memory and ends with the run.
- The hub is for apps only: bearer token, no browser, its own rate limit.

More in [docs/features/security.md](docs/features/security.md).

## Development

Run these from the repository root unless noted.

```sh
pnpm install                    # once (workspace: web, e2e)
pnpm gen                        # regenerate Go and TS code from api/openapi.yaml and api/hub-openapi.yaml
go test -race ./...             # from server/ (needs cgo for -race)
golangci-lint run               # lint, from server/
node scripts/check-coverage.mjs # 90% coverage gate for the pure packages
pnpm typecheck                  # also: lint, format:check, test:web, build
pnpm docs-check                 # feature docs, links, index
pnpm version-check              # VERSION and CHANGELOG; add `--base origin/main` to compare
pnpm e2e                        # Playwright against the e2e build with fakes
```

Layout:

- `api/` - the API contracts. Go and TypeScript types are generated from them, never edited by
  hand.
- `server/` - the Go module: `cmd/homebase` and `internal/...`.
- `web/` - the Vite, React and TypeScript page, embedded into the binary.
- `e2e/` - Playwright specs for boundary flows.
- `scripts/` - the start scripts and the check scripts.
- `Connector/` - the default apps folder. Its contents are ignored by git.
- `docs/` - product and technical docs.

Docs:

- [docs/PRD.md](docs/PRD.md) - what HomeBase is for.
- [docs/TECH_SPEC.md](docs/TECH_SPEC.md) - how it is built.
- [docs/app-protocol.md](docs/app-protocol.md) - how a project joins HomeBase.
- [docs/notifications-protocol.md](docs/notifications-protocol.md) - how apps notify each other.
- [docs/architecture.md](docs/architecture.md) - cross-cutting rules and the feature index.
- [docs/features/](docs/features/README.md) - one doc per feature. Change the doc together with the
  feature.

Every merged change bumps `VERSION` and adds a dated entry at the top of
[CHANGELOG.md](CHANGELOG.md). A feature raises the minor number; a fix, docs or chore raises the
patch number. Read [CLAUDE.md](CLAUDE.md) for the repository rules.
