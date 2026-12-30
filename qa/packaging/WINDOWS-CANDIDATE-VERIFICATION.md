# Windows and source packaging development verification

These are **historical cloud candidate checks**, not the final release's exact artifacts and not actual Windows install/runtime acceptance.

## Fresh-source reproducibility (candidate captured 2026-12-29 20:37 UTC)

The allowlisted source ZIP contained 198 files, 607,214 bytes, SHA-256 `e109c439fa494594d37a04e7ee2de78b1e79e58314245103e2fbf00b195bb360`. It was freshly decompressed and CRC validated. All subsequent tests/builds ran from the extracted source, without a dependency or tool directory inside that extraction, using external verified tool caches.

- `go mod verify` passed.
- `go test -count=1 ./...`: all five Go test packages passed (desktop entrypoint, app, identity, syncplan, transfer); mobile, embedded web, and peerfixture Go packages compiled with no tests.
- Actual extracted-source Linux process lifecycle smoke: 12/12 assertions passed. Abrupt owner stop, reopening, stale record replacement, authenticated UI payload, identity recovery and SIGTERM cleanup were observed.
- Actual extracted-source 96 MiB loopback transfer lifecycle: 4 MiB durable receiver offset after abrupt stop, rejoined and completed in 2.583 seconds on the cloud host. Not Wi-Fi performance.
- Node UI model tests: 14/14 passed.
- Two independently rebuilt Windows portable x64 executables from the same extracted source were byte-for-byte identical, SHA-256 `71f2be172cbe66cb7e1bab2665de3b4b0a52bd3affedae6d8027ba76f6b549b9`.
- The two NSIS setup files differed in package metadata. Both extracted the byte-identical portable executable and exact readable LICENSE/THIRD_PARTY_NOTICES. The expected reproducibility distinction is documented in `tools/BUILD.md`.

## Guarded setup and complete notices (candidate captured 2026-12-29 20:44 UTC)

After adding SDK runtime and UI license notices plus known reparse-path refusal in the non-elevating installer, a fresh source snapshot was packaged and tested:

| Artifact | Size (bytes) | SHA-256 |
|---|---:|---|
| Windows x64 portable | 11,549,696 | `1f307c1adca5872dc199194ce62c2e391b42e38a33308a81c57232d9a959f205` |
| Windows x64 setup | 3,814,417 | `e36d9c3d116d6fc770d85ce109087f6fb5805f0999d032997cea93f33e7d20b2` |
| Source ZIP (231 files) | 1,294,505 | `abd4576bfdf42658b75afd1f5e8a5df6f10fa55da404c530accac5b340141e22` |

The actual selected packaging verifier reported PASS for all three checks: native x64 GUI PE with seven icon sizes, expected version, asInvoker manifest and exact embedded license/notice resources; actual installer self-extract payload parity and exact readable notices; source CRC/completeness/private-material exclusion. Full-package verdict remained false because this verification run intentionally omitted Android.

**Not verified:** Authenticode signing (unsigned), installation on real Windows, installer reparse/upgrade/uninstall behavior on Windows, DPAPI/tray runtime, and physical Windows/Android network performance. A compatibility-runtime attempt could not initialize local socket support in the cloud. Native-device acceptance remains independent from packaging. The final package should be built and hashed again from the frozen source; do not reuse this candidate's hashes for a newer build.
