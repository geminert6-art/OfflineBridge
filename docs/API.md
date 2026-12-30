# OfflineBridge protocol and local API (v1, 1.0.0-rc.1)

This is a developer description of the current implementation, not a public Internet API or a promise of wire compatibility with LocalSend, Syncthing or future versions. All requests operate between explicitly paired LAN devices or on the device owner's loopback service. No relay, account, cloud metadata service, or external runtime requests.

## Boundaries

- **LAN HTTPS** listens on a dynamically selected port or an explicitly configured listener. TLS 1.3, client certificate required. Device ID = lowercase SHA-256 of the exact DER leaf certificate. The client pins the expected remote certificate, including self-signed device identities. Every non-pair endpoint checks live trust of the actual presented certificate, not a claimed ID. No redirect, DNS hostname or public-address fallback. Private/local IP only. UDP multicast `239.255.77.77:46573` provides an untrusted name/ID/port hint; it never authenticates a device. If interfaces or multicast are unavailable, use the invitation's explicitly provided local endpoint.
- **Loopback HTTP** binds literal `127.0.0.1`, exact Host, one-use launcher token in `/?open=…` consumed into an HttpOnly per-instance SameSite=Strict cookie. All mutations require exact Origin and session. No CORS, frame embedding or arbitrary external content. The browser UI, Android WebView and explicit native Android fallback use the same local API. Never expose this port/cookie/token through a relay, debug console or public page. Diagnostic CLI `--ready-file` is private and intended for local test harnesses only.
- Strict JSON requests (unknown/duplicate/case-ambiguous fields rejected where applicable, bounded size). Peer errors are short safe messages with HTTP status; they must not expose destination filesystem paths. Authentication and profile cancellation gates bound active requests. See [Security](SECURITY.md) and [Architecture](ARCHITECTURE.md).

## Pairing

Local user creates a fresh invitation: JSON `version:1`, `device:{id,name}`, `address`, high-entropy `token`, `expiresAt`. QR and text represent the same invitation; no server lookup. It expires after two minutes, can be explicitly cancelled, and is consumed once. The joining device pins the receiving device certificate using that invitation before sending the token.

| Route | Meaning |
|---|---|
| POST `/v1/pair` | `{token,name,address}` → `{id,status:"pending"}`. The receiver derives sender identity from TLS, uses socket source IP + announced port, and shows a local approval. |
| POST `/v1/pair/status` | `{id}` → own pending/approved/rejected status only; another certificate cannot inspect it. |
| GET `/v1/ping` | Paired only, returns current certificate ID and application version. Used to validate endpoint changes before saving. |

Local approval stores trust atomically on the receiver. The initiator stores the invitation's pinned identity only after the approved response, if its same pairing attempt is still active. Revocation cancels active incoming/outgoing work for that device; published files and recoverable versions are not erased.

## Offers and transfers

A manifest is a bounded ordered list of `{path,size,sha256}`. Paths are clean slash-relative, no absolute names, dot segments, symlinks/reparse traversal, case aliases, Windows device names, alternate-data streams, private application paths or conflicting file/folder aliases. Limits: 512 files per offer, 64 GiB/file, 128 GiB/offer, 4 MiB max chunk, receiver active and disk-space caps. A zero-byte file requires its correct SHA-256.

| Route | Request/response |
|---|---|
| POST `/v1/offer` | `{clientId,files}` for ordinary transfer. Receiver generates opaque receipt ID and **pending** offer. Local user approves destination first. Stable sender client ID + exact manifest must match on retries. |
| GET `/v1/offer/{id}` | Caller-owned receipt with status, original manifest and durable offsets. Never local destination or collision-derived published names. |
| GET `/v1/offer/{id}?wait=pending` | Compact ID/peer/status **only while pending**; sender must previously have verified full manifest. Any other state returns full receipt. |
| PUT `/v1/offer/{id}/chunk?path=…&offset=…` | Exact bounded Content-Length and bytes; returns acknowledged durable offset. Wrong offset/changed retry bytes/unapproved status fails. |
| POST `/v1/offer/{id}/finish` | `{path}`, full independent hash/size check, no-clobber publication; full receipt. Optional `?ack=1` returns compact verified path/offset/done/status acknowledgment. |
| POST `/v1/offer/{id}/cancel` | Stop future writes of caller's offer; already verified published files are preserved. |

Every offer is scoped to authenticated peer and immutable receipt. A chunk is persistently acknowledged only after safe receiver journaling; the sender resumes at receiver-confirmed offset. Full-file hash verifies before publication. A filename collision preserves both files with a new safe name. Repeated creation ACK loss is idempotent within retained receipt history; old retired receipt records cannot guarantee permanent deduplication, and a new offer still requires approval.

