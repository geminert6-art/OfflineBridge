# OfflineBridge

**A private line between your devices.**

OfflineBridge is an account-free, local-network file transfer and folder reconciliation workspace for Windows and Android. Connect over your home Wi-Fi or a phone hotspot without internet. Pair devices intentionally, approve incoming files, resume interrupted transfers, and review what changed before synchronizing a selected folder.

> **Release candidate:** open source and designed to be tested on real hardware before depending on it for important files. See [release notes](RELEASE_NOTES.md) and [security model](docs/SECURITY.md). Do not use any release candidate as the sole copy of irreplaceable files. Development support for macOS and iOS is described in the [Apple guide](docs/APPLE.md). Existing Windows and Android release binaries are unchanged; Apple distribution and physical-device validation are separate gates.

## A look at OfflineBridge

![OfflineBridge Transfer desk, desktop-size cloud Chromium with a disposable demo identity](docs/media/desktop-cloud-browser.png)

<img src="docs/media/mobile-cloud-browser.png" width="320" alt="Responsive phone-sized OfflineBridge file selection and Send offer controls in cloud Chromium">

*Real running application captured in desktop- and phone-sized Chromium during disposable cloud tests. These are not screenshots of a physical Windows machine or Android phone.*

## What makes it different

- **No account or relay:** application traffic travels directly between explicitly paired devices on your local network. No telemetry or paid API.
- **Verified identity:** invitation QR or text combines the local address, certificate fingerprint, and a short-lived one-use secret; both ends confirm trust. Peer connections use TLS 1.3 and exact certificate pinning.
- **Intentional transfers:** choose files, review the incoming offer, and select your Inbox. Interrupted chunks resume from receiver-confirmed durable offsets. SHA-256 verifies every complete file.
- **No silent overwrite:** if a received filename already exists, both files are preserved. Folder reconciliation previews distinguish new files, changes, divergent edits and proposed deletes; review incoming changes before applying them. Replaced versions are retained for recovery. No automatic deletion.
- **Selective links and owner recovery:** matching immutable exact path exclusions keep chosen files out of network manifests and exchange; local retained versions remain recoverable after peer revocation.
- **Optional background reconciliation:** both linked devices must opt in to background metadata; safe file changes require both sides explicitly enabling Safe mode. New/unchanged-baseline replacement copies are verified, previous versions retained, conflicts/deletions stay manual. No autostart, no hidden provider writes. See [Background sync](docs/BACKGROUND.md).
- **Platform-appropriate access:** Windows uses local authorized folders; Android uses the system document/folder picker and a private Inbox. Android folder links use an explicitly refreshed private mirror, with safe additive export. Android is not a privileged always-running filesystem daemon.

## Getting started

1. Install the Windows setup executable (or run the portable executable). Install the Android APK after confirming its checksum and accepting Android's normal sideload prompt. R11/R12 use a different development signer from R9/R10 and cannot upgrade those in place. Keep a working R10; do not uninstall it just to test. Independently export and verify important files first.
2. Connect both devices to the same Wi-Fi or hotspot. If Windows Firewall asks, allow only trusted private networks. Guest Wi-Fi may isolate devices.
3. On Windows, choose **Pair a device** in Transfer desk; on Android, open **Devices** in native transfer mode. Scan a QR image or copy the invitation to the other app. Compare the complete displayed certificate fingerprint and explicitly approve on both sides.
4. Choose files, select your paired device, then send. On the receiver, review the offer and choose the authorized destination. Open the received files through your normal file manager.
5. In **Folder links** set up a matching share name, exact exclusion rules, and authorized local folder on both devices. Review the plan, transfer changed files, then review incoming changes before applying. Deletes are not silently propagated. Android uses explicit **Import folder** / **Save mirror** through the OS picker. Advanced full-workspace reviews need a functioning system WebView.

If discovery is unavailable, the invitation's manual local address still works. Automatic discovery is an unauthenticated LAN hint; a trusted identity is established only by pairing. Keep both devices reachable while transferring. On Windows, closing the browser/app-mode window can leave the local service active; use **Preferences → Quit OfflineBridge** to stop it.

For detailed workflows and troubleshooting see the [User guide](docs/USER_GUIDE.md). Before treating the release as stable, complete the [physical-device acceptance checklist](docs/DEVICE_VALIDATION.md). Windows packages are unsigned; the Android APK uses a development signer. Neither is a publisher-certified store release. For contributor-level protocol and component boundaries see [Architecture](docs/ARCHITECTURE.md).

## Project layout

- `internal/identity`: device identity, pinned mutual TLS, explicit invitations, trust and revocation.
- `internal/transfer`: receiver-owned resumable journal, bounded manifests and verified no-clobber publication.
- `internal/syncplan`: safe snapshots, common-baseline reconciler and versioned apply/recovery.
- `internal/app`: loopback-only application UI, authenticated LAN protocol, orchestration.
- `web`: offline shared responsive UI; no external web requests.
- `cmd/offlinebridge`: Windows and macOS desktop launcher, with Linux kept as a developer/test host.
- `mobile` / `platform/android`: Go mobile binding, native transfer workspace (default), optional hardened WebView, Android Keystore and scoped storage.
- `platform/macos` / `platform/ios`: native Apple app shells with the same authenticated local workspace and platform-appropriate file access.
- `tools`: reproducible toolchain, platform builds, source packaging, artifact verification.
- `qa`: independent gate, fixtures, regression and packaging evidence.

## Build & test

Follow [tools/BUILD.md](tools/BUILD.md) for exact toolchain prerequisites and platform packages, and [Windows guide](docs/WINDOWS.md) / [Android guide](docs/ANDROID.md) for platform caveats. The portable Go core can be tested directly with maintained Go 1.26+:

```sh
go test ./...
go test -race ./internal/...
go vet ./...
go build ./cmd/offlinebridge
```

The pinned mobile binder and toolchain downloads need internet during **build**, not during application use. Build the Windows and Android packages with `tools/build-windows.sh` and `tools/build-android.sh` after configuring the tooling. Apple builds require macOS and Xcode; see [Apple build instructions](tools/APPLE_BUILD.md). Never distribute development signing keys, runtime identities, private state directories, or live pairing invitations.

## License & contribution

Apache-2.0. Third-party licenses are documented in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt) and vendored asset notices. Contributions welcome: read [CONTRIBUTING.md](CONTRIBUTING.md), the [protocol/API](docs/API.md) and [security model](docs/SECURITY.md). The implementation is original; [REFERENCES.md](REFERENCES.md) explains the open-source products studied for design lessons, not copied source.
