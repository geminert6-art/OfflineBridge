# Transfer performance and interruption behavior

These measurements are **not a Wi‑Fi speed claim**. They came from two production OfflineBridge application instances in one Linux cloud process (Go 1.27.5, linux/amd64, GOMAXPROCS=9), real TCP loopback, mutual TLS, real streaming uploads, private staging files, durable receiver journals, consent and independently re-read SHA-256 results. The cloud computer was shared with other project work. Physical Android flash, Windows disks, firewall settings, Wi‑Fi airtime and file-provider behavior can all differ.

## What was measured

The opt-in benchmark uses the product's actual HTTP UI and peer handlers. A counting TLS listener wraps the receiver; it does not replace the transport, disk engine or authorization. It pairs the two apps, uploads real deterministic bytes to the local UI, creates an offer, approves it, waits for confirmed completion, then opens every installed receiver file and checks its byte count and whole-file SHA-256 against the generated source. The large fixture is a bounded pattern stream, not a 256 MiB heap allocation.

The **active interval** runs from receipt of the first chunk request to return from the last file-finalization handler. It includes server storage and hash verification, not the user's approval or local staging. The separate **accept → complete** interval includes the sender's next approval poll and its final confirmed receipt. Control bytes are *uncompressed JSON response bodies*, excluding TLS/HTTP headers and actual file payload. Sampled RSS and CPU cover **both peers and the test harness in one process**.

| Dataset | Active time (median) | Accept → confirmed | Payload / active time | Sampled peak process RSS* | Full status GETs |
|---|---:|---:|---:|---:|---:|
| 1 × 64 MiB | 0.190 s | 0.490 s | 336.8 MiB/s | 29.8 MiB | 2 |
| 1 × 256 MiB | 1.162 s | 1.478 s | 220.3 MiB/s | 30.2 MiB | 2 |
| 256 × 4 KiB, 1 MiB total | 0.564 s | 0.851 s | 1.77 MiB/s | 22.7 MiB | 2 |

*Median across three runs; RSS sampled every 15 ms, not a guaranteed upper bound. The 256 MiB file produced 64 × 4 MiB durable chunk writes, without holding the whole file in memory. Larger files use more disk and time, not a corresponding file-sized heap buffer. The opt-in sender rate cap changes request sizes and pacing. File system fsync latency dominates many-small-file workloads.

For 256 small files, the development baseline made **513** full status GETs and returned **31,342,085** control bytes. The optimized pipeline made **2** GETs and returned **154,707** bytes: approximately 99.5% less control traffic by this measure. Baseline active time was 1.692 s; the three optimized runs had a 0.564 s median. Cumulative (not peak) Go allocation fell from 910.7 MiB to 209.7 MiB. TLS plus CPU, metadata and durable writes are still real costs; large-file speeds varied with concurrent work. The baseline is a single sample, not a controlled multi-run latency claim.

These are historical development measurements; raw baseline/optimized logs were not bundled in the source archive. The curated release QA archive and current reproducible test harnesses identify later exact measurements and their scope. Do not infer Android or physical Windows launch success from these numbers.

## How the sender avoids wasted work

- The receiver issues an opaque offer ID. A stable sender request ID prevents a lost creation response from creating duplicate prompts within retained offer history.
- An exact acknowledged **next offset** advances a file. A generic 200 is not evidence of written bytes. A successful finalization receipt must match offer ID, path and size. Completion is reported only after a full peer status confirms every offered file at the exact size and marked verified.
- Folder offers persist the exact original common-ancestor metadata for each selected path, including explicit absence. A later comparison, app restart or lost creation response cannot reinterpret a staged revision against a different ancestor. Legacy incomplete folder jobs stop for fresh preview rather than silently assuming absent ancestry.
- The sender streams a bounded section from the user's approved private staged snapshot. It reuses the open file handle and checks job state, peer trust and folder permissions between requests. It does not reopen the original path or re-read the whole file per chunk.
- On an ambiguous response (for example a Wi‑Fi interruption), the sender queries authoritative receiver progress before transmitting again. The receiver independently verifies full-file SHA-256 before no-clobber publication. Partial bytes are not treated as a completed file.
- While an offer is still pending, a conditional poll can return only its opaque ID, authenticated sender ID and pending status (under 200 response bytes in the integration test) instead of re-sending the entire manifest every poll. A short response **cannot** grant approval or claim completion.
- If the receiver rolls back previously acknowledged bytes, the sender rehashes its staged snapshot before uploading that file again. A corrupted staged copy pauses with instructions to reselect the original.
- Normal progress updates are coalesced. The receiver, not the sender's progress display, is the authority on durable offsets. The sender persists identity and offer ID before continuing and checkpoints important status transitions.
- Six outgoing jobs can run at once, no more than two to the same peer. Additional accepted local work stays queued rather than falsely failing. Bounded retries eventually pause work; **Retry** resumes from the peer's recorded offset. After an app/process restart, interrupted jobs start paused, not silently resent.
- The optional limit is **per active transfer**, in KiB/s (1024 bytes/s); zero is unlimited. A context-aware reader paces actual streamed bytes; pausing or revoking interrupts waits. Concurrent jobs may together use more than one job's setting.
- Staging checks available disk space and reserves both a per-volume safety margin and bounded aggregate capacity. Large sync batches share a single anchored staging-root handle, avoiding one directory descriptor per selected file. Only private, journal-identified partial files are cleaned after an interruption. Removing finished staged copies does not remove original files, received files, unsubmitted drafts or files needed by a paused transfer.

