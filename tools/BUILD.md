# Build, sign, and verify OfflineBridge

**What ships:** one Windows x64 executable (the same bytes whether portable or installed); one per-user offline Windows installer; one APK containing arm64-v8a + x86_64 JNI libraries. Windows serves the UI from the executable on loopback. Android starts with its native transfer workspace by default; a functional installed System WebView is only needed for the optional external/full browser workspace. Windows uses the local browser/Edge app-mode interface. Nothing in the app fetches the SDK at runtime. The build itself needs a working network to obtain dependencies on first use, or already populated caches.

## Fast path: x86-64 Linux, including WSL2 on Windows

Start in the source root. Prerequisites: Bash 4+, Python 3.11+, curl, GNU tar, unzip, dpkg-deb, a C toolchain/standard system libraries and sufficient disk space. The SDK/NDK and JVM are large; allow at least 7 GiB for a fresh mobile build. For Windows-only, use `--platform windows` (much smaller). Use the SDK subject to its published license in your own environment.

```bash
python3 tools/bootstrap-linux.py --print-lock   # Review exact archive URLs and SHA-256s.
python3 tools/bootstrap-linux.py --platform all # Downloads into .toolchain only, no sudo.
source tools/cloud-env.sh
go version
go mod verify
go test ./...
tools/build-windows.sh
tools/build-android.sh                          # Signed with a personal development/test key.
```

The pinned build tested here used Go 1.27.5 (module minimum 1.26), Temurin JDK 21, Android SDK 36 / build-tools 36.0.0 / NDK r28c, the exact `golang.org/x/mobile` version in `go.mod`, NSIS 3.11, and GNU windres 2.44 (version metadata and app icon). The bootstrap verifies SHA-256 before extracting any archive; Go verifies module hashes. Review `toolchains-linux-x64.json` for exact versions and origin. You can provide your own equivalent installed tools instead: put Go, gomobile/gobind, makensis, x86_64-w64-mingw32-windres, a C preprocessor (cpp), and the JDK on PATH; set JAVA_HOME, ANDROID_HOME, ANDROID_NDK_HOME and optionally ANDROID_BUILD_TOOLS. macOS or native builds may work with manual tools but were not the reference build.

The Android build helper also fetches **ZXing Core 3.5.3** once from the pinned official Maven Central artifact through tools/fetch-android-zxing.sh; it verifies SHA-256 and file size before Java/D8 compilation. For an offline build with the official jar already available, set OB_ZXING_JAR to its local path; the same checks are enforced. The APK contains offline native QR decoding, not a runtime download or remote scanner. Source ZIPs retain the reader license and provenance, not the dependency jar cache.

Output defaults to `dist/OfflineBridge-1.0.0-rc.1-windows-x64-setup.exe`, `dist/OfflineBridge-1.0.0-rc.1-windows-x64.exe`, `dist/OfflineBridge-1.0.0-rc.1-android.apk`. Change `VERSION` (package label), `VERSION_CODE` (Android monotonic integer), or `OB_OUT` (output folder) explicitly. For a new release also update the core app version in source so the displayed protocol/app version matches the labeled packages; test-only Android version suffixes need not imply a different runtime version. Both Android ABIs are bundled by default, min API 26, target 36. Basic desktop rebuild directly: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w -H=windowsgui" -o OfflineBridge.exe ./cmd/offlinebridge`.

## Signing

- Windows outputs are **not Authenticode signed** by these scripts. Do not disable SmartScreen globally. Prefer your own verifiable build if you cannot verify the publisher/distribution. If signing for production, sign the app before generating the installer, then Authenticode-sign the installer using your own signing workflow. Signing certificates are not bundled.
- Default Android APKs are signed with a **test identity**. The first development build creates a PKCS#12 key and private password under `.toolchain/private/android-development` with restrictive permissions. This material stays out of source/artifacts. Two independent checkouts can therefore produce installable APKs with different signing identities. Android won't accept an in-place update signed by a different certificate. Do not delete a working installation to switch signers without exporting or safely retaining your data.
- For user-distributable updates, generate and securely back up your own private keystore once. Set `OB_ANDROID_SIGNING=release`, `OB_KEYSTORE=/private/path.p12`, `OB_KEY_ALIAS`, and secret environment variables `OB_KEYSTORE_PASS`, optionally `OB_KEY_PASS`. Run `tools/build-android.sh`. Do not commit, archive, publish, paste into chat, or print the passwords/key. A production-signed APK is materially different from a development/test-signed APK, even if application code matches. A signature confirms consistency of signer, not independent review of the software.

## Verification

```bash
source tools/cloud-env.sh
APK=dist/OfflineBridge-1.0.0-rc.1-android.apk
apksigner verify --min-sdk-version 26 --verbose --print-certs "$APK"
zipalign -c -P 16 4 "$APK"
aapt dump badging "$APK" | head
unzip -l "$APK" | grep -E 'classes.*dex|libgojni|offlinebridge-notices'
sha256sum dist/OfflineBridge-*
go version -m dist/OfflineBridge-1.0.0-rc.1-windows-x64.exe
```