Ordinary ad-hoc staged copies are local and explicitly removable only when no active/resumable job references them. Finished sync copies are cleaned only after verified/durable application or explicit discard. Neither operation deletes original selected files.

## Folder links, lineage and background consent

Both devices independently select a folder and configure the same share name with the same paired peer. Each local profile has an immutable grant ID and stable actual directory identity; an initial manual comparison binds the two grant IDs. Replacing either directory or removing/recreating a same-name link invalidates the old permission. No silent rebinding to a new root. The user must explicitly recreate matching links to reauthorize. Common checkpoints are keyed by both grant IDs, not names. Sync snapshots are bounded (16,384 regular files, 12 MiB wire metadata, path limits) and peer APIs never expose local absolute root paths or private version journals.

| Route | Meaning |
|---|---|
| POST `/v1/sync/compare` | `{name,grantId?,sourceGrantId,files,background?,targetEpoch?,auto?}`. Manual first rendezvous may bind the explicitly configured matching grants; subsequent comparisons verify both grants. Returns exact grant ID and bounded independently scanned snapshot. Reconcile only mutually equal bytes as common history. |
| GET `/v1/sync/manifest?name=…&grantId=…&sourceGrantId=…` | Bound authorized snapshot, only matching current peer and two grants. |
| POST `/v1/sync/background` | `{name,grantId,sourceGrantId}` low-cost permission probe, returns only `grantId,mode,epoch`. Off denies before filename/hash list is sent or disk scanned. A background compare needs exact current epoch; manual user-requested compare remains authorized by an explicit linked folder. |
| POST `/v1/sync/pull` | `{name,grantId,returnGrantId,paths:[{path,size,sha256}],auto?}`. Verify each exact requested regular file against the authorized root and current hash; queue an outbound sync offer. |
| POST `/v1/sync/idle` | Background-enabled, exact grants/epochs only: opaque process-local metadata-change token. No file bytes, individual hashes or names returned. A stable token can only skip a scheduled idle scan until the required full scrub; never authorizes any transfer or checkpoint. |
| POST `/v1/sync/presence` | `{name,grantId,sourceGrantId,path}` → `{grantId,present}`. Exact bound path existence only, no bytes/hashes/absolute paths. Used for the user's separate local recoverable archive action; no remote deletion endpoint. |

For bound comparison, the implementation also sends consistent grant/source/background/consent headers so it can reject or cancel scoped work before reading a large manifest. The header and body must agree. The initial manual compare has no remote grant ID before the receiving side responds. Presence is a fresh observation, not a lock on another device's external applications.

Sync `/v1/offer` extends ordinary manifest:
```json
{
  "clientId": "<stable sender job ID>",
  "profile": "Example share",
  "grantId": "<receiver grant ID>",
  "sourceGrantId": "<sender grant ID>",
  "files": [{"path":"notes/example.txt","size":3,"sha256":"<64 lowercase hex>"}],
  "ancestors": {"notes/example.txt": null}
}
```
An ancestor entry is required for every offered file; JSON null means explicit absence from the sender's common checkpoint, otherwise the exact prior `{path,size,sha256}`. The receiver durably records both sender evidence and its own current common ancestor at **offer admission**. Direct add/replace must agree with the original proof and current verified baseline/root. An old reverse offer after a later convergence is never mislabeled as a fresh replacement. Absent/mismatched proof is treated conservatively as conflict/deletion review. Retries compare a stable digest of original sender ancestry, never reauthorize it by recapturing the receiver's new baseline. Ordinary file offers cannot supply grant/ancestor/automatic fields.

Sync offers are pinned in receiver journal history before being exposed; verified bytes land in private sync staging, not the linked live folder. The local user reviews exact effects and confirms. Default divergent edits keep both, remote/deletion conflicts stay review-only. A separate explicit use-peer/restore-peer choice validates the current bytes and preserves previous versions. A separate local-only archive of an unchanged survivor checks fresh remote absence, local exact bytes and recoverable prior content; never part of ordinary Apply or automatic sync. Per-file commits journal effects; interrupted or partially applied batches report confirmed results and need a new review. Recovery/restoration never silently overwrites a new current file.

### Automatic safe mode

Disabled by default. Modes: **Off**, **Review only**, **Safe automatic**. Both sides must enable background metadata; both must explicitly enable Safe for automatic file sends. Stable certificate ID order chooses one automatic initiator. A safe compare optionally carries `auto:{sourceGrantId,sourceEpoch}`; the responder's authenticated reply includes its mode/epoch, short-lived session ID, allowed send/receive exact path/hash/size sets. Each side computes its own three-way plan and takes the safe intersection. At most 128 files and 512 MiB per direction per bounded session, 15-minute permit, no deletion, no conflict overwrite. Expensive scans are adaptive (desktop minimum 2 min, Android minimum 5 min while engine active, user may request Check now). Background runs only while the application is active/explicitly foreground-enabled.

