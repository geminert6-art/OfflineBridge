# OfflineBridge 1.0.0-rc.1

**Pre-release test candidate.** A private line between your Windows computer
and Android phone. No account, cloud relay, subscription or internet needed
for ordinary local-network use.

## Included

- Explicit QR/text invitations, compare complete device fingerprint, both
  devices affirm trust. Direct TLS 1.3 with pinned identities.
- File/folder selection, receiver confirmation, resumable verified chunks,
  SHA-256 final integrity, no silent overwrite, retained receipt and transfers.
- Selective immutable exact-path folder links; both sides negotiate matching
  exclusion scope before indexing. Manual compare/review/apply; no automatic
  deletion. Prior versions preserved, exact alternate recovery after revocation.
- Optional bilateral Safe background reconciliation (only previously authorized,
  bounded changes; conflict/deletion remains manual). Pause/Off and revoke.
- Compact responsive local UI, activity search, exact whitespace path markers,
  native Windows launcher, Android bounded private/file-picker integration.
- Android native default and optional full workspace where System WebView
  works. See Android guide for differences between native/full workspace and
  the explicitly imported/exported private folder mirror.

## Package revision R12

R12 avoids repeat decoding of identical compact browser state. After local
session authorization and normal method/host checks, the opt-in request
receives a fresh compact snapshot with a SHA-256 tag covering the exact JSON
bytes. Subsequent visible requests can receive an empty 204 only if every
byte is identical. A separate SHA-256 acknowledgment of the exact
ordered offers/transfers/history JSON tuple lets a changed snapshot send
all fresh metadata while omitting only already-held identical receipt
arrays. This matters because live contact times may change every poll,
making whole-state equality alone ineffective. No disk cache or server
revision cache; force and
reconnect still read a full compact snapshot, and an unfamiliar or invalid
response cannot suppress a refresh. Time-varying status, expiry, consent
and modal updates remain active; Android native requests and peer transport
are unchanged.

R11's sustained high-history test was independently rejected at 42m34s
(1016.508 MiB sampled summed browser RSS versus the original 1000 MiB
cap). All 29 reached functional checks passed, 9/10 batches, 332 independently
verified files, held offer unpublished, seven automated axe audits clean.
R10 originally failed after 22m52s; neither rejection proves a product leak
or its absence. R12 has its own acceptance measurements; this change does
not itself establish a memory fix, production readiness or native runtime.

## Package revision R11

R11 is a narrow browser efficiency revision of R10. The visible browser
uses its existing quiet 2.3-second cadence when only pending, waiting,
paused or terminal records exist and no active operation or review is open.
Staging, pairing, any open dialog, and unfamiliar/currently active transfer
states use the existing fast 1.25-second cadence. Explicit refreshes,
authorized transfer execution, peer protocol and Android native mode have
not changed. A quiet-to-active remote transition can wait until the next
already scheduled compact read. This is a reduction in routine local UI
polling, not a LAN throughput claim and not proof of a memory-leak fix.

In a real matched 42-second held-pending test with 64 verified receipts
per receiver, R11 reduced compact-state request count and decoded body
traffic by 45.5%. A separate 200-prefilled-receipt fixture verified
192 retained terminal receipts, preservation of all prior files, held-offer
explicit consent, review and active cadence, and all 201 final file hashes.

The R10 long high-history memory guard was actually rejected. Its two
follow-up diagnostic runs were interrupted by the cloud environment and did
not establish a complete resource-gate pass. R11's targeted cadence
verification and exact package/source evidence must be read separately from
R10's broader historical endurance. The physical-device acceptance gate
remains open.

## Package revision R10

R10 retains the same local-first model and explicit authorization boundaries.
It resolves two late review issues: a stale response cannot replace another
incoming folder review, and accumulated private Android Inbox files can be
saved in bounded batches even when independently approved receipt names
fold together on another filesystem. Android's local reviewed actions
receive operation-specific bounded waits and clear uncertain-result guidance.
Authorized expensive peer folder routes now have a bounded response grace
matching the existing work cap, without weakening ordinary peer deadlines,
revocation or admission. A missing private Send preparation is a definite
pre-admission rejection and resets only that missing selection handle; the
user must choose Send again. Ambiguous network failure is never replayed.
The destination SAF provider's own capacity and permissions still apply.
This is a release candidate, not a guarantee of physical-device stability.

## Install

Download the exact matching artifact set and verify its SHA-256 file.
Windows x64 setup and portable binaries are **unsigned**, Android APK is
**development-signed**, not a store-certified release.
The privately built R11 and R12 Android APKs use the same new development
signing identity, distinct from R9/R10. Neither can update R10 in place.
R12 uses a higher version code than R11; actual upgrade on hardware is
not yet verified. Keep a working R10 Android installation, especially if
you use the unchanged native-default UI. Do not uninstall or clear its
data merely to test R11; export and independently verify important files
before considering any replacement. A maintainer using their own stable
signing identity can build future compatible updates.
 Do not disable your
device's security software or installation policy. Build tooling may need
network access; application runtime has no paid API or relay. Peer devices must
be reachable on the same trusted local network; guest/isolated Wi-Fi can block
communication. See README, User guide and platform notes.

## Validation and limitations

The core, source builds, local Linux CLI and actual standalone browser are
tested extensively with disposable synthetic data. Native Windows execution,
physical ARM64 Android, actual router/hotspot throughput and multicast are
separate physical acceptance gates. Android virtual-device native UI and
storage tests on earlier developmental artifacts are distinct from final APK
verification. Full WebView rendering may fail in some virtual environments.
Do not treat this release candidate as your only copy of an important file.

The delivered **release manifest, checksums and independent QA report** identify
the exact packages, actual test scope and known unfinished/blocked cases.
Earlier historical artifact results are explicitly qualified where a cloud
environment reset or usage limit interrupted work. Stable release should
complete the [physical-device acceptance checklist](docs/DEVICE_VALIDATION.md).
