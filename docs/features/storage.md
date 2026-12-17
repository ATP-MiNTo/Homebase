# Storage and secrets

Status: Built. PRD: [6.2](../PRD.md#62-security). Spec: [12](../TECH_SPEC.md#12-storage). Related: [security.md](security.md), [app-shell.md](app-shell.md), [notifications.md](notifications.md).

## Purpose

Keeps HomeBase's state in one SQLite file and its secrets in the OS keychain or a passphrase file,
in the data dir (`~/.homebase` by default).

## Data model

- `data.db`, tables `schema_migrations`, `settings`, `apps`, `runs`, `sessions`, `oauth_states`
  as in the spec, and `notifications` (migration `0002_hub.sql`, see
  [notifications.md](notifications.md)). Indexes `apps_id`, `runs_app_started`, `runs_ended`,
  `notifications_inbox`, `notifications_status`. Migration `0003_run_mode.sql` adds
  `runs.mode` (`source` or `desktop`, `NOT NULL DEFAULT 'source'` with a CHECK, which SQLite allows
  in `ALTER TABLE ... ADD COLUMN` on a STRICT table). Runs from before it read as `source`. The
  manager reads `LatestRuns` once at load to give each app its last mode.
- `vault.enc` sealed with keychain item `vault.key` of service `homebase`, or the passphrase file
  when there is no keychain. Items: `github.oauth.client`, `github.token`, `session.key`.

## Code map

- [server/internal/store/store.go](../../server/internal/store/store.go) and
  [migrate.go](../../server/internal/store/migrate.go) - WAL, one writer, read-only pool,
  embedded migrations in [migrations](../../server/internal/store/migrations).
- [server/internal/store/apps.go](../../server/internal/store/apps.go) - `LoadApps` (one query),
  `RecordSeen` (one transaction, one prepared statement), approval and last-good columns.
- [server/internal/store/runs.go](../../server/internal/store/runs.go) - `InsertRun` trims to
  `KeepRuns` (50) in the same transaction, `EndRuns` in one statement, `LatestRuns` in one query.
- [server/internal/store/notifications.go](../../server/internal/store/notifications.go) -
  `InsertNotifications` stores a batch and trims in one transaction (delivered rows beyond the
  newest 1000, queued rows older than 7 days, one grouped query for the 500-per-receiver cap),
  `QueuedFor`, `MarkDelivered` (one statement), `RecordAttempt`, `ListNotifications`.
- [server/internal/store/settings.go](../../server/internal/store/settings.go) - typed JSON
  settings.
- [server/internal/store/sessions.go](../../server/internal/store/sessions.go) - session rows.
- [server/internal/secrets](../../server/internal/secrets) - keychain vault, passphrase file,
  `Open` picks the backend.

## Key flows

1. `run` opens secrets, then `store.Open`, which applies pending migrations.
2. `supervisor.New` reads every app row once with `LoadApps`; later changes write through
   (`RecordSeen`, `Approve`, `ForgetApproval`) and update the in-memory copy.

## Outside calls

None.

## Rules and invariants

- Only package `store` touches SQLite.
- The database is read once at start for apps and settings; requests are served from memory.
- Multi-row changes run in one transaction; there are no per-row loops of statements.
- Tokens live only in the vault; never in the database, logs or API responses. The per-run hub
  tokens of apps are not stored at all: they live in the memory of package `hub`.

## Tests

- [server/internal/store/store_test.go](../../server/internal/store/store_test.go) - also the
  migration of a version 2 database to `runs.mode`
- [server/internal/store/notifications_test.go](../../server/internal/store/notifications_test.go)
- [server/internal/secrets/secrets_test.go](../../server/internal/secrets/secrets_test.go) and
  [vault_test.go](../../server/internal/secrets/vault_test.go)
