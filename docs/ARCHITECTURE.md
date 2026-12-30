# OfflineBridge · architecture and engineering guide

OfflineBridge has two audiences with very different permissions: the **local user**, who can select paths and approve operations, and a cryptographically **paired peer**, which can request bounded exchanges. No broad filesystem access follows from being paired.

## System boundaries

```text
 Windows launcher / Android native shell          Another paired device
 ┌──────────────────────────────────────┐        ┌───────────────────┐
 │ Embedded responsive HTML/CSS/JS     │        │ Its own local UI   │
 │ local launch token → session cookie │        │ & native shell     │
 └────────────────────┬─────────────────┘        └─────────┬─────────┘
            exact 127.0.0.1 origin                         │
                      ▼                                    ▼
 ┌──────────────────────────────────────┐        ┌───────────────────┐
 │ app orchestrator                    │        │ Same core         │
 │ approval / immutable grants / jobs  ├────────┤ TLS 1.3, mTLS,    │
 │ state / scoped listeners / policies │ LAN    │ certificate pins  │
 ├───────────┬───────────────┬───────────┤ direct └───────────────────┘
 │ identity  │ transfer      │ syncplan  │
 │ key/pins  │ verify/resume │ compare & │
 │ invitation│ publish      │ versions  │   Discovery is only a hint.
 └───────────┴───────────────┴─────┬─────┘   No account, cloud or relay.
                                file roots
     Windows approved folder ←────┴────→ Android app-private mirror
                                     explicit native SAF import/export
```

The UI is not a peer API. The local HTTP server binds to an ephemeral IPv4 loopback port; the separate TLS listener serves peer traffic. Browser assets, QR libraries and icons are bundled with the Go executable/Android library; application use does not fetch a CDN or hosted API. Direct LAN traffic is different from cloud storage even when the local Wi-Fi router has internet connectivity.

Implementation is shared **Go**, rather than the initially considered Flutter/Rust/SQLite stack. Standard-library TLS, filesystem and networking primitives and cross-compilation keep the Windows binary self-contained and minimize dependency/bridge surface. The persistent stores are bounded local JSON/journals and filesystem objects, not SQLite. The interface is native-launcher-hosted web UI: Edge app mode/default browser on Windows, hardened WebView and Java/native storage adapter on Android. The Android Go binding keeps the same transfer and reconciliation logic rather than implementing another protocol. Native transfer mode opens by default in current source; full System WebView is optional and remembered only after the trusted bridge succeeds. Earlier installed native builds exercised ordinary peer file exchange, actual SAF export and linked-folder engine behavior; do not use that evidence to certify the recovered/final APK or full WebView.

## Code navigation

| Layer | Where to start | Contract |
| --- | --- | --- |
| Identity & trust | `internal/identity/store.go`, `secret_*.go` | Stable Ed25519 self-signed certificate, full SHA-256 DER ID, invitations, pinning and per-user key protection. |
| Application orchestration | `internal/app/app.go`, `state.go`, `peer.go` | Separate listeners, local session, trust gate, peer requests, private persisted state, lifecycle. |
| Transfer & staging | `internal/transfer`, `internal/app/send.go`, `send_staging.go`, `send_pacing.go` | Validate bounded manifests; compact acknowledgements, private source staging, chunk flush+journal and restart, full hash and no-clobber publish. |
| Sync reconciliation | `internal/syncplan`, `internal/app/sync*.go`, `localcontrols.go` | Complete snapshots, common baseline, immutable root and peer grants, content preconditions, retained versions and receipts. |
| Automatic policy | `internal/app/autoauth.go`, `scheduler.go`, `web/assets/syncPolicy.mjs` | Bilateral bounded permission sessions and scheduler; opt-in, no conflict or delete automation. |
| LAN discovery | `internal/app/discovery.go` | IPv4 multicast presence hints, authenticated ping of known peers; manual endpoint fallback. |
| Shared UI | `web/embed.go`, `web/assets/app.mjs`, `api.mjs`, `ui.mjs`, `files.mjs`, `style.css` | Local session actions; single-file proof and review-first workflow; desktop/touch layout, keyboard and accessibility semantics. No raw peer files are rendered as executable documents. |
| Windows | `cmd/offlinebridge`, `platform/windows` | Per-user application/installer, loopback window, native folder picker, tray/reopen/quit, protected local state. |
| Android | `mobile/mobile.go`, `platform/android/app`, `web/assets/android.mjs` | Go binding, app-owned Inbox/private mirror, encrypted identity envelope via Android Keystore, native SAF/QR/background controls through scoped WebMessagePort. |
| Build & verification | `tools/`, `qa/independent/` | Locked toolchains, release packages, hashes, independently reproducible tests. |

