# Receiving a file safely

OfflineBridge treats a transfer as an **offer**, not a remote write permission. A paired sender proposes relative filenames, lengths and SHA-256 digests. The receiver creates the job ID, displays the offer, and chooses the destination locally. No payload is written until the receiver approves it. Rejection does not touch the destination. This document describes the inbox engine; pairing, folder-sync policy, and platform file pickers are separate layers.

## What happens to my files?

- New content is staged in a private, app-named directory on the selected volume. It is not readable through a remote directory-listing API and is never executed. Windows filesystem ACLs or Android app-private storage still determine local OS access.
- Each request is tied to the authenticated sender, job, exact manifest path, committed byte offset, and length. A chunk is acknowledged after its bytes are flushed and its progress journal is committed. An interrupted upload restarts from the last acknowledged offset. An exact retry of already committed bytes is harmless; a different or overlapping retry is rejected.
- The receiver reads the complete staged file to check its byte length and SHA-256 **before** publishing it. Checks are end-to-end per file, not rolling-delta or per-chunk hashes. A digest mismatch resets only that unpublished file to zero. No corrupt file is intentionally exposed at the requested name.
- An existing ordinary file is never replaced by an inbox send. If `report.pdf` already exists, the receiver keeps it and publishes the new one as `report (2).pdf`, or the next available suffix. The local receipt includes the actual relative name; the peer does not need to learn local collision names.
- Cancellation removes partials belonging to the offer and keeps files that were already published. It does not recursively delete a selected folder. Unrecognized staging content is left alone, which can require manual inspection.
- No receipt is fabricated after an interruption. An intent is saved before the final no-replace operation. A retry verifies the held source/destination object identity, expected size and hash when reconciling an interrupted publish. If a name was replaced or its ownership cannot be established, the engine fails closed and preserves the visible data.

## Resume behavior

| Event | Result |
|---|---|
| Response lost after a chunk commit | Poll the offer offset, then resume. Sending the same bytes again at the same committed range is safe. |
| Disk write reached the stage but its offset was not committed | Discard the unacknowledged suffix before continuing. |
| A partial file was shortened or removed | Restart that one file; do not advance past missing bytes. |
| Process stopped mid-approval | Pending is **not** approved. A renewed local approval can adopt only a stage with the matching private ownership marker. |
| Process stopped immediately after final publication | Use the durable intent and actual filesystem identity to recover the receipt without creating another copy. |
| User moved/replaced the selected root or private staging | Do not silently switch to the replacement directory. Restore the original folder or cancel and make a new offer. |
| File becomes modified after being received | OfflineBridge does not “repair” or overwrite the user's edit. Use sync preview for later changes. |

## Limits and storage

A single offer accepts 1–512 ordinary files, up to 64 GiB per file and 128 GiB total. Paths are slash-separated, at most 1,024 UTF-8 bytes with at most 32 components of 240 bytes each. The engine also caps total manifest text, 32 active offers overall, eight active per sender, and 192 compacted terminal receipts (cleanup-pending records are retained within a bounded ceiling). Apps and platforms can impose smaller limits.

Chunks are at most 4 MiB and at most four chunk bodies are buffered concurrently. Hash verification streams through a 128 KiB buffer. Immutable snapshots keep status polling responsive while a large file is being hashed. New approvals check free space against all remaining approved payloads on the same storage volume, plus an 8 MiB reserve. Writes recheck available space. Filesystem quotas, other apps and Android document providers can still cause a clean storage failure.

Ordinary Unicode names are supported. Ambiguous or nonportable paths, Windows device/alternate-stream names, control/format characters, reserved application names, case-equivalent manifest aliases, and file/folder prefix clashes are rejected. Manifest order is preserved; SHA-256 text is normalized to lowercase. Permissions, hardlinks, symbolic links and executable mode bits are not reproduced from a sender.

## Filesystem guarantees and limits

Directories are inspected and opened through pinned handles. Local destination and stage roots must still correspond to the original selected directories; link/reparse paths and substituted stage objects are refused. A staged file opened for writing must be a single ordinary file with a single link. Final publication uses a no-overwrite operation against a held destination directory, never an unconditional replacing rename. Linux/Android use handle-relative linking or atomic no-replace rename; Windows uses relative NT file-link/no-replace rename information on the open file handle. If the backend does not provide a safe primitive, the engine refuses publication instead of silently falling back. Network filesystems, removable media and document providers differ: test the actual target.

Payload and metadata files are flushed; POSIX directory entries are also synced. Exact guarantees across sudden power loss depend on the filesystem, OS and device storage. The package does not defend against a malicious process with the same OS account and unrestricted control of app state or storage, a compromised OS, or a recipient intentionally sharing their received copy.

On Android, publish only into the app's authorized local staging/inbox, then use the native Storage Access Framework adapter for user-granted document locations. Do not resolve a document URI into a guessed filesystem path. A SAF provider can have different collision, rename and durability semantics; app-level verification is separate from this engine's package tests.

## Integration checklist

`Open(stateDirectory)` takes a dedicated, exclusive state directory. Close its manager on normal shutdown. The receive root must be an existing absolute local selection separate from the state directory. Use `GetForPeer(peerID,offerID)` for remote status and `Get` / `List` for local receipt views. The LAN layer must use its actual verified TLS-session peer ID, enforce trust on every request, keep local-only Approve/Reject off the LAN API, and impose request deadlines and body/header limits. For revocation, deny further transport requests and call `CancelPeer`. Do not return private errors containing local absolute paths to a peer.

The inbox guarantees file-at-a-time publication, **not** an all-or-nothing transaction across the entire batch. The folder-sync layer separately handles reviewed updates, conflicts and recoverable old versions; remote inbox files cannot directly overwrite a sync target.


### Protected sync receipts
Up to 32 app-pinned sync receipts are retained independently of normal terminal history compaction (maximum 256 total records). Pinned incoming updates remain private until explicit reviewed application or discard. Completed verified application releases the pin only after durable receipt state and private staging cleanup. Recovery reconciles interrupted metadata writes without exposing orphan protected receipts as ordinary transfers.
