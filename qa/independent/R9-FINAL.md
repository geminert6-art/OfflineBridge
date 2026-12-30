# OfflineBridge 1.0.0-rc.1-r9 — independent frozen-candidate verdict

**30 December 2026, 11:45–11:47 UTC | PASS as a privately delivered developer testing candidate; HOLD for a production Windows/Android release.**

QC did not modify application code, packaging inputs or the frozen archive. Tests used cloud Linux and disposable synthetic peer/folder data. No test required a real user file, external service, paid usage, or connected personal PC.

## Exact candidate identity

| File | Bytes | SHA-256 |
|---|---:|---|
| Source ZIP | 1,592,998 | `9cf3302bc0addea2b208286d0be9085eca6e3bcdc858d96923185bcad20817d4` |
| Windows x64 portable | 11,850,752 | `edb67bd2c91ac48b191c5345b78ed99d310bdf36ec1ad42fcd3763b3365d5a97` |
| Windows x64 installer | 3,887,705 | `3a55d05d062edf7340e1ca0efc6ea6497fd268e98660136af67b3e69049eaab9` |
| Signed Android APK | 22,041,336 | `415394d2bd127932f101f0cc27a0864e831fa55b67dc431104b1df5aa3aa35f8` |
| Linux QC executable (not a target package) | 14,972,281 | `fb1600ad8a0de7cbb06199062ec05f64ae9fcbbdf00901ae497657e51c19e33c` |

All 12 listed SHA256SUMS entries independently match. Separately rebuilding the exact frozen source with pinned Go 1.27.5 and `go build -buildvcs=false -trimpath` (offline module cache, GOPROXY=off and GOSUMDB=off) yielded a **byte-identical Linux CLI** to the exact tested browser/root-selection candidate. Candidate identity is demonstrated; checksums do not establish a trusted publisher or absence of vulnerabilities.

### S — artifact structure, independent of builder results

- Source: ZIP CRC/DOS/Unix regular file membership checks, 432 unique regular files (4,386,902 uncompressed bytes), no case aliases/traversal or unexpected extracted paths. Every file's bytes and POSIX mode matched the build input tree exactly. No private-key PEM matches, likely private/generated runtime files, owner email, private Library IDs or internal workspace/home path matches. All eight embedded guide screenshots inspected: synthetic example data, no live pairing secret, personal data or outside IP visible. No absolute guarantee of absence of vulnerabilities or every imaginable secret.
- Windows: actual PE32+ x86_64 GUI portable executable and NSIS archive installer; independently streamed installer contents using local 7-Zip absolute executable. Embedded executable SHA exactly equals portable; extracted LICENSE and third-party NOTICE SHA match frozen source. Builder separately proved resources/execution level; source inspection confirms per-user installation, reparse checks and no recursive delete of user state. **Both Windows executables unsigned; neither run on Windows.**
- Android: APK CRC checked; exact license/notice parity. Independently used SDK apksigner verify, one RSA3072 **development-test signer**, valid v2/v3 signatures, certificate SHA-256 `3e387adc8ff920ee6c12f57627236346b4a7219992897d3fc188dc46ee0e4267`. Not a store-certified key. Fresh key differs from prior candidate; cannot seamlessly update an old differently signed install. Do not uninstall a working old version without backing up/exporting meaningful app data first.
- Android package org.offlinebridge.app, versionCode 9, min API 26, target API 36. Two native JNI libraries inspected for machine type, uncompressed entries and PT_LOAD 16 KiB alignment; zipalign -c -P 16 4 passed. Actual manifest contains exactly expected 7 permissions, not broad camera/media/storage/location/boot; service and capture provider nonexported; app nondebuggable, Android backup false, base cleartext denied with only explicit 127.0.0.1 loopback exception. Share launch entry intentionally exported. Manifest inspection doesn't prove native runtime permission management.
- Locked official SPDX 2.3 JSON Schema SHA `239208b7ac287b3cf5d9a9af23f9d69863971102a5e1587a27a398b43490b89b`: independent JSON Schema pass, 26 packages, 50 relationships, every relationship endpoint present. Reproducible inputs, accompanying licenses and versioned package manifest are substantive. One nonblocking documentation polish defect: DESIGN.md links to generated `web/test-results`, which is intentionally excluded from the source archive. All three previously reported performance log links corrected.

## C — measured exact release Linux/browser behavior

Fresh independent 45/45 focused checks plus 8/8 actual-screen automated WCAG A/AA scans on the hash above, exhaustive details in R9-REPORT.md and R9-REFLOW.md. Real two-peer TLS flow, separate receive/apply consent, exact whitespace path markers, four distinct byte identities, no overwrites, revoked peer/local-only recovery, explicit-root rejection, preserved leading/trailing root spelling and restart, collision-safe normal receipt. Actual keyboard Tabs enter the clipped named replacement region, PageDown shows its final item before consent. Real 320×256 CSS viewport forced colors + added text spacing receipt: keyboard reaches path search, full independent hash and safe decline, no horizontal overflow or hidden focus target. Declined files never published. No unexpected remote browser requests or JS exceptions observed. These audits do not certify screen-reader usability.