## Two distinct sessions

### Local operator

The native launcher issues a random one-use loopback launch URL. At the listener, exact Host validation precedes acceptance of the launch token; a valid token is consumed and redirects to the session root with an HttpOnly SameSite=Strict cookie. Subsequent local UI/API requests require the cookie; mutations also require the exact local Origin. No web page on a different origin is granted CORS access. CSP, deny framing, no-referrer and limited camera permission contain the UI. Android restricts its WebView to this local origin; native privileges are not exposed as global unrestricted JS calls.

The launch URL expires in five minutes; the session is memory-resident, bounded and expires within seven days, or earlier when the service stops/clears sessions. It is **not** a peer pairing credential. Keep desktop readiness records out of source, logs and issue reports.

The UI reads `GET /api/state`, posts named operations to `POST /api/action`, and stages explicitly selected bytes through `POST /api/stage`. This is an internal, versioned application interface, not an externally supported HTTP remote-control service. The local service is the source of truth: buttons and JavaScript checks cannot authorize a filesystem or peer action on their own.

### Peer identity and authorization

Each installation creates a local certificate and derives identity from its full certificate SHA-256, not hostname or IP. A manually shared versioned invitation specifies the expected server pin, one-use token, endpoint and expiration. During a TLS 1.3 handshake both devices prove key possession. The receiving server admits untrusted keys only to the narrow pairing/request-status endpoints; the invitation is permission to ask, not to send files.

Approving that incoming request binds trust to the actual handshake certificate. Peer operations thereafter recheck current trust and the peer/session ID. Revocation drains relevant requests and cancels scoped jobs before allowing new effects. It cannot undo bytes already locally delivered.

Discovery presence datagrams advertise a declared identity/name/listening port on the local IPv4 multicast group. The application does not infer identity from that datagram, do a network-wide port scan, route files through it or make received hints into trust. A known peer's saved endpoint is usable only when the TLS fingerprint still matches. No unverified certificate override or plaintext fallback is permitted. See [security model](SECURITY.md) for threat boundaries and OS-secret storage.

## Transfer: durable state, explicit acceptance

```text
 selected bytes → private outgoing stage, SHA-256
 sender job ID → TLS offer (manifest only) → receiver job ID
              → pending → LOCAL accept + pinned destination → approved
 repeated chunks → flush bytes + durable offset journal → acknowledge offset
              → verify complete file size + SHA-256 → no-clobber publish
               ↳ disconnect/restart: poll and resume receiver's committed offset
               ↳ cancellation/revocation: deny new effects; keep verified files
```

The source is frozen in private staging; remote filenames are relative manifest data, never arbitrary filesystem paths. A sender client-job ID scoped to its authenticated certificate allows exact offer retries; reusing that ID for a different manifest or grant is rejected. The receiving service allocates its own opaque transfer ID and only the authenticated initiating peer can inspect/cancel/write that job. Local users approve or reject and select a receive root.

Chunk length and offset are bounded; acknowledge only after durability. Retried offsets cannot overwrite already committed data with conflicting bytes. Each file is independently verified before publication using rooted filesystem operations with no replacement of existing final names. A batch is not a single transaction: some files may complete before another fails. Zero-byte and Unicode files are valid; ambiguous names, path traversal, symlink/reparse escape and file/directory aliases are rejected. See [TRANSFER.md](TRANSFER.md) for limits and crash recovery.

## Folder sync: grant, preview, transport, commit

The link name is a human rendezvous label. The actual grant is an immutable local ID bound to the peer certificate, selected root's filesystem identity and matched remote grant. Removing, replacing or recreating a link must not transfer permissions to a new directory or allow stale work. Explicit permission to compare a link includes revealing that authorized folder's relative filenames, sizes and hashes.

