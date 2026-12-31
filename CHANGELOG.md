# Changelog

## Unreleased Apple platform development

- Add macOS and iOS app shells using the existing local-first transfer and
  reviewed folder reconciliation engine. Keep the visual workspace shared.
- Provide iOS foreground transfer, manual invitations and explicit Files
  import/export into private app storage; do not require raw broadcast or an
  always-on daemon on iOS.
- Add native Apple build and regression-test jobs. A development build is not
  a signed, notarized, store-approved or device-certified release.

## Unreleased Windows filesystem compatibility fix

- Handle legitimate Windows short (8.3) directory names without treating name
  normalization as symbolic-link traversal. Maintain directory identity,
  protected-state overlap, and reparse-point checks.
- Correct the Windows native link/rename buffer length for no-overwrite
  publication, including one-character and Unicode filenames. Preserve
  existing files and recovery versions.
- Create launcher-private state markers and control/readiness files with the
  explicit current Windows account as owner, preserving private ACL and DPAPI
  rules even when an elevated token has a group as its default owner.
- Coordinate Windows checkpoint file reads and atomic replacement so concurrent
  local readers do not block safe whole-file publication.
- Add Windows-specific regression cases and a platform-appropriate recovery
  fixture. The existing R12 packaged binaries are unchanged by this source
  patch; native Windows CI and physical-device tests must validate any
  replacement release.

## 1.0.0-rc.1, package revision R12

- Authenticated browser compact-state reads can acknowledge an exact current
  snapshot with a bodyless 204. If volatile metadata changes but the exact
  receipt tuple is identical, a fresh 200 omits only those acknowledged
  receipt arrays and the browser reuses them in memory. Exact SHA-256 of
  fresh complete compact JSON and receipt tuple, no stale server cache,
  opt-in only, no-store, full snapshot on force/reconnect; legacy/native
  requests and peer protocol are unchanged. Preserve time-dependent UI and
  consent checks even when unchanged. R10 and R11 sustained browser
  resource guard rejections remain on record; see exact QA separately.

## 1.0.0-rc.1, package revision R11

- Visible browser views use the existing quiet compact-state cadence for
  pending, waiting and paused receipts when no active operation, pairing or
  review/dialog is open. Actual active or unfamiliar nonterminal states
  remain fast. Hidden/disconnected cadence, explicit refresh, native
  Android mode, server protocol, verification and consent are unchanged.
  This reduces demonstrable long-held receipt polling work, not a claim
  that a previous diagnostic memory result was a confirmed product leak.
  Actual matched held-pending local request/body traffic fell 45.5%;
  a distinct real 200-receipt high-history acceptance fixture verified
  201 published files and the quiet/fast/quiet transitions.


## 1.0.0-rc.1, package revision R10

- Bind a received-folder review to its exact receipt and authorized destination;
  a late response cannot replace a newer review or carry old consent.
- Save Android's accumulated private Inbox in bounded batches, preserving
  distinct case-equivalent receipts without using the sync-index file cap.
  The existing destination grant, no-overwrite and per-copy SHA-256 checks
  are unchanged.
- Align bounded native local action waits with longer reviewed operations;
  a missing mutation response is explicitly uncertain, not permission to retry.
- Keep the admitted peer sync-work cap at two minutes, while allowing its
  bounded response grace on only the expensive authorized folder routes.
  Ordinary peer timeouts and revocation cancellation remain intact.
- A removed private preparation now returns a definite pre-admission
  rejection with only the missing selected handles. Preserve the other
  prepared files and require an explicit new Send, never replay on timeout.
- Isolate reusable instrumentation from transient guest logs and correct the
  synthetic host helper's named-profile request collision.

## 1.0.0-rc.1
Initial release candidate of OfflineBridge: local account-free paired transfer, resumable receiver journals, explicit folder reconciliation, recoverable prior versions, immutable selective exclusions, optional bilateral Safe synchronization, exact path consent, shared responsive UI and default Android native mode, Windows and Android build workflows. See final release notes and QC report for evidence and limitations.
