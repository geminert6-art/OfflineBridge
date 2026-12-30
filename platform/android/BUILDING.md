# Android build

OfflineBridge uses the same Go peer and sync core on Windows and Android. Android
wraps it with Go Mobile JNI bindings and a small native Java Activity. The shared
interface is embedded in the Go library. No Flutter runtime, Gradle dependency
graph, web-hosted assets, account or third-party relay is required at application
runtime.

- min Android 8.0 / API 26; target and compile Android 16 / API 36.
- Native architectures: arm64-v8a (most current phones), x86_64 (emulators).
- Android opens native transfer mode by default; System WebView is optional for the richer full workspace.
- JDK 21; Go version in go.mod; gomobile/gobind pinned by the project;
  Android SDK/platform 36, build tools 36.0.0, NDK r28c.
- From the source root, set up the tools per `tools/BUILD.md` and run
  `tools/build-android.sh`. This produces a signed, aligned APK under dist.
  The default local development signing identity is not a store-release key.
  Keep your own production key private if you publish or need upgrade continuity.
- `tools/build-android.sh` compiles the Java 8 language/API subset; D8 desugars
  it for API 26 and checks Android linkage. The source intentionally omits any
  dependency on AndroidX or an external browser. Native QR uses pinned
  ZXing Core 3.5.3; `tools/fetch-android-zxing.sh` verifies SHA-256 and length
  on every build. Supply identical `OB_ZXING_JAR` for offline builds; see
  `platform/android/vendor/` for official provenance/license.
- To repeat the pure Java safety checks:
  ```sh
  source tools/cloud-env.sh
  bash platform/android/tests/run-safe-files.sh
  ```

## Device test checklist

1. Install APK on an Android API 26+ phone. Open native mode and compare device ID after force-stop/reopen. Try the optional full workspace from Settings; if it fails, native startup must remain available.
2. Use an existing local Wi-Fi network or phone hotspot with Internet disabled.
   Create an invitation on one device, scan the QR with Android's delegated
   camera or select its image, and compare both device identifiers before
   accepting pairing. If multicast is unavailable, use an invitation or
   manually update the paired peer's LAN address.
3. Pick a local small file and a large file using the system file picker. Send
   to a paired Windows device. Approve the offer there and compare SHA-256.
4. Send files to Android; accept into the private Inbox. Choose Save received
   files and a local Documents subfolder. Save again: identical copies must
   be skipped. Put different content under the same name and repeat: the
   original must remain and a separately named verified version should appear.
5. Use the Android folder controls to connect a local Documents subfolder
   (system picker may restrict storage/Downloads roots). Import to private
   mirror; create matching profile on the trusted peer; preview, accept and
   apply peer sync. Save mirror back to the selected folder. Existing changed
   documents stay untouched; changed copies receive version suffixes. Change
   only the Android source after a common import to verify that the private
   mirror updates while keeping prior bytes exportable; change both sides to
   verify separate conflict copies. Re-import a generated export without
   changing it to confirm it does not echo into the mirror. Revoke
   storage access and test that import/export fails until re-authorized.
6. Leave the app without background mode: local transfer service pauses.
   Explicitly enable background mode and allow its notification. Start a
   transfer, switch to another app, and stop mode from the notification.
   Force-stop or remove the task; it must not automatically relaunch.
7. Test system font/contrast, Android dark mode, landscape, keyboard input,
   TalkBack, QR scanning, Wi-Fi change, disconnected transfer and resume.

The emulator does not substitute for a physical phone/Windows LAN, camera,
real Wi-Fi or battery-policy tests. See independent QA results for the exact
build and which checks actually ran.
