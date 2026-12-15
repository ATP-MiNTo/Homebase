# Updating and rollback

Status: Built. PRD: [5.5](../PRD.md#55-updating), [5.7](../PRD.md#57-rollback). Spec: [7.1 to 7.4](../TECH_SPEC.md#7-git). Related: [running.md](running.md), [desktop-apps.md](desktop-apps.md), [approval.md](approval.md), [discovery.md](discovery.md).

## Purpose

Every Start fetches the app's branch and fast-forwards a clean clone before it runs, so I always run
the latest version without touching git. When an update breaks the app, "Run last working version"
runs the commit that last came up, and the next Start returns the folder to its branch.

Differs from the spec: after `return_to_branch` the same start decides again and fast-forwards
when the branch moved on, as 7.2 says ("then fast-forward"); the stored outcome is
`return_to_branch`. The "Run last working version" offer lives in memory: it is not shown again
after HomeBase restarts. `Git.State` reads the clean tree, branch and head with one
`git status --porcelain=v2 --branch` instead of the three commands of 7.1, so a Start runs two git
commands to read state, not four.

## Data model

- `apps.last_good_commit` - the commit of the last run that reached `running`.
- `apps.rollback_commit` - the commit "Run last working version" checked out; cleared when the
  folder returns to its branch.
- `runs.update` - the outcome of the update before that run. A desktop run stores `desktop_app`:
  it has no update step ([desktop-apps.md](desktop-apps.md)).
- API: `App.update` (`UpdateOutcome`) and `App.offerLastGood` in the app list;
  `POST /api/apps/{id}/start-last-good` answers 202, or 409 `no_last_good` or `local_changes`.

## Code map

- [server/internal/update](../../server/internal/update) - `Decide`, the pure update decision of
  TECH_SPEC 7.2.
- [server/internal/gitops/update.go](../../server/internal/gitops/update.go) - `Fetch` (with the
  fetch failure classified as offline, no access, blocked or failed), `State`, `Clean`, `FastForward`, `Checkout`,
  `CheckoutDetach`.
- [server/internal/supervisor/lifecycle.go](../../server/internal/supervisor/lifecycle.go) -
  `prepare`, `runUpdate`, `StartLastGood`, `offerLastGood`.
- [server/internal/api/handlers_run.go](../../server/internal/api/handlers_run.go) -
  `StartLastGood`.
- [web/src/screens/Home.tsx](../../web/src/screens/Home.tsx) and
  [AppCard.tsx](../../web/src/screens/AppCard.tsx) - the button and the update line;
  [appStatus.ts](../../web/src/screens/appStatus.ts) - `updateText`.

## Key flows

1. Start: `Manager.begin` sets `updating`, then `prepare` runs `runUpdate`: `Git.Fetch`
   (`fetch --no-tags -- <origin URL> +refs/heads/<branch>:refs/remotes/origin/<branch>`), `Git.State`, `update.Decide`, then `FastForward`
   (`merge --ff-only`) or `Checkout` of the branch for `return_to_branch` (rollback commit
   cleared, decided again, fast-forwarded when behind).
   Stop during the update cancels the fetch and the reads, but not a git write already running
   (`FastForward`, `Checkout`, `CheckoutDetach` get `context.WithoutCancel`, their own timeout
   still applies); the context is checked after each write and the start ends as stopped.
2. A failed fetch is classified by `classifyFetch`: access phrases in stderr (authentication
   failed, repository not found, permission denied, host key verification failed, 401/403) are
   `no_access` (`skip_no_access`); network phrases (could not resolve host, failed to connect,
   connection timed out, refused or reset, network is unreachable, or the run's own "timed out
   after") are `offline` (`skip_offline`); git's "transport '...' not allowed" is `blocked`
   (`skip_blocked`); everything else, including a failed local config read, is `fetch_failed`
   (`skip_fetch_failed`). When the config read makes the fetch hardened (see [github.md](github.md))
   and the origin is not https, `Fetch` returns `blocked` without running git, because the
   hardening sets `protocol.ssh.allow=never`. The card says so and asks for an https remote.
   A skip is logged and the folder starts as it is. A failed fast-forward or checkout fails the
   start with the git error.
3. When the folder changed, `prepare` calls the registry's `Reload`, so the next step reads the new
   `homebase.json`; `launch` then checks approval against the new fingerprint, and a changed
   command shows "Needs approval" instead of running.
4. The run is stored with its outcome; reaching `running` stores `last_good_commit`.
5. A start whose update was `fast_forward` or `return_to_branch` ends `failed`, and an earlier
   commit ran: the card shows "Run last working version".
6. That button posts `start-last-good`; `StartLastGood` checks the offer, then `prepare` requires a
   clean tree (`ErrLocalChanges`), runs `checkout --detach <last_good_commit>`, stores
   `rollback_commit` and starts with outcome `rollback`.
7. The next Start with a clean tree finds the folder detached at `rollback_commit` and takes
   `return_to_branch`.

A desktop run skips all of this: `launch` never calls `prepare`, so there is no fetch, no fast-forward,
no return to the branch and no rollback, and `App.update` is `desktop_app` ("Desktop app, updates
itself"). It is not an update skip and does not offer "Run last working version". "Run last working
version" is always a source run, even when a desktop build is installed.

## Outside calls

One `git fetch` per Start click, preceded by one local `git config --local --list` read that decides
whether the GitHub token may be offered (a single `https://github.com/` origin and only allowed
config keys; see [github.md](github.md)). Restart never fetches.

## Rules and invariants

- `update` is pure; only `gitops` runs git, each command without a shell, with
  `GIT_TERMINAL_PROMPT=0`, `LC_ALL=C` and the spec's timeouts.
- Nothing stashes, resets, cleans or force-updates. `return_to_branch` is the only branch change,
  and only from the commit HomeBase itself checked out.
- Branch and commit arguments are followed by `--`, and `checkout` uses `--no-guess`.
- An update never bypasses approval: the manifest is read again and the fingerprint checked right
  before the process starts.

## Tests

- [server/internal/update](../../server/internal/update) - table tests of `Decide` and the outcome texts, including `skip_blocked` and `skip_fetch_failed`.
- [server/internal/gitops/update_test.go](../../server/internal/gitops/update_test.go) - fetch,
  state, fast-forward and checkout against real temporary repositories; the `classifyFetch` table
  (access, offline, blocked, failed); an SSH origin with an unlisted config key is `blocked` and
  git never runs a fetch; an unreadable config is `fetch_failed`.
- [server/internal/supervisor/update_test.go](../../server/internal/supervisor/update_test.go) -
  broken update, last working version, return to branch, local changes and a changed command,
  with real git and the test app.
- [server/internal/api/apps_test.go](../../server/internal/api/apps_test.go) - the endpoint and its
  errors.
- [web/src/screens/appStatus.test.ts](../../web/src/screens/appStatus.test.ts) - `updateText` for
  offline, blocked and fetch failed.
- [web/src/screens/Run.test.tsx](../../web/src/screens/Run.test.tsx) - the button and the update
  line.
- [e2e/specs/update.spec.ts](../../e2e/specs/update.spec.ts) - local changes, a broken update with
  the last working version, and a changed command asking for approval.
