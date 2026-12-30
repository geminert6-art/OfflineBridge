# Packaging preflight (not product acceptance)

The cloud preflight built a **separate synthetic fixture** before OfflineBridge product integration. It is intentionally excluded from product releases.

- Vendor-supplied Go 1.27.5, Temurin 21.0.13.1, Android SDK 36/build tools 36.0.0 + NDK 28.2.13676358, Go Mobile pinned in go.mod, NSIS 3.11 and windres 2.44 were installed within the project. Locked sizes/SHA-256 are in `tools/toolchains-linux-x64.json`.
- A tiny Go package was bound to arm64-v8a and x86_64; the AAR contained both native libraries and Android Java classes. A Java test activity invoked the generated native binding. Its APK validated v2 and v3 signatures, 16-KiB ZIP alignment, and 16-KiB ELF PT_LOAD alignment for both ABIs.
- A real Windows x64 Go **fixture executable** was cross-built with seven icon sizes, version resources and a non-elevating manifest; the NSIS fixture installer compiled, decompressed, and produced an executable byte-identical to the portable fixture. This was **not** a real Windows installation or product test.
- A private Wine/Xvfb smoke attempt did not launch because the cloud environment prohibits required Unix-domain sockets. The Windows workflow is configured to run actual Windows Go tests when an owner runs CI. No hosted CI job, public repository or paid service was created.
- Android software emulation (AOSP API 34, no KVM) cold-booted in ~377 seconds; adb installed the signed fixture successfully and Android reported a successful cold activity launch (~11.1 s guest test launch). The session exited 137 before the UI hierarchy/screenshot assertion completed, so displayed text was not independently verified. The emulator is stopped. Product usability/performance cannot be inferred from this tiny fixture or from host speed.

See the later independent report and final release package verification for actual OfflineBridge findings.
