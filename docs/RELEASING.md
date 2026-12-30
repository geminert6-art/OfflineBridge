# Releasing OfflineBridge
OfflineBridge is an experimental **release candidate**. Package integrity does not certify native runtime, physical Wi-Fi, publisher identity or freedom from vulnerabilities. Keep independent copies of important files, and follow [the security model](SECURITY.md), [the QA gate](../qa/independent/GATE.md) and platform-specific verification.

## Freeze and rebuild from source
Use a reviewed source-only checkout. On x86-64 Linux (including WSL2 where suitable), follow [BUILD.md](../tools/BUILD.md) for the pinned official toolchain. The first build downloads dependencies; runtime remains offline, no account required.

```bash
python3 tools/bootstrap-linux.py --platform all
source tools/cloud-env.sh
go mod verify
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./internal/...
node --test web/tests/ui.test.mjs
python3 qa/packaging/test_spdx_exporter.py -v
python3 qa/packaging/test_source_tree.py -v
bash platform/android/tests/run-safe-files.sh
python3 tools/package-source.py
unzip -t dist/OfflineBridge-1.0.0-rc.1-source.zip
```

Test the real launcher, two-peer workflows and native devices with **disposable** state. Once the frozen source ZIP is prepared, extract into a new directory and compile that exact source rather than the mutable workspace:
```bash
TOOLS="$OB_TOOLS"
STORE="$PWD/dist"
TESTROOT="$(mktemp -d)"
unzip -q "$STORE/OfflineBridge-1.0.0-rc.1-source.zip" -d "$TESTROOT"
cd "$TESTROOT/OfflineBridge-1.0.0-rc.1"
export OB_TOOLS="$TOOLS" PYTHONDONTWRITEBYTECODE=1
source tools/cloud-env.sh
ARCHIVE="$STORE/OfflineBridge-1.0.0-rc.1-source.zip"
python3 tools/verify-source-tree.py --archive "$ARCHIVE" --tree . --out "$STORE/SOURCE_BEFORE.json"
go mod verify
go test -count=1 ./...
OB_OUT="$STORE" tools/build-windows.sh
OB_OUT="$STORE" tools/build-android.sh
python3 tools/verify-source-tree.py --archive "$ARCHIVE" --tree . --out "$STORE/SOURCE_AFTER.json"
cmp "$STORE/SOURCE_BEFORE.json" "$STORE/SOURCE_AFTER.json"
```
The Windows executable should reproduce with pinned inputs. Setup and APK package metadata, signing, and generic binding paths can change artifact hashes between builds. If source, assets, licensing or build inputs change, make a new frozen archive and repeat verification. Do not reuse an older build's hashes or QA verdict.

## Verify artifacts, inventory and SPDX metadata
Run from the extracted frozen source with Go, Android tools and 7-Zip available:
```bash
python3 tools/verify-release.py --dist "$STORE" \
  --source-zip "$STORE/OfflineBridge-1.0.0-rc.1-source.zip" \
  --report "$STORE/packaging-report.json" --checksums "$STORE/SHA256SUMS.txt"
python3 tools/build-inventory.py --dist "$STORE" --out "$STORE/BUILD_INVENTORY.json"

# Optional official JSON Schema validator; obtain once from SPDX, check pinned hash.
curl --fail --location --proto '=https' --proto-redir '=https' \
  https://raw.githubusercontent.com/spdx/spdx-spec/v2.3/schemas/spdx-schema.json \
  -o "$TESTROOT/spdx-2.3.json"
printf '%s  %s\n' \
  239208b7ac287b3cf5d9a9af23f9d69863971102a5e1587a27a398b43490b89b \
  "$TESTROOT/spdx-2.3.json" | sha256sum -c -

# Install Python jsonschema in your own isolated development environment if needed.
python3 tools/package-sbom.py --dist "$STORE" \
  --source-zip "$STORE/OfflineBridge-1.0.0-rc.1-source.zip" \
  --inventory "$STORE/BUILD_INVENTORY.json" --packaging-report "$STORE/packaging-report.json" \
  --schema "$TESTROOT/spdx-2.3.json" \
  --out "$STORE/OfflineBridge.spdx.json" --manifest "$STORE/RELEASE_MANIFEST.json" \
  --android-signing development
```
For an APK built using your own authorized persistent release signer, choose `--android-signing release`. Full export requires the verified complete package set and actual source/artifact digest parity. It checks compiled Go module metadata against the source, the two ABIs, embedded Web QR bundle bytes, native ZXing class presence and locked input provenance, exact licenses, installer payload and actual APK signer. The SPDX 2.3 SBOM distinguishes actual artifacts from build/tool inputs; Go h1 directory checksums are not ZIP SHA-256s and upstream ZXing JAR SHA is not DEX SHA. Composite licensing uses NOASSERTION where uncertain. The manifest records public signer fingerprint and unsigned Windows status, not private keys or a publisher certification. Official schema validation is not a vulnerability scan.