Automatic offer/pull extends the sync envelope with `auto:{sessionId,sourceEpoch,targetEpoch}`. Sender/receiver match both immutable grant IDs and live consent epochs, exact allowed file tuples and claims. Receives are privately staged with verified hash; before each live-root publish, check active root/permission, current epoch/session expiry, original ancestor proof, exact expected existing bytes and safe action kind. Replaced prior versions are retained. Revocation/mode change fences further work; volatile sessions are **not** restored after process restart. A completed expired receipt can be reviewed manually; incomplete expired auto offers need cancel/fresh manual sync, not blind retry. No automatic deletes, no remote destructive route.

## Local UI routes

- `GET /api/state?view=compact`: efficient polling view with complete IDs/status and aggregate byte/file counts, at most two preview file rows per transfer; fetch exact details before approving. Plain `GET /api/state` remains the full diagnostic view. Authenticated local device state, trusted/nearby hints, paired requests, inbound receipt review state, outbound transfers/history, selected folder links, bounded auto status and explicit capabilities. Internal session permits and ancestry maps are not serialized as UI controls.
- R12 optional exact conditional compact response: include the single header
  `X-OfflineBridge-State-Check: 1`. A 200 carries
  `X-OfflineBridge-State-Tag` (64 lowercase SHA-256 hex digits of exact JSON
  bytes including final LF). A later request can include exactly one
  `X-OfflineBridge-State-Known` with that tag; a freshly computed byte-perfect
  match yields 204 with no body and the same tag. Any malformed/unknown tag
  returns the fresh 200 unless the independently acknowledged receipt block
  applies. The server also returns `X-OfflineBridge-Receipts-Tag`, SHA-256 of
  the exact JSON array tuple `[offers, transfers, history]`. A request
  can supply one `X-OfflineBridge-Receipts-Known`. If the whole snapshot
  changed but the matching receipt tuple did not, the 200 omits only those
  three keys, sends all other fresh metadata, and sets
  `X-OfflineBridge-Receipts-Unchanged: 1`. The full-state tag remains
  the reconstructed exact snapshot digest. A client accepts such a partial
  response only with the matching previously sent and locally retained
  receipt tag, all three keys absent, and a valid full-state tag; reconstruct
  before normal processing, never persist a tag. No tag or caching on non-opted-in/native/full-view
  requests; existing session authentication, host/method checks and no-store
  apply. This is local HTTP only, not peer protocol. Clients keep tags
  transiently with their current in-memory snapshot, omit on force/reconnect,
  and fail closed if a 204 lacks the expected tag. Continue time-driven UI
  effects without decoding an unchanged snapshot.

- `POST /api/stage?name=<relative path>&size=<exact bytes>&group=<batch>`: raw user-selected file body; private journaled staging, returns opaque ID, relative name, size, SHA-256.
- `POST /api/action`: JSON `{action,...}`, origin/session checks. Supported actions:
  - Pairing: createInvite, cancelInvite, pair (invitation object or pasted JSON), approvePair, rejectPair, revoke, updateAddress.
  - Transfer: transferDetails (id + incoming/outgoing direction) returns complete owned manifest and current progress; activitySearch searches all local relative receipt paths; send (peerId + staged IDs), accept/reject (receiver id, destination only on supported Windows), cancel, retry, discardStage, clearFinishedStaging, clearHistory (eligible terminal outgoing metadata only), openInbox (Windows directory only).
  - Folder: addProfile/removeProfile, previewSync/applySync (planId), reviewIncoming, commitIncoming (optional explicit per-original choices + confirmConflict), archiveLocal (profileId, planId, path, confirmArchive:true), discardSyncReceipt (private only), historyPaths (profileId, query, after, limit), listVersions, restoreVersion (no-clobber target), recoverVersion (interrupted missing original), forgetVersion (explicit).
  - Background: setAutoMode (profileId, autoMode off/review/safe; confirmAuto required for Safe after manual binding), checkAuto (current profile, same gates).
  - Settings: deviceName, discovery, receiveRoot, theme, sendLimitKiB (0 unlimited or 64–100000 KiB/s), chooseFolder (native Windows picker), quit (desktop only).
- Errors include a concise `error`; operations that safely completed part of a batch may also include `partial` with truthful applied/skipped/queued/version information. Retry must recompute a review if the plan changed.

Android forces the runtime Inbox and sync mirror to fixed app-owned no-backup roots, never arbitrary user-supplied local API destinations. SAF picker import/export is separate from network authority; no broad storage grant. Windows defaults to user-owned paths and per-user launch metadata; the tray/Open/Quit and single-instance helper are local, authenticated and do not install auto-start.

See source and independent tests for exact structures and limits. This prerelease API is deliberately strict: no silent legacy downgrade or hidden peer permission.
