# OfflineBridge for iPhone and iPad

This UIKit host runs the same authenticated transfer and folder-link engine as
the other platforms, not a remote website. The native launcher, Inbox and
Workspace support Dynamic Type and VoiceOver. Requires iOS/iPadOS 16 or newer.
This source target does not imply an App Store release or physical-device
certification. See the project's verification record for actual test results.

## Build and run on a Mac

1. Install Xcode with a corresponding iOS simulator runtime, the Go version
   pinned in the repository, and the pinned Go mobile tools. Follow
   `tools/build-ios-binding.sh` to build a real device + simulator
   `artifacts/Apple/Mobile.xcframework` from this checkout's `./mobile`.
   Never substitute an unrelated prebuilt framework.
2. Open `platform/ios/OfflineBridge.xcodeproj`, select **OfflineBridge** and
   an installed iPhone simulator, then Run. For an iPad simulator, choose it
   as the destination instead. The project links the static XCFramework and
   embeds the web UI in Go; there is no web build server or account.
3. Run the scheme's tests (Product → Test) on a **disposable simulator**.
   Unit tests exercise live private engine startup, authenticated state,
   Keychain protection, duplicate-file refusal, import/export and path policy.
   UI tests launch the actual transfer desk, open both native file browsers
   and resume it after going to the Home screen.
4. To run on a personal device, select your own development team and a unique
   bundle ID in Xcode, connect a device you own, and use ordinary development
   signing. No signing key, provisioning profile, paid service, or production
   identity is included. No TestFlight or App Store upload is performed.

## Use

- Tap **Open transfer desk**. Connect both devices to the same local Wi-Fi
  network or personal hotspot; avoid guest network client isolation. Use the
  app's **Pair devices** manual invitation flow, by pasting invitation text or
  choosing a QR image from the system picker. Compare fingerprints and approve
  on both sides. Give the app Local Network access when iOS asks. If denied,
  enable OfflineBridge in **Settings → Privacy & Security → Local Network**.
  Pairing and transfer use the existing encrypted transport. The build does
  not require Apple's multicast entitlement, and does not promise Nearby
  multicast discovery on iOS.
- Select files from the transfer desk, review the offer, and send it to an
  approved peer. The receiver must accept. Keep both apps open.
- Tap **Inbox** beneath the desk. Navigate into a received folder, tap a file,
  and choose a destination in **Save to Files**. Only an app-created temporary
  copy is offered to the system. The received original is never moved.
- **Workspace → Import…** copies selected documents into the app's private
  `AppleSync` folder. A folder link is still separately approved on both
  devices. The import is a snapshot: later Files or iCloud edits do not
  silently replace the copy. Duplicate names are refused. Rename the source
  if a separate version is wanted. Existing Workspace files export the same
  way as Inbox files. One selection accepts up to 64 files; each import
  enforces the engine's 64 GiB/file cap, device free space, and a 128 MiB
  reserve. Files are streamed, not loaded whole. Exports require free space
  for a temporary copy. The private browser bounds a directory listing at
  25,000 entries and never traverses symbolic links.
- Going to the background pauses this app's network engine; a transfer may
  need **Retry** after return. There is no permanent background transfer
  service, no advertising over AirDrop, and no hidden wake lock. The app
  switcher shows a privacy cover instead of the transfer desk. If startup or
  the private web workspace fails to become ready, the launcher offers a
  retry with a fresh local session rather than an endless loading screen.

## Security boundaries

- The web view can navigate only its own private HTTP listener: literal
  `127.0.0.1`, exact ephemeral port, no credentials, no frames, and no
  external navigation. The one-use launch link establishes a nonpersistent
  local web session. There is no blanket transport-security exception.
- Only this main frame can ask for **Inbox**, **Workspace**, or the **Import**
  picker. No JavaScript-supplied URL, filename, session token, command or
  filesystem path is accepted by native code. There is no automatic access
  to Photos, Contacts, all Files, or a security-scoped folder bookmark.
- A device-only, non-syncing, **when-unlocked** Keychain item protects the
  engine identity envelope using CryptoKit AES-GCM. This is not a claim that
  the symmetric key is non-exportable hardware storage. Missing/locked keys
  fail closed. App-owned state is protected and excluded from backups.
  Interrupted imports never replace existing documents. Read-only,
  coordinate-and-release access is used for individual provider selections.
  The privacy manifest declares file timestamps for selected documents and
  app-owned files, space checks for file copies, and the Go runtime's
  monotonic timer for measuring elapsed work. No tracking domains or
  telemetry are configured.
- Physical LAN privacy prompts, denied/re-enabled permission, actual Files
  providers, two-device interoperability, disconnect/resume, on-disk space
  pressure and real-device signing must also be tested before marking a
  production release. A simulator is not proof of those behaviors.

References: [Local network privacy](https://developer.apple.com/documentation/Technotes/tn3179-understanding-local-network-privacy),
[ATS version behavior](https://developer.apple.com/documentation/bundleresources/information-property-list/nsapptransportsecurity/nsallowslocalnetworking),
[document picker access](https://developer.apple.com/documentation/uikit/providing-access-to-directories),
[device-only Keychain](https://developer.apple.com/documentation/security/ksecattraccessiblewhenunlockedthisdeviceonly).
