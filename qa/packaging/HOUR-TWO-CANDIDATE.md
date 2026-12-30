# Historical hour-two verification (prior cloud workspace)

The 21:31:22 UTC snapshot predates later web exact-leading-space exclusion fixes and native Lite refinements. **The cloud executor reset at approximately 21:40 UTC and erased its local binaries, test logs and source archive before they were separately retained.** These are recorded prior observations, not currently available deliverables. Rebuild from recovered and corrected source. Do not present prior hashes as current package hashes.

The then-immutable 501-file, 1,602,335-byte source archive (201 retained Go fuzz seeds) matched all working files immediately after capture and had SHA-256 `42a509f880c29657150a75fb027c67697920c92efbca80c67c83c88a770ade14`. Both packages were built from its extraction:

- Windows portable 11,833,344 bytes: `cc4846620c64ba0633c3be7918805a46ef2171c1d0f9b99308c166ab55037775`.
- Windows setup 3,881,144 bytes: `f349190c386824652f4498607d1fb10e605d7256917d750e6b686b8e73ef1cdd`; extraction matched portable bytes.
- Android dev-signed APK 21,992,184 bytes: `a0585f784d1a62c1978eaab62571542bc62a0898dbd18418bc9ee61849d5c784`, versionCode 6, verified v2/v3 and both 16 KiB ABIs, ZXing DEX and scoped manifest.
- Complete structural package verifier 4/4; actual compiled module inventory + SPDX 2.3 official schema 26 packages/50 relationships; nine artifact/metadata checksums verified at the time.

Prior extracted-source normal and race Go gates passed all five test-bearing packages; vet passed; Node 25/25, SPDX exporter 6/6, Java file/mirror fixtures 54/54, Linux desktop process lifecycle 12/12 and 96 MiB shutdown/rejoin 9/9 (durable 4 MiB, exact data resumed in 2.328 seconds loopback). No claim of physical Windows install or exact APK native runtime from that run.

The cloud-only reset intentionally did not retain private development signing keys. New candidates need a new development signing identity; they cannot in-place update an installation signed with the old identity. The old hour-two fuzz corpus is not asserted recovered. Any new corpus must be recorded from actual regenerated tests.

Only the earlier hour-one source checkpoint was verified retained and restored. No old artifacts were fetched externally, no paid service or user PC accessed, no release published.
