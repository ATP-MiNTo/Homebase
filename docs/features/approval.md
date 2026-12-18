# Approval

Status: Built. PRD: [5.2](../PRD.md#52-trust-and-approval). Spec: [6](../TECH_SPEC.md#6-approval). Related: [discovery.md](discovery.md), [desktop-apps.md](desktop-apps.md), [notifications.md](notifications.md).

## Purpose

Nothing in an app folder runs until the owner has seen and approved exactly what will run. A
change to the id, origin, start command for this OS, port, desktop path for this OS or
`notifications` block asks again.

## Data model

- `apps.approved_fingerprint` and `apps.approved_at`.
- `App.fingerprint`: SHA-256 hex of the canonical JSON of `{id, folder, origin, command, port}`
  plus `desktop` (the unexpanded path of the installed desktop build for this OS) when the manifest
  names one (a Windows, macOS or Linux path, whichever is this OS), `desktop_update: true` right after it when the
  app has such a path and `desktop.update` is `"homebase"`, and `notifications: {accepts, webhook, from}` when the manifest has that block, in that
  order (each left out when absent, so an app without them keeps the fingerprint it had before), where `folder` is the
  absolute cleaned path of the app folder, so a different folder with the same id, origin and
  command is not approved. Adding `folder` invalidated approvals stored before it (acceptable
  before release; apps are approved again once).
- `App.approvalChanged`: true when an approval exists but no longer matches.
- API: `POST /api/apps/{id}/approve {fingerprint}` (204), `DELETE /api/apps/{id}/approval` (204).
  Errors: `unknown_app` 404, `duplicate_id` 409, `fingerprint_changed` 409.

## Code map

- [server/internal/approval/approval.go](../../server/internal/approval/approval.go) - pure
  `Fingerprint` and `Approved`.
- [server/internal/supervisor/manager.go](../../server/internal/supervisor/manager.go) -
  `Manager.Approve` and `ForgetApproval`, the `needs_approval` state.
- [server/internal/store/apps.go](../../server/internal/store/apps.go) - `Approve`,
  `ForgetApproval`.
- [web/src/screens/ApprovalDialog.tsx](../../web/src/screens/ApprovalDialog.tsx) - shows folder,
  origin, branch, command and address, and for an app that receives messages who may notify it,
  the message types and the webhook path, and for an app with a desktop build the line "Runs the
  installed program at <path>"; Approve sends the fingerprint that was shown. The command
  is shown as one chip per argument, so argument boundaries stay visible.

## Key flows

1. A new or changed app is listed as `needs_approval` under "New, review before running".
2. Review opens `ApprovalDialog` with the live app from the list; focus starts on Cancel.
3. Approve posts the shown fingerprint. `Manager.Approve` recomputes the fingerprint and refuses
   with `fingerprint_changed` when the app changed since; otherwise it stores it and publishes
   `app-status`, and the app moves to Apps as `stopped`.
4. Forget approval clears the stored fingerprint; the app needs review again.

## Outside calls

None.

## Rules and invariants

- The server never trusts the page's idea of the app: it recomputes the fingerprint at approval.
- Start is refused unless the stored fingerprint equals the current one, at the click and again
  right before the process starts (see [running.md](running.md)).
- A changed allow-list, type list or webhook needs approval again, so a pull cannot widen who may
  notify an app without the owner seeing it. An app that is not approved is not a receiver
  ([notifications.md](notifications.md)).
- The approval dialog says "Can replace its own program with updates it verifies itself. HomeBase
  restarts it after the install." when `App.desktopUpdate` is true, so the opt-in is seen before it is
  approved. Adding or removing the key needs approval again. The update route re-checks the approval
  when it is called, and again before the install run starts.
- The fingerprint covers the command and the desktop path for the current OS only, so approving on one OS does not
  approve another OS's command.

## Tests

- [server/internal/approval/approval_test.go](../../server/internal/approval/approval_test.go) - includes
  pinned hashes of an input without `desktop` or `desktop_update`, `TestFingerprintDesktopUpdate`
- [server/internal/supervisor/manager_test.go](../../server/internal/supervisor/manager_test.go)
- [server/internal/api/apps_test.go](../../server/internal/api/apps_test.go)
- [web/src/screens/Home.test.tsx](../../web/src/screens/Home.test.tsx)