1. `syncplan.Scan` / `ScanContext` create complete snapshots of stable regular-file bytes under the granted root; failures never masquerade as empty scans.
2. `Plan(base, local, remote)` performs deterministic three-way reconciliation from a per-grant common baseline. The authenticated compare protocol returns the remote immutable grant; baselines advance on independently confirmed equal content only.
3. A short-lived preview retains the fingerprints of the exact three snapshots, grants and plan. Applying the preview re-scans and selects changed content for bounded offers or a pull. Common checkpoints are keyed by both grant IDs. Every file in an assembled sender job carries a captured per-path ancestor (allowing explicit null to prove absence, not an omitted field); the receiver independently captures its current ancestor before admitting the immutable offer. Revalidate the sender/receiver ancestor pair against the live common checkpoint before a primary write. A stale queued offer may be preserved as a separate conflict copy, but cannot silently roll back a newer common file. Unchanged files cost no file payload, though manifests/hashing still have cost.
4. Transport acceptance does **not** modify the final linked folder. Incoming hash-verified sync files are privately staged, then produce a second preview of actual writes, skips, replacements or keep-both conflict paths.
5. Revalidate the selected root, that two-grant common ancestry, and expected prior content at commit. A manual explicit **Use peer version** override replaces a divergent primary only with a fresh exact-old-content precondition and retained previous bytes; an explicit restoration of a deleted primary creates an absent name only. Neither override may be chosen automatically. Write a staged, synced file, preserve independent previous content and a scoped transaction intent, and publish with no clobber. If an unrelated writer changes the destination, stop instead of silently replacing it.
6. Persist per-offer/per-file intents and receipts so replay/recovery cannot reapply an old update on a new grant. Pin completed unreviewed sync receipts against ordinary bounded history eviction and reconcile pins on startup. Only after recorded completion or explicit local discard release the pin and clean up the named private incoming stage; do not touch linked live files or versions. Sender cleanup removes eligible finished private stage objects, never source files or drafts/resumable job bytes. Recover interrupted transactions explicitly from version history; restore to a newly selected filename. Deletions never become automatic writes or removals; unresolved differences remain reviewable.

Version history is stored locally next to the protected files under reserved private names, not synchronized across devices. Files that cannot be scanned safely fail the whole operation. Metadata, hashes, local timestamps, receipt records and versions are confidential local state even when not encrypted at rest. See [SYNC.md](SYNC.md) for the planner truth table, budgets and recovery algorithm.

### Selective scope, local recovery and typed budgets

An immutable grant includes its normalized exact-relative-path exclusion policy. A digest-only authenticated preflight must match both identities, grant IDs and policy digests before a manual compare or background check scans either tree. Prune excluded branches before stat/open and refuse incoming excluded paths, source aliases, excluded generated conflict destinations and conflicting policy; no partial truncated manifest can be interpreted as deletion. Preserve significant leading whitespace in names and path-rule entries; do not trim a selected valid host folder path. Reject unportable trailing dot/space in a relative name and arbitrary wildcard/absolute rules. To change scope, create new matching grants, never reinterpret a previously accepted receipt under the new policy. A path rule is not a content classifier.

Enforce bounded scans (16,384 files, 65,536 entries, depth 32, 240 UTF-8 bytes/component, 1,024/path, 4 MiB path metadata, 64 GiB/file, 16 TiB/tree) as typed failure with local remediation, not a partial snapshot. Offer limits are separate (512 ordinary files/128 GiB total); the local UI loads authenticated complete details for consent, keeping state polls, activity and staged inventories compact/paginated. Preserve exact current state and full review evidence before any approve action. Android native review uses sequential bounded pages for up to a complete 512-file incoming offer or staged linked receipt and fresh exact consent; original-name conflict choices require separate confirmation. Outbound folder comparison previews over 256 entries, archive review and advanced repair/forget require full mode. No automatic truncation.

Archival of an unchanged local survivor whose matching peer removed a file is a distinct local path-specific confirmation, not a normal Apply, remote command or automatic operation. Verify fresh absence, ancestry and current bytes, preserve a recovery version, and archive only the reviewed survivor. An independent local edit remains a conflict. Retained replacement/archival history stays local and excluded from network manifests.

Local-only version recovery is a fresh process-scoped rooted capability with a 15-minute expiry, independently useful after removing/revoking a peer. It lists/reads only validated retained records and restores verified bytes under a different unused relative path. It creates no network grant, uses no peer or remote manifest, and never overwrites the existing file. If an active Safe policy overlaps the destination, require a separate affirmative acknowledgement (or withdrawal of that policy); a later comparison could include the restored new file. Revalidated scope guards live effects even if a new overlapping link appears later. Private recovery is not a bypass for a stale grant or permission denied by a peer.