Optionally make a separate reviewed evidence archive: `python3 tools/package-evidence.py --out "$STORE/OfflineBridge-QA.zip" --plan <reviewed-plan.json>`. Pass `--qa-evidence "$STORE/OfflineBridge-QA.zip"` to the metadata exporter. The default evidence plan is historical R3, not an automatic final verdict. Check screenshots visually for secrets and include exact tested build identifiers; exclude private paths, identities, invitations, QR secrets, runtime state and raw logs.

Update download checksums (exclude the checksum file itself):
```bash
cd "$STORE"
sha256sum OfflineBridge-1.0.0-rc.1-* OfflineBridge.spdx.json \
  RELEASE_MANIFEST.json BUILD_INVENTORY.json packaging-report.json > SHA256SUMS.txt
sha256sum -c SHA256SUMS.txt
```
Include reviewed QA if present. PowerShell: `Get-FileHash .\OfflineBridge-1.0.0-rc.1-windows-x64-setup.exe -Algorithm SHA256`. Matching a checksum detects wrong bytes, not whether a publisher is trustworthy.

## Signing and updates
**Android:** default APKs have development test signatures, not a store release identity. Different signing certificates cannot update one another in place. Do not casually uninstall or lose the private Inbox, trust and history. Before switching signing identities, preserve and verify important files and recovery state. Generate a private key once using your own secured storage/backup outside the checkout; for example, use interactive `keytool -genkeypair -storetype PKCS12` with a private keystore path and alias. See [BUILD.md](../tools/BUILD.md) for the signing environment variables. Never paste/commit/share keystore passwords, private keys, runtime identity data or pairing invitations. Reuse application ID and authorized signer for updates, increase VERSION_CODE, and align the app source version with package labels. Compare the public signing cert SHA-256.

**Windows:** supplied builds are unsigned Authenticode. Do not turn off SmartScreen or security software. If you have an authorized signing setup, sign the portable executable before constructing the installer and separately sign/verify the installer using your own workflow. Reverify payload parity and hashes after signing. A certificate table by itself is not proof of trusted signature.

## Optional owner-managed GitHub repository
Do not publish automatically. In a fresh source-only extraction, inspect every staged path/content before making a public repository. Keep project license, third-party notices, vetted source/docs/test fixtures and workflow files, not `.toolchain`, signing or runtime identity files, logs, raw screenshots, APKs/EXEs, backups or user content.

```bash
git init
git branch -M main
git status --short
git add .
git diff --cached --stat
git diff --cached --name-only
# Only after reviewing staged files:
git commit -m "Initial OfflineBridge release candidate"
# Create your own empty repo on GitHub and substitute its URL.
git remote add origin https://github.com/YOUR-USERNAME/YOUR-REPO.git
git remote -v
git push -u origin main
```
Do not force-push or overwrite an unrelated repository. Keep credentials in GitHub's official sign-in/credential flow. The checked-in Actions workflow is optional; no external job was run by this tool. Its package job uses a disposable development signer, not a durable release key. It generates package metadata; run official pinned schema validation before publishing a maintained release. Attach exact reviewed artifacts, source ZIP, checksums, SPDX, manifest and QA evidence only as a release candidate/prerelease. Verify download links afterwards. State any hardware/security HOLD rather than claiming production-ready. No purchase or paid service is required.
