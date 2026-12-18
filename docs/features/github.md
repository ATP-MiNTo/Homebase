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
- [server/cmd/homebase/main.go](../../server/cmd/homebase/main.go) - the askpass mode (git runs the binary as `GIT_ASKPASS` with the prompt as its only argument and
  `HOMEBASE_GIT_TOKEN` set);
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
   `homebase.localhost:4300/oauth/finish/?...`. An `error` is forwarded together with a well-shaped
   `state`, so the page can post the refusal and spend the state.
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
   Success renames the folder into place (on Linux with `RENAME_NOREPLACE`, so a folder created
   meanwhile is never replaced; elsewhere a check then a rename leaves a small race) and discovery picks it up; failure deletes it.

## Outside calls

- Sign-in: one token exchange and one `GET /user` per sign-in; one `GET /user` per token saved.
- Refresh: one token call when an App token is within a minute of expiry, and only when a token is
  needed (a list, a clone or a fetch of a github.com origin). The refresh and the save of the
  rotated single-use refresh token run detached from the request (30 second limit), so a cancelled
  request cannot lose the new pair.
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
- Askpass answers only the exact prompts `Username for 'https://github.com': ` and
  `Password for 'https://x-access-token@github.com': `; look-alike hosts, other ports and `http://`
  get nothing. Every git command runs with `core.hooksPath` pointing at an empty directory
  (`<data dir>/no-hooks`) and `core.fsmonitor=false`. A command that holds the token, or that
  runs hardened, also gets `http.proxy` empty, `http.sslVerify=true`,
  `gc.auto=0` and `maintenance.auto=false`. It does not override `http.sslCAInfo`, so git keeps
  the system and global CA setup (on Windows, Git for Windows' CA bundle) to verify github.com;
  a repository-local `http.sslCAInfo` or `http.<url>.sslCAInfo` is refused by the allowlist below.
  It also gets
  `protocol.allow=never` with only `protocol.https.allow=always`, `credential.useHttpPath=false`,
  `submodule.recurse=false`, `fetch.recurseSubmodules=false` and `--no-recurse-submodules`.
- An app folder's `.git/config` is untrusted (a folder dropped into the apps folder). Before a
  fetch, one `git config --local --list -z --includes` read gives `remote.origin.url` and the
  keys. The token is offered only if `remote.origin.url` is set once, is an `https://github.com/`
  URL, and every key is on an allowlist: the keys `git clone` writes (`core.repositoryformatversion`,
  `filemode`, `bare`, `logallrefupdates`, `ignorecase`, `precomposeunicode`, `symlinks`,
  `autocrlf`, `eol`, `safecrlf`, `longpaths`, `extensions.objectformat`), `user.name`,
  `user.email`, `pull.rebase`, `pull.ff`, `init.defaultbranch`, `remote.<n>.url|fetch|pushurl` and
  `branch.<n>.remote|merge|rebase`. Any other key (`url.*.insteadOf`, `http.*`, `protocol.*`,
  `include.*`, `credential.*`, `core.sshCommand`, `remote.*.proxy|uploadpack`, `submodule.*`)
  runs the fetch hardened and without the token, and logs a warning naming the key, never a value. Hardened git sets `protocol.ssh.allow=never`, so
  when the origin is not https, `Fetch` does not run git: it returns the blocked outcome
  (`skip_blocked`, the card says the repo's git config blocks its SSH remote and to use an https
  remote) and the warning says the fetch was skipped.
  Key names are compared with the section and the last name in lower case and the remote name as
  written, so `remote.ORIGIN.url` is another remote, not origin. `Origin` (discovery) treats
  several `remote.origin.url` values as no origin.
- The fetch runs against the checked URL, not the remote name:
  `git fetch --no-tags --no-recurse-submodules -- <remote.origin.url> +refs/heads/<branch>:refs/remotes/origin/<branch>`,
  because a name can resolve through `.git/remotes/<name>` or `.git/branches/<name>` to another
  URL. A folder without a single `remote.origin.url` is not fetched (no access).
- `Origin` and `Fetch` run no git when `<folder>/.git` is not a real directory (a `gitdir:` file or
  a link could point at a network share, and on Windows reaching it leaks credentials before
  approval).
- Accepted limits. The command-line `-c http.*` overrides do not beat URL-scoped keys
  (`http.<url>.*`), so protection rests on the config allowlist read right before the fetch. A
  process left over from the app's previous run could rewrite `.git/config` between that read and
  the fetch; this is accepted, since such a process already runs as the user. Smudge filters
  configured in the repository config still run on merge and checkout after approval; this is
  accepted too, since approved app code already runs as the user.
- A failed clone leaves no folder behind; the temporary folder is ignored by discovery.
- Pagination never follows a link off the API base.

## Tests

- [server/internal/auth/github_test.go](../../server/internal/auth/github_test.go) - state,
  PKCE, exchange, refresh rotation, rejected refresh, tokens and scopes.
- [server/internal/github/github_test.go](../../server/internal/github/github_test.go) - list,
  pagination, cache, filter, clone into place and cleanup.
- [server/internal/gitops/update_test.go](../../server/internal/gitops/update_test.go) - real
  `git clone` with progress, no token off GitHub. `tokenallow_test.go`: the allowlist table, and a
  real-git fetch in a repository with `url.ext::...insteadOf` that runs nothing and warns, a fetch
  that uses the checked URL despite a `.git/remotes/origin` file, no git in a folder whose `.git`
  is a file, an SSH origin with an unlisted key that is blocked without a fetch, and no fsmonitor or hook run by any gitops command. `TestTokenAllowed` also refuses repository `http.sslCAInfo` keys. `ca_test.go` (`TestHardenedKeepsGlobalCAInfo`): hardened and token commands keep the user's global `http.sslCAInfo`.
- [server/internal/api/github_test.go](../../server/internal/api/github_test.go) - endpoints,
  error codes and the callback's shape checks.
- [web/src/screens/GitHub.test.tsx](../../web/src/screens/GitHub.test.tsx) - Settings section,
  Add from GitHub and the finish page.
- [e2e/specs/github.spec.ts](../../e2e/specs/github.spec.ts) - sign-in against the fake GitHub
  and a clone of a private repository, in the `-tags e2e` build with `--fake`.