Fresh independent exact-source scale run, `qa/scale/live_scale.py --binary <exact Linux CLI> --output <report.json>`: **PASS in 13.377s**. 832 initial included files, 4,098 excluded entries per root unchanged, 704 payloads / 4,172,873 B in 128/512/64 batches. Transfer staging finished in 2.839s; 512-file reviewed commit took 0.871s. Sparse churn verifies 49 retained versions; final 860 exact included files / 4,964,111 B and 51 old versions after both processes restarted, independently compared SHA-256 and inventory. No direct automatic deletion. 12 no-change previews median 86.754ms, observed slowest 187.053ms; post-restart preview 86.656ms. Peak sampled combined CLI RSS 41,009,152 B (39.1 MiB). Compact state final 8,483/8,417 bytes vs full 299,612/211,913, ~97.2%/~96.0% smaller. Not a real-device, actual radio, battery, or maximum load performance claim.

Parallel team results identified against same exact source: full Go suite with race detector PASS, vet and Windows/Android target crossbuild PASS; web aggregate **206 checks across ten suites** (30 Node + 176 browser incl fixture and live checks); native Android Java **233 source/JVM checks**, actual SDK36 Java/generated gomobile/resources compilation PASS. Counts overlap in subject with independent QC; do not add into a fictitious number of unique end-to-end tests.

Earlier R8 executable (different SHA) completed a real three-peer 276,887,603-byte/13-file loopback ring in 107.607s, all byte hashes equal, zero duplicate receipts, preserved 24,641,536 B / 45,088,768 B acknowledged offsets across graceful quit and forced process interruption; measured combined peak RSS 90,898,432 B. Also earlier independent 71 focused core checks green, and R3/R4 broad direct transfer/integrity/consent cases; all historical evidence, not freshly rerun on this final artifact. Interrupted longer browser/background soak runs are **not** passes. An exact, uninterrupted long-term mobile-background run remains outstanding.

## Strict quality scores (out of 10)

| Category | Verified scope C/S only | Entire promised Windows + Android product | Evidence / constraint |
|---|---:|---:|---|
| Privacy/trust & data safety | 9 | 7 | Actual trusted loopback, exact grants/root and revoke, no-clobber, retention; historical wider security/failure cases. Native Windows reparse and DPAPI, real Android SAF provider behavior and app lifecycle not established for final devices; no independent penetration/security certification. |
| Functionality & reliability | 9 | 7 | 45/45 independent focused exact checks, 860-file convergence/restart, 51 version checks; full shared core building/testing. Actual physical end-to-end pair, reconnect, app lifecycle/permission, device storage and cross-platform transfers still unverified. |
| Interface & accessibility | 8 | 7 | Eight clean axe screens, exact visible path/consent, actual keyboard review, forced colors and WCAG-style text spacing, 206 web suite checks. Actual OS screen readers, Android pickers/camera, physical touch/rotation remain open. No broad compliance claim. |
| Runtime efficiency | 8 | 7 | Current exact 39.1 MiB two-peer sampled CLI RSS plus 86.8ms preview median; earlier three-peer/rate/resume results. Native WebView/physical low-end mobile RAM, battery, actual Wi-Fi/hotspot and sustained app background remain unverified. |
| Packaging & documentation | 9 | 7 | Exact frozen source and reproducible Linux binary, SHA-bound package artifacts, independent Android signer/ABI and Windows payload parity, SPDX/notice validation, guide. One optional generated-output link missing; no native Windows installation/uninstallation verification, no production signing identity, final native APK installation independently not established at this report cutoff. |

Whole-product scores deliberately remain below 8, even when the cloud-tested subsystem exceeds it. There has been no confirmed hard safety failure on this exact tested Linux scope and no package-structure failure; this is not a claim that the full product passes its native gate.

### Next acceptance gate

1. On a safe disposable Windows x64 test environment: verify install, run, pair, transfer, restart and remove app with Inbox/linked originals untouched, inspect DPAPI/reparse behavior, confirm performance on an ordinary PC. Do not disable Windows security. 
2. On physical ARM64 Android and native runtime: clean install correctly signed APK, actual picker grants, explicit send/accept, live camera/QR/manual pairing, cancel/back, real provider/collision/power/lifecycle cases, native linked-review pagination and exact chosen resolution, offline Internet-disabled local link, restart/revoke. If earlier candidates installed, preserve/export data before changing signer.
3. Run physical device-to-device Windows/Android same network/hotspot, interrupted resume and discovery/manual fallback, constrained device throughput/RSS/temperature, sustained background. Complete device usability and accessibility with actual assistive technology.
4. Only after passing these gates, consider production signing identity, update continuity and a public stable release.

Supporting archived independent evidence includes the two browser/root reports, narrow-viewport report, final scale metrics, SHA/manifest and the package-only evidence. Additional emulator attempt may be reported separately against exact APK SHA after this cutoff; no runtime inference has been made from package signatures.
