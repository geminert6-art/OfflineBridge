# SPDX metadata verification checkpoint

Before the cloud reset, the actual hour-two coherent Windows/Android/source build exported 26 SPDX 2.3 packages/50 resolved relationships and passed the official JSON Schema (45,312 bytes, SHA-256 `239208b7ac287b3cf5d9a9af23f9d69863971102a5e1587a27a398b43490b89b`). Earlier actual historical Windows-only candidate exported 14/21 and correctly refused a complete release claim. Altered artifact digest, invented module version, bad schema, and incomplete report were rejected. This historical evidence describes deleted transient artifacts, not recovered binaries.

The exporter and release guide have been reconstructed after restoration. The locked official schema was downloaded and verified again. Six offline synthetic unit tests passed, plus a synthetic document validated against that official schema. Complete real reconstruction validation is required against the next newly frozen Windows/Android/source build. It must not be represented as an already verified full package set solely because the earlier implementation passed.

See `docs/RELEASING.md` for exact build, metadata and user-controlled publication commands. No publication or independent vulnerability certification.
