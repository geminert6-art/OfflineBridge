# Android platform source checks

The independent JVM test entry point is `platform/android/tests/run-safe-files.sh`.
As of the Android baseline enhancement, **54 checks pass**:

- 29 portable relative-path validation, reserved names, Unicode casefold,
  SHA-256 exact-size streams, cancellation, symlink ancestor rejection,
  private no-clobber hard-link publication, internal staging exclusion and
  deterministic conflict-name checks.
- 25 Android private-mirror three-way decision, common baseline, generated
  copy receipt, tamper/truncation rejection, binding isolation, case spelling,
  old-byte retention, atomic private replacement, stale precondition rejection,
  cancellation and simulated directory-fsync failure checks.

These JVM checks exercise the pure Java path/decision/publication logic but
do not establish actual Android SAF provider, WebView, notification, or camera
behavior. Real Android candidate results are recorded separately with APK
hash and emulator evidence.

Prior cloud disk loss: exact historical runtime candidate evidence is separately recorded in `ANDROID_PROGRESS.md`. Only newly rerun source tests and newly built artifact checks can support claims for the restored checkout. No historical APK, old private signing key or raw after-checkpoint emulator logs are silently reconstructed.

## Resumed current R9 source gate

Pure Java: 233 checks pass (29 path/stream/publication, 25 mirror/ledger/recovery, 83 incoming manifest/whitespace/consent, 10 startup preference, 86 completed linked-review scope/consent, including exact read-only alternate reuse and disallowed overlapping original-name mutations). Actual Android SDK36 Java compilation with generated mobile binding and native resources passed (70 classes). This is not an installed-device UI test or physical LAN certification.
