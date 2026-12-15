# Apps folder and discovery

Status: Built. PRD: [5.1](../PRD.md#51-apps-folder-and-discovery). Spec: [5](../TECH_SPEC.md#5-apps-folder-and-manifest). Related: [approval.md](approval.md), [desktop-apps.md](desktop-apps.md), [settings.md](settings.md), [storage.md](storage.md), [notifications.md](notifications.md).

## Purpose

Every folder in the apps folder is an app. HomeBase watches the folder, reads each app's
`homebase.json` and keeps the app list in memory, so the page shows new, changed and removed apps
without a refresh and without polling.

## Data model

- Setting `apps_dir` (see [settings.md](settings.md)), default `<repo>/Connector` from the start
  scripts, `~/HomeBase/apps` without `--apps-dir`.
- `apps` table: one row per folder seen (`folder`, `id`, `first_seen_at`), written by
  `store.RecordSeen` only for new folders and changed ids.
- API: `GET /api/apps` returns `AppList {version, appsDir, apps}` with `ETag: "v<version>"`; a
  matching `If-None-Match` gets `304` without building the list.
- SSE: `apps {version}` after a list change (replayed to new clients), `app-status {version, app}`
  when one app changes.

## Code map

- [server/internal/manifest](../../server/internal/manifest) - pure parsing and validation of
  `homebase.json` (`Parse`, `ValidBranch`, versions).
- [server/internal/registry/registry.go](../../server/internal/registry/registry.go) - fsnotify
  watcher, 1 s debounce per folder, `Rescan` with at most 4 folders read at once, `SetDir`.
- [server/internal/gitops/gitops.go](../../server/internal/gitops/gitops.go) - `Origin` reads
  `remote.origin.url` and strips any user name or token from it. It runs no git when `.git` is
  not a real directory.
- [server/internal/supervisor/manager.go](../../server/internal/supervisor/manager.go) - the
  in-memory list (the `App` view carries `opensWithSignIn`, true when `homebase.json` has `open`;
  [open-sign-in.md](open-sign-in.md)) (`Manager.Replace`, `Change`, `List`, `Version`), list states and SSE events.
- [server/internal/api/handlers_apps.go](../../server/internal/api/handlers_apps.go) -
  `ListApps` with the ETag check, error mapping.
- [web/src/screens/Home.tsx](../../web/src/screens/Home.tsx),
  [AppCard.tsx](../../web/src/screens/AppCard.tsx) and
  [appStatus.ts](../../web/src/screens/appStatus.ts) - sections, cards and status labels.
- [web/src/api/hooks.ts](../../web/src/api/hooks.ts) - `useApps` (ETag cache) and `useLiveEvents`.

## Key flows

1. Start: `run` loads settings, creates `supervisor.Manager` (one `LoadApps` query), then
   `registry.Start` creates the folder when missing, watches it and calls `Rescan`.
2. `Rescan` lists folders (skipping names starting with `.`), reads each one (`.git` present,
   `homebase.json` parsed, origin read) and calls `Manager.Replace`, which records new folders in
   one transaction, bumps the version and publishes `apps`.
3. A file system event in the apps folder, or for `homebase.json` or `.git` in an app root, starts
   a 1 s timer for that folder. When it fires, `refresh` reads the folder once and calls
   `Manager.Change`, which publishes `apps`.
   Both look once for the installed desktop build of an app that names one for this OS
   ([desktop-apps.md](desktop-apps.md)); the list never does.
4. The page's `useLiveEvents` invalidates the list on `apps` when its version is newer;
   `etagCache` refetches with `If-None-Match`. `app-status` with the next version patches the
   cached list in place.
5. A watcher overflow runs a full `Rescan`.

## Outside calls

None. Reading the origin runs local `git config`, no network.

## Rules and invariants

- `GET /api/apps` is served from memory; nothing touches disk or the database on a request.
- Only `homebase.json` and `.git` changes inside an app root cause a read, so builds writing many
  files do not.
- A folder is removed from the list only when it has no start in progress or running.
- `Registry.Close` stops the debounce timers and waits for reads and scans in flight; `run` calls it
  before the database closes, so no read records a folder after `db.Close`.
- List states: no manifest is `not_set_up`, a manifest error is `invalid`, two folders with one id
  are both `duplicate_id`, an unapproved fingerprint is `needs_approval`.
- Command arguments and the branch may not contain control characters (NUL, newlines) or Unicode
  format characters (category Cf: bidi overrides, zero-width spaces), so the approval dialog shows
  what runs. `name` only rejects control characters, so emoji and other Unicode text stay valid.
- An origin URL never carries credentials into the list, the fingerprint or logs.
- Clones in progress live in `.homebase-tmp`, which is ignored like every dot folder.

## Tests

- [server/internal/manifest/manifest_test.go](../../server/internal/manifest/manifest_test.go)
- [server/internal/registry/registry_test.go](../../server/internal/registry/registry_test.go)
- [server/internal/supervisor/manager_test.go](../../server/internal/supervisor/manager_test.go)
- [server/internal/gitops/gitops_test.go](../../server/internal/gitops/gitops_test.go)
- [server/internal/api/apps_test.go](../../server/internal/api/apps_test.go)
- [web/src/screens/Home.test.tsx](../../web/src/screens/Home.test.tsx)
