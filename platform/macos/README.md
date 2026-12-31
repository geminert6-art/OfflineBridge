# OfflineBridge for Mac

Open **OfflineBridge.app** to use the transfer desk in a dedicated native window. There is no account, browser extension, login item or system daemon. The app contains a local Go service and a WebKit window. It will ask macOS for access when it needs the local network or a protected folder.

## Connect and send

1. Open OfflineBridge on both devices and join the same LAN. Approve local network access if macOS prompts. If you declined, you can change this under **System Settings → Privacy & Security → Local Network** on macOS versions that provide it.
2. Exchange an invitation in **Pair**, check the full certificate fingerprint on both devices, then approve. Discovery is a convenience, not a trust decision.
3. Choose files or a folder in **Send**. On the other device, review the offer before accepting. **Downloads/OfflineBridge Inbox** is the initial Mac inbox. Use **Preferences** to change its location or open it in Finder. Do not use system roots, the private state folder, or symlinked locations for folder links.
4. Close the window to leave the service running. Click the Dock icon or **Window → Show Transfer Desk** to return. **⌘Q** stops this app's service. Pending/active operations may pause. The native window only attaches to the engine it started, so it can retire the local session on engine exit. If a separate command-line instance already owns the state, close it normally before opening the native app.

The window supports native multi-file and folder selection, clipboard editing shortcuts, resizing, zoom, and macOS light/dark appearance. Pair using an invitation or QR image; the Mac web window does not request live camera or microphone access. The main workspace is the same local web interface as the Windows app. File names and data stay inside the transfer workflow; the native shell does not send telemetry.

## Build and test

Prerequisites: Intel or Apple Silicon Mac, macOS 13 or later, Apple command line tools with Swift and the macOS SDK (`xcode-select -p`), and the project's pinned Go toolchain (see `.github/workflows/ci.yml`). The shell links AppKit and WebKit; the core uses Security.framework and native filesystem APIs. No Apple Developer subscription is needed for a local development build. The Go dependencies must already be cached or fetched on first build.

From the repository root:

```bash
bash platform/macos/build.sh --output ./mac-build
bash platform/macos/smoke.sh ./mac-build/OfflineBridge.app
open ./mac-build/OfflineBridge.app
```

Choose an empty output directory. This creates a universal `OfflineBridge.app` and a ZIP containing the complete bundle, verifies both executable architectures and the ad hoc code signature, and bundles the project's notices. The smoke requires an active macOS GUI and an accessible **disposable test user/keychain**. It uses private synthetic folders, checks that a second launcher obtains a fresh session without starting a duplicate, quits via UI, and opens the actual native WebKit window. It exercises fresh-session recovery after a synthetic renderer-failure callback (preserving the live owner) and after the test helper actually stops and restarts. No physical-device or App Store qualification is implied by a simulator or CI pass.

**Distribution:** this is a development build, not an App Store or notarized Developer ID release. Ad hoc signing is for local integrity, not publisher verification. A downloaded archive may be blocked by Gatekeeper; build from reviewed source on your Mac or wait for a signed, notarized release rather than disabling system protections. The bundle targets macOS 13; only OS/CPU combinations actually run in CI or on physical devices are tested. Changing a development signing identity can also cause macOS to prompt again for keychain or local-network access.

## Storage and troubleshooting

- Private state: `~/Library/Application Support/OfflineBridge`. The launcher requires an owned, private directory and rejects extended allow ACLs, arbitrary symlinks, and overlapping private-state/inbox locations. It does not repair or broaden existing permissions. Application Support and Downloads must be writable; use new dedicated directories rather than altering a shared folder.
- The device identity is protected by the login keychain. Do not delete or reset an inaccessible identity. Unlock the login keychain, verify you are using the same macOS account, and relaunch first. Transfer files themselves are not encrypted at rest by OfflineBridge; use FileVault or your own storage protection as appropriate.
- The desktop control record is ephemeral, stored inside the owner-checked private state directory. The local web session uses a one-use loopback link, passed over a pipe rather than disk. WebKit uses a fresh nonpersistent profile per verified local session and refuses external navigation. A failed window or stopped helper invalidates the old origin, stops and retires the old web document, and requires a fresh readiness handshake before reconnecting. Quitting/crashing the GUI releases a parent lease so its helper exits; a separately started CLI service is not killed by the GUI.
- No permanently running background agent, sleep prevention or guaranteed transfers while the Mac sleeps. Recovery and peer interoperability depend on the receiving/sending platform and explicit trust.

Apple references: [Local network privacy](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy), [WKUIDelegate's native file picker](https://developer.apple.com/documentation/webkit/wkuidelegate/webview(_:runopenpanelwith:initiatedbyframe:completionhandler:)), [Notarizing macOS software before distribution](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution).