### Automatic policy (post-R3 integration; platform acceptance pending)

Manual review remains the baseline. The per-link policy exposes off/manual, review-only comparisons, and safe automatic reconciliation. Authorization must narrow to the two current immutable link grants and policy epochs, not a sender-controlled Boolean:

- Both matching profiles must first be manually bound and both permit background comparisons before either side scans or sends a manifest. The authenticated preflight carries only existing link label and both opaque grant IDs; Off rejects without reading/hashing the folder or listing any names, counts or contents. Both ends must additionally and affirmatively opt in to Safe before payloads can move. The actual compare rechecks the current consent epoch. Compare manifests over authenticated transport. Independently select matching send/receive tuples, each including path, content hash/size and expected destination condition.
- Bounded, expiring compare sessions (15 minutes in the integrated authorization source; 128 files and 512 MiB candidate payload per direction) restrict subsequent automatic offers and pulls. Offers are bound to actual peer/grant IDs, epochs, session and job IDs. Stale permission is not a reason to retry without consent.
- Safe mode is intended to allow only additions and unchanged-baseline one-sided replacements with retained versions. Conflicts, deletions, stale roots, changed preconditions and other nonmatching/over-limit cases require review.
- Disabling/removing/replacing a link voids its future autocommit permission. A sender's request cannot promote a manual/notification-only profile. Android external folder import/export remains an explicit SAF step even under the safe policy.

The foreground scheduler checks roughly every two minutes on desktop, five on Android (adaptive slower scans), at most two comparisons globally and one per peer. Quiet full comparisons can permit bounded local metadata and opaque peer-hint checks; the actual last full verification remains visible and a full scrub becomes due in 15 minutes desktop/30 Android, or Check now. A hint grants no content authority; a deterministic initiator prevents mutual Safe scheduling races. Pending receipts/jobs suppress automatic replacement of human decisions. Incomplete/expired auto jobs cannot be retried as manual authorization: cancel, preview afresh. Old auto sessions disappear on restart. A completed private receipt may still be manually reviewed and applied, with fresh checks. Turning policy Off invalidates epochs and cancels unsettled work.

The R3 manual gate preceded later background work. Later cloud test logs record a passing eight-test Background suite including no-manifest-on-Off and timer-only actual propagation (13.89 s observed in one loopback run), plus sender exact-ancestry/retry/restart checks. The browser policy run reports 13 checks PASS, including mutual Safe additions, replacement retention, review-only/no payload, conflicts/deletions untouched and withdrawal. These are different developer builds, not a final unified binary/package verdict. Final reports must distinguish tested outcomes, unresolved failure cases and still-unverified physical devices. Do not roll a missing runtime capability into a working UI claim.

## Persistent versus volatile state

| Persistent, private to one installation | Memory-resident / scoped lifetime |
| --- | --- |
| Certificate/key envelope and durable trust record | Invitation secret hash, pending request, actual TLS connection |
| Application state.json settings, saved addresses, outgoing stage records/jobs, profiles, grant IDs, policy epochs, offer-idempotency keys, sync receipts | Local launch/session tokens; discovered peer hints and recent reachability; preview tokens and active work contexts |
| Receiver transfer journals and verified publication intents, stage directories and receipts | Bounded chunk buffers, outstanding request cancellation and active coordination locks |
| Common checkpoint per exact pair of immutable local/remote grants; per-offer captured sender and receiver ancestors (including explicit absence); recovery versions and per-file transaction artifacts; Android mirror + OS-held tree grant | Scan contents and authorization sessions for a current compare |

One running service owns a state directory. Do not share it between devices or rename it as a troubleshooting step. It contains sensitive paths, hashes, pairing records and possibly staged file bytes. Windows protects the private state directory under its current user and encrypts identity secrets with DPAPI; Android stores state in app-private no-backup storage and wraps the signing key with Android Keystore-backed AES-GCM. Linux relies on owner-only permissions for local QA. These identity controls do not encrypt ordinary document bytes on disk. Do not ship runtime state, keys, readiness records or unredacted system traces in a release archive.

## Native boundaries

