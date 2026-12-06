# Changelog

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