## Reproduce

With the documented Go toolchain:

```sh
go test -race ./internal/app -run '^TestSender' -count=1
OFFLINEBRIDGE_PERF=1 go test ./internal/app -run '^TestPerformanceTwoPeer$' -count=3 -v -timeout=8m
```

Allow at least 1 GiB free in the test temporary directory for the full run. On Linux, the optional process metrics read `/proc/self/status` and `/proc/self/stat` (user + system ticks with the OS's CLK_TCK). Other platforms can execute the functional workflow but may not expose these measurements. Tests use disposable identities and folders and do not touch personal files.

Regression cases include deliberately losing *responses* after a normal receiver commits an offer, a chunk and finalization; restarting the sender after 4 MiB of a real multi-chunk transfer; enforcing the configured rate; preserving terminal cancellation with queued jobs; rejecting inconsistent completion; and safely retaining private drafts and resumable files across cleanup.

For opt-in folder comparisons, limits and consent changes, see [Background folder links](BACKGROUND.md).

## Resumed exact shared-core measurements

The real R8 Linux three-peer loopback ring completed 276,887,603 bytes / 13 files with exact SHA-256 after graceful and abrupt process restarts, 107.607 seconds wall, peak sampled combined app RSS 90,898,432 bytes. Rate-cap and live-adjustment measurements are recorded in the curated QA evidence; they are not physical radio benchmarks. The actual 832-to-860-file reconciliation and independent version checks are detailed in [scale report](../qa/scale/REPORT.md). Short browser resource measurements and interrupted long runs are separately qualified; no uninterrupted 24-minute pass is claimed.


## R11 quiet pending-receipt cadence

Visible browser views poll compact state about every 2.3 seconds when only
terminal, pending, waiting or paused receipts exist. Preparing files,
pairing, any open review/dialog or active/unfamiliar nonterminal transfer
status keeps about 1.25-second polling. Hidden and disconnected behavior
(10/3.5 seconds), explicit refresh, wire format and transfer-engine
scheduling are unchanged. A quiet-to-active remote transition can wait
until the already scheduled next compact read. This reduces routine
held-history local UI traffic, not actual file transfer speed.

The R10 high-history memory guard result is retained as a rejection; the
cause was not established. Short R11 pure/actual browser cadence
regressions test the known polling overhead only. They are not a full
55-minute memory-endurance pass or physical target certification.

The focused matched R10/R11 Chromium comparison used real, separately
paired Linux CLI fixtures, each with 64 independently verified receipts and
one deliberately held, unpublished offer. Across the same 42-second
natural polling window, R10 made 33 compact requests (1,138,496 decoded
response bytes; median interval 1.2556 seconds) and R11 made 18 (620,980
bytes; median 2.3059 seconds). This is a measured 45.5% reduction in this
specific held-pending scenario. R11 returned to about 1.26-second cadence in
the actual review dialog and during a deliberately rate-limited accepted
transfer; the exact payload completed, and terminal history returned to
about 2.31-second cadence. Explicit manual refresh remained prompt.
These numbers are local UI request traffic on disposable synthetic data,
not a physical phone/PC benchmark or proof of memory-leak elimination.


## R12 exact conditional compact snapshots

R11's actual sustained run exceeded the identical sampled summed RSS guard
at 2554.499 seconds (1016.508 MiB); 9/10 batches and all 29 reached checks
passed, but this rejected the resource gate. Original R10 evidence remains
separate. R12 removes unnecessary compact JSON transfer/parse on an exact
unchanged snapshot or an exact unchanged receipt tuple while every other
field, including volatile contact time, remains fresh. The initial whole-
state-only diagnostic had almost no hits in the actual paired idle smoke;
receipt-block acknowledgment addresses that observed limitation. This
never hides mutable fields or authorized checks: the server
still computes a fresh entire compact view and hashes the exact bytes, so
the work may remain server-side and changed data still returns normally.
R12 traffic and endurance are separate measured acceptance results. No
memory-leak fix or real-hardware throughput is inferred from short tests.
