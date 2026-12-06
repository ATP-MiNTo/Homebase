# Changelog

## [0.6.1] - 2026-12-06

- A Start reads the clone's git state with two git commands instead of four.

## [0.6.0] - 2026-12-06

- End-to-end tests: the `e2e` build gains `--fake`, a fake GitHub and an in-memory vault, and
  Playwright covers adding, running and restarting an app, update skips, the last working version,
  a changed command, the quit dialog and Add from GitHub.
- Add from GitHub refuses repository names that cannot be a folder on Windows.
- CI also vets the `e2e` build.

## [0.5.0] - 2026-12-06

- GitHub sign-in with HomeBase's own GitHub App (state, PKCE and token refresh), or a personal
  access token, set up from Settings.
- Add from GitHub: search the repositories the account can reach and clone one into the apps
  folder with live progress; a failed clone leaves nothing behind.
- git gets the GitHub token for github.com remotes only, for one command at a time.

## [0.4.0] - 2026-12-06

- Every Start fetches the app's branch and fast-forwards a clean clone first; the card shows the
  outcome, or why the update was skipped (local changes, another branch, diverged, offline, no
  access).
- "Run last working version" after an update breaks an app: it runs the last commit that came up,
  and the next Start returns the folder to its branch.
- A start command changed by an update asks for approval again before it runs.

## [0.3.0] - 2026-12-06

- Start, Stop, Restart, Open and Details for each app: the app runs in its own process group or
  Windows job, is checked until it answers, and stops with its whole process tree.
- Apps are reached at `<id>.localhost:4300` through the proxy, with a "Starting" page until they
  are up; apps with their own port are sent to it.
- Live logs per app, kept for the last run, and the run history.
- Quit dialog that stops every app, and a notice to stop apps left from an earlier run.
- The start script no longer passes arguments through a shell on Windows.

## [0.2.0] - 2026-12-06

- Apps folder watching: every folder in the apps folder is listed with its `homebase.json`
  validated, and changes reach the page over SSE without a refresh.
- Approval: an app runs only after its exact start command, origin and port were approved; a
  change asks again.
- Settings drawer to change the apps folder and sign out of all browsers.
- Origin URLs with a user name or token are shown and fingerprinted without it.

## [0.1.0] - 2026-12-06

- HomeBase server on 127.0.0.1:4300 with the embedded page, launch token, sessions and the
  security middleware, start scripts for macOS, Windows and Linux, and CI on three systems.