For a single machine-readable packaging report (includes installer extraction parity, embedded manifest and icon, ELF/ZIP 16-KiB compatibility, signer, scope checks and optional source archive secret checks), install 7-Zip (`7zz` or `7z`) first:
```bash
python3 tools/verify-release.py --dist dist --report qa/packaging/latest.json
# For a final publication bundle add:
#   --source-zip dist/OfflineBridge-source.zip --checksums dist/SHA256SUMS.txt
```
`tools/generate-notices.py` refreshes THIRD_PARTY_NOTICES.txt after dependencies change. Windows version resources are rebuilt from source in a temporary staging directory; the checked-in ICO is generated from the same `web/assets/mark.svg` as the UI (regenerate only when changing the design with `tools/generate-windows-icon.py`, Inkscape and Pillow).

The Windows portable executable also embeds the complete distribution license and notices as PE data resources. The installer places their readable text beside the installed executable.

The Windows installer requests **no administrator rights**. It installs only in the current user's `%LOCALAPPDATA%\Programs\OfflineBridge`, adds a Start-menu shortcut and an Apps & Features entry. It never adds firewall exceptions or auto-start. The uninstaller removes known installed files and its shortcut/registry keys; it deliberately preserves user data and pairing state. Replacing an unrelated existing directory is refused.

**Rebuilding locally** can regenerate the portable source-level functionality. A signed APK includes its signer (and signing implementation details), Go Mobile records a generic temporary binding source replacement path, and NSIS builds may record file times. The Android build stages sources under a generic temporary directory and refuses original private checkout paths in native binary metadata. Do not expect personal-signing or filesystem-dependent package SHA-256s to match a separately produced public artifact; compare known release hashes to the actual downloaded files. A successful cross-build or signature check is **not** evidence the UI launches on your own hardware: consult the independently reported QA matrix.

**Tool licenses/provenance:** [Go downloads](https://go.dev/dl/), [Eclipse Temurin JDK](https://adoptium.net/temurin/releases/), [Android SDK tools](https://developer.android.com/tools), [Android NDK](https://developer.android.com/ndk/downloads), [Go Mobile](https://pkg.go.dev/golang.org/x/mobile/cmd/gomobile), [NSIS](https://nsis.sourceforge.io/). Only compiled application code, necessary runtime library code, and notices travel inside release packages; the compiler, SDK, emulator, and build credentials do not.

## Source distribution and CI

`python3 tools/package-source.py` makes a CRC-verified deterministic ZIP from an explicit allowlist, not from the entire checkout. The Android JNI binding build similarly stages only the target package and its actual selected dependency source files (including embedded assets), instead of recording a personal checkout path. Tool downloads, keystores, runtime folders, private launch logs, raw captures, and in-progress work notes are excluded. Add legitimate new source paths deliberately when changing the layout. After extracting, rebuild and rerun tests; an archive CRC alone does not prove completeness. `tools/verify-source-tree.py` checks the archived and extracted file bytes + POSIX modes, missing/extra files and directories, and links. Run it before and after compilation on Linux/WSL, keeping its JSON proof outside the extracted tree. See [the release procedure](../docs/RELEASING.md) for exact commands.

`python3 tools/build-inventory.py --dist dist --out dist/BUILD_INVENTORY.json` records versions/checksums of Go modules read directly from the actual Windows and two packaged Android JNI binaries, hashes of the offline UI libraries, tool archive locks and distribution artifact hashes. It is a transparent provenance inventory, not a vulnerability assessment.
`tools/package-evidence.py --out dist/OfflineBridge-QA.zip --plan <reviewed-json-plan>` optionally archives explicitly selected synthetic QA reports/screenshots, with exact report build hashes and sanitized labels. The default plan illustrates historical R3 tests; never present it as final native hardware acceptance. Review all screenshots for any secrets before selecting them.

The installer also rejects known reparse-point substitutions along its own install path; this is a conservative preflight, not protection against an already compromised current-user account racing an installation. Native Windows installation and upgrade/uninstall behaviors require the platform acceptance tests.

The supplied GitHub Actions workflow is an opt-in repository file, not an already executed or published remote job. If you publish and enable it, Linux and Windows Go tests will run on push/PR; package builds (large Android toolchain) only run via manual dispatch when selected. Generated workflow APKs have ephemeral test identities and aren't updates for a release-signed install. Only public build output in `dist/` is uploaded; no signing keys, private state or app-data samples.

## Optional pinned local QA tooling

Run python3 tools/bootstrap-qa-linux.py to verify and install the exact Chrome for Testing headless shell, axe-core bundle and 7-Zip into the local .toolchain directory only. Add --formatters to restore verified Prettier and Ruff development formatters. Pinned URLs, sizes and checksums are in tools/qa-toolchains-linux-x64.json. Browser/axe tools are dev-only, never runtime dependencies or release artifacts. The browser archive digest is an observed pin from the official published catalog/download; npm/PyPI/Debian checksums were additionally checked against their official metadata at selection. No emulator or Wine download is part of this bootstrap.
