# Android backend instrumentation (test only)

This separate instrumentation package is **never part of the product APK**.
The actual installed OfflineBridge product remains non-debuggable, with its
normal JNI library, identity security, LAN TLS and loopback-only UI. The small
same-signature instrumentation APK uses the target Android process to exercise
the installed target classes with isolated synthetic app-private state.

Build a development-signed product with `tools/build-android.sh`, then:

```sh
bash qa/android/instrumentation/build-test-apk.sh
# Install the product APK and this test APK into a disposable Android emulator.
adb install -r path/to/OfflineBridge-product.apk
adb install -r .toolchain/android-candidate/OfflineBridge-native-smoke-test.apk
adb shell am instrument -w -e runTag base org.offlinebridge.app.qa/.NativeSmoke
```

The base test checks actual AndroidKeyStore authenticated encryption (distinct
ciphertexts, decrypt/tamper rejection), actual target Go JNI startup, embedded
HTTP entry, cookie and Origin protection, one-use bootstrap, encrypted
identity file, and identical device fingerprint after core close/reopen.

An optional synthetic host-peer test takes a URL-safe base64 JSON invitation
(`hostInviteB64`) pointing to the host's emulator-visible LAN endpoint, an
`inboundName` and expected `inboundSHA`. The test emits its disposable fingerprint
and peer port; the host independently approves the exact identity, accepts
the known 32 KiB synthetic Android offer, verifies the received bytes, then
sends a known synthetic file. The Android test accepts only matching trusted
host/name/hash and independently checks its private Inbox bytes. On the Android
emulator, `10.0.2.2` reaches the host, and adb TCP forwarding may bridge the
host's reply to the guest's published TLS port. This is a **virtual-network
backend test**, not physical Wi-Fi/hotspot, Android WebView UI, QR camera,
SAF picker or background service validation.

Use a fresh synthetic runTag to avoid reusing test identities or previous test
transfers. Test-only package and synthetic state can be removed from the
disposable emulator after QA. No debug build, private signing key, invitation
secret, test APK binary or app-private state belongs in release artifacts.

The base scenario also verifies the actual Android private mirror atomic
ledger, held Go RENAME_NOREPLACE refusal, durable retained prior bytes and
private atomic replacement. Add `-e qrScenario true` on a ZXing-enabled
product to test the installed native image decoder, exact schema, and rejection
of URL/public address/expiry/case alias/duplicate/trailing JSON. This is an
actual installed decoder test; it is not physical camera hardware validation.

For reproducible host-peer checks run `bash qa/android/instrumentation/run-virtual.sh`
inside the disposable emulator's isolated ADB server environment. It refuses
physical devices, generates only synthetic files and own private marked state,
and sanitizes result output. `OB_SKIP_MIRROR=true` is useful after separate
base mirror scenario; `OB_ANDROID_ADVANCED_SCENARIO=true` adds matching
exclusions, local recovery inventory/closed grants, Safe overlap acknowledgement
and retired-link local-only restore on a product with those features. Leave QR
out of the live invitation scenario if it would consume the two-minute token
window. `qr-fixture.go` uses the independent Go host encoder for a disposable
actual Android QR picker image; no invitation payload belongs in source.
