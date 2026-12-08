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
| `notifications` | no | Lets other apps notify this one: `accepts` (message types), `webhook` (path) and `from` (sender ids or `["*"]`). Additive; the protocol stays `1`. See [notifications-protocol.md](notifications-protocol.md) |

## 2. Start script rules

- Accept `--port N` and listen on `127.0.0.1:N`. With `port` set in `homebase.json`, HomeBase still
  passes it.
- Accept `--no-browser`. HomeBase opens the page itself.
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
current OS, the id, the origin, the port or the `notifications` block needs approval again.
