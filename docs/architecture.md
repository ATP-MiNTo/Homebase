# Architecture

Cross-cutting rules and the feature index. Details of each part live in
[TECH_SPEC.md](TECH_SPEC.md), and each feature gets its own doc in [features/](features/README.md)
when it is built.

## Components

```mermaid
flowchart LR
  subgraph Browser
    PAGE[HomeBase page<br/>React + TanStack Query]
    APP[App tabs<br/>id.localhost:4300]
  end
  subgraph homebase[homebase binary on 127.0.0.1:4300]
    ROUTE[Host router]
    MW[Security middleware<br/>Origin, session, CSRF, limits, schema]
    API[API handlers<br/>generated from openapi.yaml]
    SSE[SSE hub]
    REG[Registry<br/>apps folder watcher]
    SUP[Supervisor<br/>lifecycle, health, logs]
    PROC[proc<br/>process groups, job objects]
    GIT[gitops<br/>git CLI]
    PROXY[Proxy<br/>proxyrules]
    STORE[(SQLite<br/>~/.homebase/data.db)]
    SEC[(OS keychain<br/>vault.enc)]
    GHC[GitHub client<br/>netguard]
    HUB[Notification hub<br/>/hub/v1, hubrules]
    TRAY[Tray icon<br/>menu model, systray adapter]
    NEWS[Notices<br/>new notifications, in memory]
  end
  PAGE -- same-origin fetch + cookie --> ROUTE --> MW --> API
  PAGE -- EventSource --> ROUTE
  APP --> ROUTE --> PROXY --> APPS[(app processes<br/>127.0.0.1:port)]
  API --> SUP --> PROC --> APPS
  SUP --> GIT
  REG --> SUP
  SUP --> SSE
  API --> STORE
  API --> GHC
  APPS -- bearer token --> HUB
  HUB -- signed webhook --> APPS
  HUB --> STORE
  HUB --> SSE
  HUB -- in-process --> NEWS
  NEWS --> STORE
  NEWS --> SSE
  SUP -- token, running --> HUB
  SSE --> TRAY
  TRAY -- in-process --> SUP
  TRAY -- in-process --> NEWS
```

## Rules

- Bind `127.0.0.1:4300` only, and never another port.
- The browser is a remote client: every API request passes Host, Sec-Fetch-Site, Origin, session,
  CSRF, rate limit, body size and schema checks. No CORS.
- The proxy serves only `<id>.localhost:4300` names of approved apps, to ports HomeBase picked.
- Nothing in an app folder runs before approval. Commands run without a shell.
- Only `gitops` runs git, only `supervisor` and `proc` start or stop processes, only `store`
  touches SQLite, only `auth` and `github` call out, through `netguard`. The one other caller is
  `hub`, and it calls only the loopback port of an app HomeBase started (webhooks, and the `open`
  path of apps with their own sign-in link). The hub also calls the supervisor in-process, through a
  small interface, for `POST /hub/v1/self/update`; it never starts or stops a process itself.
- A normal run's job object (Windows) has `KILL_ON_JOB_CLOSE`, so HomeBase's death ends the tree.
  The install run of a desktop app that updates through HomeBase is the one job without it: only the
  approved program and its installer can outlive HomeBase, and the supervisor waits for the whole
  tree (up to 10 minutes) before it starts the app again.
- The hub is for apps, not the browser: `/hub/v1` answers on `127.0.0.1:4300` to a per-run bearer
  token and refuses requests with `Origin` or `Sec-Fetch-Site`. The GitHub token never reaches an
  app; an app's own hub token is the only HomeBase secret it gets.
- Only `autostart` writes login items (a LaunchAgent, an autostart entry or a Run key value).
- Only `tray` touches the system tray. It follows the SSE hub and calls the supervisor and launcher
  in-process, never the HTTP API.
- Only `notices` counts new notifications, in memory. It reads the database once at start; `hub`
  tells it about each stored batch, and its changes go out as one `news` SSE event, which the tray
  follows. Nothing polls.
- Data changes reach the page over SSE. The page never polls.

## Feature index

| Feature | Doc | Status |
| --- | --- | --- |
| App shell, launch and session | [features/app-shell.md](features/app-shell.md) | Built |
| Security middleware and Host routing | [features/security.md](features/security.md) | Built |
| Storage and secrets | [features/storage.md](features/storage.md) | Built |
| Apps folder and discovery | [features/discovery.md](features/discovery.md) | Built |
| Approval | [features/approval.md](features/approval.md) | Built |
| Running apps | [features/running.md](features/running.md) | Built |
| Proxy and addresses | [features/proxy.md](features/proxy.md) | Built |
| Quit and leftover apps | [features/quit.md](features/quit.md) | Built |
| Updating and rollback | [features/updating.md](features/updating.md) | Built |
| GitHub sign-in and Add from GitHub | [features/github.md](features/github.md) | Built |
| Settings | [features/settings.md](features/settings.md) | Built |
| Notifications between apps | [features/notifications.md](features/notifications.md) | Built |
| Open apps with their own sign-in | [features/open-sign-in.md](features/open-sign-in.md) | Built |
| Desktop mode (installed desktop builds, and their updates through HomeBase) | [features/desktop-apps.md](features/desktop-apps.md) | Built |
| Tray icon | [features/tray.md](features/tray.md) | Built |
| Start at login | [features/start-at-login.md](features/start-at-login.md) | Built |
