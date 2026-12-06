# GitHub sign-in and Add from GitHub

Status: Built. PRD: [5.3](../PRD.md#53-adding-apps), [5.4](../PRD.md#54-github-sign-in). Spec: [7.5](../TECH_SPEC.md#75-credentials), [7.6](../TECH_SPEC.md#76-clone), [10](../TECH_SPEC.md#10-github-sign-in). Related: [settings.md](settings.md), [security.md](security.md), [storage.md](storage.md), [discovery.md](discovery.md).

## Purpose

Sign in to GitHub once, list the repositories I can reach and clone one into the apps folder with
a click. Sign-in is optional: without it, clones and updates use my own git credentials.

Differs from PRDashboards: HomeBase keeps one token (`github.token`), not a list, and asks for no
GitHub App slug. A classic personal access token needs the `repo` scope (HomeBase only reads).
The page posts GitHub's `error` with the state, so a cancelled sign-in still spends its state.

## Data model

- Vault items `github.oauth.client` (`auth.Client`: client ID and secret) and `github.token`
  (`auth.Token`: method `app` or `pat`, access token, refresh token, expiry, login, avatar, a
  "needs a new sign-in" flag). Neither is ever sent to the page.
- `oauth_states`: SHA-256 of each pending state, its session key and expiry (10 minutes). The PKCE
  verifier stays in memory.
- API: `GET /api/setup`, `PUT /api/setup/github`, `GET /oauth/github/start`,
  `GET /oauth/github/callback`, `POST /api/oauth/complete`, `GET /api/accounts`,
  `DELETE /api/accounts/github`, `PUT /api/github/pat`, `GET /api/github/repos?q=&refresh=`,
  `POST /api/clone`; SSE event `clone` (`{line}` progress, then `{done, folder}` or
  `{done, error}`).

## Code map

- [server/internal/auth/github.go](../../server/internal/auth/github.go) - `GitHub`: `Start`,
  `Complete`, `SetPAT`, `Access` (refresh with rotation), `GitToken`, `SignOut`, `MarkRejected`.
- [server/internal/github/github.go](../../server/internal/github/github.go) - REST client:
  `User`, `AppRepos`, `UserRepos`, Link-header pagination.
- [server/internal/github/service.go](../../server/internal/github/service.go) - `Service`:
  `Repos` (five minute cache, filter), `Clone` (one at a time, temporary folder, rename).
- [server/internal/gitops/update.go](../../server/internal/gitops/update.go) - `Git.Clone`;
  [gitops.go](../../server/internal/gitops/gitops.go) - askpass wiring.
- [server/cmd/homebase/main.go](../../server/cmd/homebase/main.go) - the `git-askpass` mode;
  [run.go](../../server/cmd/homebase/run.go) - wiring through `netguard`.
- [server/internal/api/handlers_github.go](../../server/internal/api/handlers_github.go) and
  [oauth_routes.go](../../server/internal/api/oauth_routes.go) - endpoints and navigations.
- [web/src/screens/GitHubSettings.tsx](../../web/src/screens/GitHubSettings.tsx),
  [AddFromGitHub.tsx](../../web/src/screens/AddFromGitHub.tsx),
  [OAuthFinish.tsx](../../web/src/screens/OAuthFinish.tsx); `takeOAuthFinish` in
  [client.ts](../../web/src/api/client.ts).

## Key flows

1. Setup: Settings shows the callback URL `http://127.0.0.1:4300/oauth/github/callback`; the
   client ID and secret go to `PUT /api/setup/github` and the vault.
2. Sign in: the link `/oauth/github/start` (session and same-origin checked) runs `GitHub.Start`,
   which stores the state hash and keeps the verifier, then sends the browser to GitHub with a
   PKCE S256 challenge.
3. GitHub returns to `127.0.0.1:4300/oauth/github/callback`, which has no session: it checks the
   shape of `code`, `state` and `error` and answers 303 to
   `homebase.localhost:4300/oauth/finish/?...`.
4. The page reads and clears the query (`takeOAuthFinish`), then `OAuthFinish` posts it to
   `/api/oauth/complete`. `Complete` spends the state, checks session and expiry, exchanges the
   code with the verifier, asks `GET /user` for the login and stores the token.
5. Token: `PUT /api/github/pat` runs `SetPAT`, which asks `GET /user` and checks the scopes header.
6. Add from GitHub: `GET /api/github/repos` runs `Service.Repos`: the full list is fetched at most
   once per five minutes (App token: installations, then each installation's repositories; token:
   `/user/repos`), sorted, de-duplicated and filtered by `q` on the server. Refresh skips the
   cache. A 401 marks the token so Settings asks for a new sign-in.
7. Clone: `POST /api/clone` refuses a taken folder name, a name starting or ending with a dot, a
   name Windows keeps for devices (`CON`, `NUL`, `COM1`, ...) or a second clone, then runs `git clone --no-tags --progress` into `.homebase-tmp/<random>` in the
   background. Progress lines go out as `clone` events (at most ten a second within one phase).
   Success renames the folder into place and discovery picks it up; failure deletes it.

## Outside calls

- Sign-in: one token exchange and one `GET /user` per sign-in; one `GET /user` per token saved.
- Refresh: one token call when an App token is within a minute of expiry, and only when a token is
  needed (a list, a clone or a fetch of a github.com origin).
- Repository list: `1 + installations x pages` calls for an App token, or the pages of
  `/user/repos`, only on open after the cache expired or on Refresh. Typing filters on HomeBase
  after a 250 ms pause and never calls GitHub.
- Clone: one `git clone`. Every HTTP call goes through `netguard` (api.github.com and github.com
  only); git makes its own connections.

## Rules and invariants

- Only `auth` and `github` make HTTP calls, through `netguard`; only `gitops` runs git.
- The state is 256 random bits, stored only as a hash, bound to the session, valid ten minutes and
  spent on first use. The callback never touches the code.
- The token reaches git only for `https://github.com/` origins, through `GIT_ASKPASS` and
  `HOMEBASE_GIT_TOKEN` for that one command, with `credential.helper=` so nothing saves it. It is
  never in a URL, an argument, git config, a log, an API answer or an app's environment.
- A failed clone leaves no folder behind; the temporary folder is ignored by discovery.
- Pagination never follows a link off the API base.

## Tests

- [server/internal/auth/github_test.go](../../server/internal/auth/github_test.go) - state,
  PKCE, exchange, refresh rotation, rejected refresh, tokens and scopes.
- [server/internal/github/github_test.go](../../server/internal/github/github_test.go) - list,
  pagination, cache, filter, clone into place and cleanup.
- [server/internal/gitops/update_test.go](../../server/internal/gitops/update_test.go) - real
  `git clone` with progress, no token off GitHub.
- [server/internal/api/github_test.go](../../server/internal/api/github_test.go) - endpoints,
  error codes and the callback's shape checks.
- [web/src/screens/GitHub.test.tsx](../../web/src/screens/GitHub.test.tsx) - Settings section,
  Add from GitHub and the finish page.
- [e2e/specs/github.spec.ts](../../e2e/specs/github.spec.ts) - sign-in against the fake GitHub
  and a clone of a private repository, in the `-tags e2e` build with `--fake`.
