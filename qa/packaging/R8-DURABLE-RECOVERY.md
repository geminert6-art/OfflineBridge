# Historical reconstructed R8 — durable package checkpoint

This package set is a **historical recovery checkpoint**, not the final release. R8 predates later UI forced-refresh/copy-loop and native UX improvements. The second cloud reset erased the transient first Windows setup and raw source-input manifests. The exact retained R8 source and APK were independently restored from the owner's private saved files and SHA-256 verified; Windows was rebuilt only from a fresh extraction of that exact source.

| R8 artifact | Verified bytes | SHA-256 |
|---|---:|---|
| Source ZIP, 409 files | 1,527,912 | `a9923d62bfe49dd2d4c7a889dc31ad5e859ddde16f94a73ebf431347c2645a26` |
| Android APK, versionName 1.0.0-rc.1-androidrestored8, code 8 | 22,016,760 | `00c8a177bcca41fa41d5e3391212ffe9fdb1db0923a58de5037098eb422c47f2` |
| Windows x64 portable | 11,840,512 | `f3778cc50c4af3c59aba3a1728faa6170171fb7d86fe77fc3537e2d423f04bf0` |
| Rebuilt Windows setup | 3,884,813 | `5be04d4f25b8a44c8467a9c41d9bce0ce140119779cf07c019c80c8f54d0c188` |

Windows portable output reproduced **byte-for-byte** across the second reset. The newly created setup metadata changed, but its extracted executable, project license and third-party notices were exact. Windows artifacts are unsigned.

Before the second reset, the Android and packaging engineers independently observed that the R8 before/after declared source input manifests were identical (manifest SHA-256 `e6596a82fcc2564ffc4724f2dde837e529eaa4d62965ecb867763fa29a00f100`); **198/198** declared input file hashes matched the retained archive, zero different or missing. The subsequently added 100 extensionless Go fuzz seeds are clearly test-only. This is historical input-concordance evidence, not a claim that the Android build started from an extracted source ZIP. The exact same retained source/APK SHA-256 and source archive CRC were rechecked after restoration. Original raw manifests were never retained or reconstructed.

Using minimal read-only Android build tools and JRE, the complete package verifier was rerun on the exact retained APK, source and freshly produced Windows artifacts: **4/4 PASS**. APK v2/v3 signatures, public certificate SHA-256 `8f27a4031cdbd762e9d144dede57ccdfbd73d23550c76b8811a6f86b1a8389ec`, arm64-v8a and x86_64 16 KiB ELF/ZIP alignment, native ZXing DEX, scoped/private Android manifest and exact distribution notices verified. The historical R8 development signing key was deliberately not retained; subsequent builds using a different key cannot in-place update this APK.

Actual binary inventory identified three compiled Go module components, two embedded web components and native ZXing input. **Official SPDX 2.3 schema validation PASS** with 26 packages, 50 relationships. Metadata proof preserves exact archived Quick Start HTML and six reviewed screenshot asset digests; no raw invitations, UI hierarchy dumps, private logs or identities. Eleven artifact/metadata SHA-256 checks passed. The source, APK, both Windows artifacts, release manifest, checksums, SPDX, and compact metadata/proof archive were all individually retained before continuing work.

No physical Windows installation or actual hardware performance certification; exact R8 emulator tests were in progress when transport reset. Runtime results must remain tied to their own tested hashes. All package labels and provenance are historical, not production-readiness assertions. A final frozen post-fix source needs a new complete verification and independent QC.

No external publishing, remote CI, paid tools, or user's PC access was used.