Windows selects a real folder using the local shell picker, uses the user's OS filesystem authority, and checks directory identity across operations. The app process can continue after the app-mode window closes; explicit Quit, tray Quit or OS shutdown ends work. Ordinary launch is not an elevated service. Native reparse-point handling, DPAPI, OS tray and exact Windows filesystem publication behavior require actual platform tests.

Android chooses document URIs, not guessed filesystem paths. The wrapper provisions native key protection before starting Go, passes only app-chosen state/Inbox/mirror roots, and exposes a limited native bridge to the local UI origin. The private mirror is an explicit import/export boundary, not a transparently synchronized live SAF tree. Native import/export serializes against mirror mutation and verifies new copies. A visible user-authorized foreground transfer notification is separate from automatic policy consent. Android's lifecycle, OEM battery controls, force-stop, permission revocation, document providers and no-WAN routing are not inferred from desktop browser emulation.

## Research & differentiation

These design references informed independent implementation choices; this project does not claim interoperability with their wire protocols.

| Reference | Useful lesson | OfflineBridge decision |
| --- | --- | --- |
| [LocalSend protocol](https://github.com/localsend/protocol) | Discovery alone is unreliable; separate offer/approval from payload. | Manual/QR address fallback and distinct receiver consent. |
| [Syncthing synchronization](https://docs.syncthing.net/users/syncing.html), [versioning](https://docs.syncthing.net/users/versioning.html) | Index known file versions, verify content, stage writes and preserve concurrent changes. | Show a common-baseline preview and retained recovery versions; do not implement rolling-block delta or a multi-device mesh scheduler in this release. |
| [KDE Connect](https://kdeconnect.kde.org/) | A durable device relationship makes recurring cross-device work useful. | Trusted devices, identity details and revocation; focus on files rather than remote commands or phone notification mirroring. |
| [Google Quick Share](https://support.google.com/android/answer/13801258?hl=en) | Receiver decisions and destination transparency reduce surprises. | Single workspace for ad-hoc exchange and explicitly scoped folder comparison without an account. |

Do not claim nobody else offers any of these features. The project's proposed value is the combination of clear, reversible folder workflows and ad-hoc transfer, in an original open-source app with a Windows and Android focus.

## Evidence and contributor checklist

Round 3 independent QC ran actual separate app processes and local TLS, not a mocked HTTP server. It reported 104/104 black-box checks, 22/22 browser checks, ten automated axe scans with zero reported violations, and verified a 256 MiB+7 byte transfer after an abrupt receiver process interruption (hash exact). These are evidence for the shared core on the cloud's Linux filesystem. They are not physical Wi-Fi benchmarks, real Android touch/TalkBack runs, native Windows power-loss tests or a formal security audit.

Before accepting a change to any permission or file-publishing path, exercise a real scoped operation plus denial/revocation, interrupted restart and wrong-root cases. Keep developer fixtures disposable and synthetic. The historical independent [R4 gate](../qa/independent/R4-REPORT.md) re-executed R3 baseline checks (104/104), reported 78/78 distinct advanced black-box passes and 42/42 production browser passes with 16 actual-screen automated axe audits and no reported violations. Its 268,435,463-byte transfer recovered from a killed receiver at 8,388,608 committed bytes and independently matched SHA-256. Both automatic consent/ancestry denial and the preservation of a partial manual application were independently tested. R4 still held the Windows+Android production gate: its full-target scores were 7/7/7/7/6, with native Windows and Android material safety/runtime evidence and final packaging unaccepted. Use the most recent final report rather than promoting a superseded checkpoint to a release claim.

Later real browser checks record 19 general workflow/accessibility checks PASS; 17 resilience checks PASS including 14,680,076 exact bytes and restart at a 4,194,304-byte durable offset; 13 policy checks PASS. The updated conflict-review browser run reports 13 checks PASS including explicit primary resolution, deletion restoration, late-edit refusal and forgetting a settled private version. Test each actual final build, not a collage of passing checkpoints.

Run the repository's package, race, vet and two-process acceptance tests using [BUILD.md](../tools/BUILD.md) plus the [R4 report](../qa/independent/R4-REPORT.md). The detailed protocol is in [API.md](API.md); its route list is not a substitute for the current typed wire structures and authorization in `internal/app`. Before changing a peer route, update its test and documentation together, preserve explicit receiver authorization, and reject unsupported protocol versions.
