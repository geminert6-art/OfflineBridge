# OfflineBridge on Apple platforms (development)

OfflineBridge uses the same private, authenticated local-network transfer protocol as Windows and Android. Pair explicitly, compare the full device certificate fingerprint and approve on both ends. No account, internet relay or subscription is required for normal transfers.

## macOS

Build on macOS with the Apple SDK and the pinned Go toolchain; see [Apple build instructions](../tools/APPLE_BUILD.md). The native app uses the same responsive workspace, a local-only authenticated service and user-selected folders. Apple Silicon and Intel are build targets. Use a development build only on a test machine where its signing status is permitted. A signed/notarized distributor release requires its own signing and review process; do not disable Gatekeeper to launch a build.

1. Open the app. Allow local-network access if macOS prompts for it.
2. Choose **Pair a device**, share a fresh QR image or invitation, and verify both fingerprints.
3. Send selected files. The recipient reviews the offer before authorizing a destination.
4. Create matching folder links for dedicated folders. Review changes, then apply verified incoming updates. Existing files and recovery versions must be preserved.
5. Use the app's Quit action to end its service. Do not copy the private identity directory between devices.

## iOS / iPadOS

The iOS app uses a private Inbox and private sync workspace. It does not watch arbitrary folders in Files, does not import personal files automatically, and does not need full-device storage access. Permission to access a selected item is scoped to the system picker action.

1. Install a properly provisioned development build on a test device or use the simulator build on macOS. An unsigned physical-device compile is not an installable App Store IPA.
2. Connect to the same Wi-Fi or hotspot and permit local-network access when prompted. Pair using a QR image or exact invitation text. Automatic nearby broadcast discovery is not provided; raw broadcast/multicast on physical iOS requires an Apple-granted entitlement. Manual local pairing is the intended flow.
3. Use **Browse files** to choose a file to send. Review the outgoing draft and trusted recipient before offering it. Incoming files stay inside the app's private Inbox until you explicitly export copies using Files.
4. Under **Folder links**, import selected files into the private sync workspace. Create matching trusted links, compare, review and apply. Use **Open workspace** to review/export copies. The original Files documents are not automatically watched, rewritten, or linked for perpetual access. Local import/export is separate from network exclusion rules.
5. Keep OfflineBridge in the foreground during active transfers. iOS may suspend an app that moves to the background; native background completion and cross-device wake are not guaranteed.

If iOS relocates the app’s private container, a prior folder link can be rebound only to the same authorized private workspace directory identity. If it cannot be verified, re-create the link after reviewing its scope. An interrupted transfer with an old destination may require a fresh offer and approval.

## Verification and distribution

Use the [Apple build instructions](../tools/APPLE_BUILD.md) and exact CI run to distinguish source compilation, native macOS execution, simulator launch, and physical-device acceptance. A phone-shaped browser fixture verifies interface logic, not iOS permissions, WKWebView, file providers, radio performance or Apple signing. Check the [physical acceptance checklist](DEVICE_VALIDATION.md) and Apple-specific checks below before relying on a release.

- Verify cold launch, single instance/clean quit on macOS, first-run and relaunch on iOS, with an isolated new identity.
- Verify Keychain-backed identity reopening, failure without key access, and state isolation. Never copy real keys, certificates or invitations into reports.
- Test local-network permission allow/deny/recovery on physical iOS; connect on a trusted router or phone hotspot with WAN disabled. Simulators cannot substitute for the real local-network privacy gate.
- Test transfers both directions with a Windows/Android peer and an Apple peer, empty and large disposable files, Unicode/case-equivalent filenames, exact file hashes, concurrent collision, interrupted/resumed transfer, revocation and no-clobber behavior.
- Test macOS folder selection, path alias/refused protected paths, native Inbox opening; iOS Files-prompt cancel, explicit import and export, duplicate-name handling and destination provider denial without destroying prior bytes.
- Verify folder reconcile and retained versions on real APFS volumes; include alternate case/Unicode spellings and cancellation during publication. On iOS verify that original provider files remain unchanged.
- Test foreground/background interruptions, protected-data lock, narrow displays, iPad layout, text accessibility, keyboard focus and VoiceOver.
- Record OS/version, app SHA, hardware, network configuration, manifest and disposable hashes; do not include personal files or secrets. Successful compiler and simulator jobs must never be represented as physical-device certification.

Apple references: [local network privacy (TN3179)](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy), [Xcode running apps](https://developer.apple.com/documentation/xcode/running-your-app-in-simulator-or-on-a-device), [macOS app distribution](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution).
