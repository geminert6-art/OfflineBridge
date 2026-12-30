# Physical-device acceptance checklist

Use only disposable test files and keep independent copies. Cloud Chromium,
actual virtual Linux services and installed API34 x86_64 Android emulator
tests are not a substitute for a physical Windows/ARM64 phone/hotspot test.

Record exact published SHA-256, app version, Windows version/build x64 and
standard account, Android model/OS/ABI, mode (native/full), trusted network
(router/hotspot, with or without WAN), date, result, and synthetic file hashes.
Do not attach real personal files, names/paths, state folders, live invitations,
or session links to a public issue.

## Install and launch

- [ ] Verify the published checksums. Unsigned Windows artifacts may trigger
  SmartScreen; do not disable security software or install despite a policy
  forbidding the publisher. A policy block is not a pass.
- [ ] Windows setup starts under current user, Start and tray icons usable.
  Portable mode works. Closing window, reopening same identity, clean confirmed
  quit, no duplicate instance/listeners, no autostart.
- [ ] Android APK installs, cold start opens native mode; optional full
  workspace separately attempted. Orientation, night theme, large text and
  narrow display remain legible and touchable.
- [ ] Force-stop and reopen preserves peers, identity, accepted files. Android
  uninstall removes app-private state; exported user documents survive normal
  uninstall. Windows uninstall leaves received files and private user state.
  Test removal only after exporting disposable files.

## Local network and trust

- [ ] Own Wi-Fi then phone hotspot. Try with WAN off while local networking
  remains on. Windows firewall permission only on a trusted private network;
  do not port-forward, disable firewall or expose listeners.
- [ ] Nearby discovery on networks allowing multicast (record if blocked).
  Manual local invitation pairing works independent of discovery.
- [ ] On Android use QR image/camera via system picker or exact text; on both
  ends verify entire certificate fingerprint and explicitly approve. Expired,
  canceled and unexpected identity fail without changing trust.
- [ ] Switch from router to hotspot, use new pinned local address; old identity
  remains same. Revoke test peer; it cannot send/compare former links anymore.

## Transfer and integrity

Use empty file, Unicode filename, nested folders and 64+ MiB non-sensitive
synthetic fixture. On Windows:

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath 'C:\Test\fixture.bin'
```

Export Android test bytes to Windows for comparison if no trusted local hash
utility already available.

- [ ] Windows → Android and Android → Windows using native picker, receiver
  reviews complete manifest and approves, exact final SHA-256, no file executes.
- [ ] Android Share sheet grants temporary selected files; separate recipient
  selection and Send consent.
- [ ] Decline a new offer: no destination file. Same-name existing file:
  original unchanged; separate correct incoming filename.
- [ ] Disconnect/reconnect local network during large transfer; Retry when
  needed; force-stop/relaunch and retry; exact final hashes, no duplicate or
  corrupt publication. Change speed limit while approved transfer is active.
- [ ] Android Save files through system folder grant; repeat unchanged export
  creates no duplicate. Changed external original retained, separate copy.

## Folder links and history

- [ ] Matching exact rules on both dedicated roots, e.g. `.env`, `.git`,
  ` private.txt`. Distinct ordinary `private.txt` included. Excluded paths
  never appear in network comparison/transfer; mismatched rules block.
- [ ] Android Import folder into private mirror and explicit Save mirror via
  system-selected tree. Scope rules apply to linked network, not separate
  authorized local provider copies. No provider-wide storage permission.
- [ ] Review/apply new files both directions, then preview convergence.
  One-sided edit stores old version; independent edits default Keep both;
  manual explicit alternate choice only after exact review. Delete remains
  review-only; no automatic propagation.
- [ ] Recover previous content to unused alternate. Remove link/revoke peer,
  reselect original local versioned folder, recover without reconnecting it.
  An existing Safe link overlap needs explicit acknowledgement.
- [ ] Bilateral optional Safe mode and foreground operation across several
  actual scheduler intervals; one-sided allowed changes sync, conflicts/deletes
  remain manual, Off withdraws background permission. Android force-stop/doze
  or power loss can stop operation; no promise of permanent daemon service.
- [ ] A very large indexed folder stops with a clear count/size message and
  suggests narrower or matching exclusions; no truncated destructive plan.

## R11 additional browser regression acceptance

- [ ] Hold a disposable offer pending with a large retained history.
  Confirm normal review and progress while the browser uses its quiet
  refresh cadence. Open the review, decline/accept intentionally, and
  ensure the actual verified result reflects only the explicit choice.
- [ ] Test an explicit manual refresh, reconnect and real accepted transfer.
  Review/active operations should remain responsive while quiet history
  reduces routine local UI request frequency. Do not infer physical
  memory, battery or throughput performance from cloud cadence checks.
- [ ] The separately distributed R11 development APK has a different
  test-signing identity from R10. Do not uninstall a working R10 app merely
  to test; export and verify all important files first if choosing a fresh
  install. Native-default interface logic is unchanged.

## R10 regression acceptance on real devices

- [ ] Send separate disposable offers with case-equivalent names to a
  case-sensitive Android private Inbox (when supported), then explicitly
  save both to an authorized system folder containing a different same-name
  sentinel. Verify the original sentinel and both received byte hashes;
  repeat Save and verify no duplicate copies. Provider display-name casing
  may differ; byte integrity is the gate.
- [ ] Repeated Save and cancel/retry with many accumulated receipts retains
  all verified originals and never edits existing external documents.
  Any provider-specific limits must produce a clear report.
- [ ] Open a received-folder review on a slow link, close it and open a second
  receipt with the same relative filename but another destination. The
  second review must show its exact destination, and stale consent must not
  apply a different plan.
- [ ] On slow storage, a reviewed operation either completes within its
  bounded deadline or reports the uncertainty. Inspect Activity/files/
  retained versions before attempting a fresh reviewed action.
- [ ] A force-stop during import may retain private staging; verify previous
  data remains safe and export important material before considering removal
  of application data.

## Gate

Score safety/integrity, functionality/reliability, usability/accessibility,
efficiency and packaging/documentation from 1 to 10 with observed evidence.
Stop a case on unapproved write, lost data, corrupt bytes, silently changed
scope, bypassed consent or unrecoverable startup failure; preserve disposable
fixture and report. Blocked or untested is not a pass. Separately report
Windows native runtime, physical ARM64 Android, full WebView, actual hotspot,
and multicast. See platform guides and SECURITY.md for responsible disclosure.
