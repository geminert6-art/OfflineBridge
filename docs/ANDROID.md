# Android: platform behavior and privacy

## Development package identity

R11/R12 share the newer development signer and cannot upgrade a R9/R10
installation in place. R12 increases versionCode over R11; no physical-device
upgrade is certified. Do not uninstall or clear a working R10 just to test a
new revision. Export and verify important data independently before
considering replacement. Use a stable privately retained release key for
maintained builds.

## Local-only

OfflineBridge runs one Go engine in the Android app process. Peer connections
use mutually authenticated TLS 1.3 and pinned certificate fingerprints; the
only cleartext address permitted to the embedded WebView is **127.0.0.1**,
on an ephemeral port. The Go UI server only accepts the loopback session and
same-origin actions. The native Java shell blocks external navigations,
subframes, content/file URL access, mixed content, third-party cookies and
arbitrary web permissions. Its native controls use a WebMessagePort handed only
to our exact local origin, not a global JavaScript interface.

Android may restrict Go's direct interface enumeration. A native adapter reads
the OS's existing Wi-Fi/Ethernet/local-network addresses and plausible tethered
LAN interface addresses for invitation display. It does not scan Wi-Fi
networks, read SSIDs or request location. If an existing local-only Wi-Fi
network is not the Android default, the app may bind its own sockets to it;
it does not override an active VPN or create a new connection. A multicast
lock helps receive peer announcements while the engine is active. Multicast
discovery is a convenience only; access points may isolate clients or block
multicast. Use the verified invitation/manual address fallback in that case.

Target API 36 uses Android's INTERNET permission for local-network sockets.
The manifest does not request broad storage, contacts, location, camera,
remote-control or always-on background permissions. On future target API 37+
the dedicated local-network permission must be implemented before a target bump.

## Storage, pairing and received files

- Choose files using Android's standard ACTION_OPEN_DOCUMENT picker. Files are
  explicitly selected; the app never indexes the entire phone. URI grants,
  scheme and returned document URIs are checked. For QR photo capture the app
  delegates to the installed camera, with one random, scoped private cache
  URI; it needs no camera permission itself. The picture is decoded locally.
- Device identity and peer metadata are kept under noBackupFilesDir with app
  private filesystem modes and backup disabled. The Ed25519 identity envelope
  is AES-256-GCM encrypted using an app-only AndroidKeyStore key, with a fresh
  nonce and authenticated version header. There is no plaintext identity
  fallback. If the KeyStore cannot decrypt the identity, startup fails
  rather than replacing the identity or silently changing peer trust.
  Peer TLS requires the decrypted Ed25519 key in process memory while running.
- Approved incoming peer files are streamed into a private staging area and
  verified before publication in the app's private Inbox. The **Save received
  files** action invokes Android's local folder picker. It copies completed
  regular Inbox files, verifies byte count and SHA-256 by reading the new
  copy back, skips identical existing files, and uses a deterministic suffix
  to keep separate conflicting versions. The original user document is never
  overwritten or deleted. If a copy fails, a newly created incomplete copy
  may remain; the app reports partial results and leaves it for user review
  rather than risking deletion of another application's intervening edit.
  Internal staging names are excluded; legitimate dotfiles stay exportable.
- **Uninstalling or clearing app data** removes app-private copies and the
  device identity; copies explicitly saved to Android shared storage remain.
  Save important files before uninstalling.

## Android folder sync: explicit private mirror

Android's Storage Access Framework does not give an ordinary app arbitrary
filesystem paths. Connect one local folder using ACTION_OPEN_DOCUMENT_TREE
and a retained read/write grant. The supported folder provider is Android's
system local ExternalStorageProvider (internal shared storage, SD/USB where
available); cloud-backed trees are rejected. Android 11+ restricts selecting
storage roots and Downloads root; create/select a subfolder.

The sync profile is confined to this application's **AndroidSync** private
mirror. It never exposes the identity or other app-private state. **Import**
refreshes the mirror by copying local content in bounded streams, using a
private staging file, SHA-256 and safe relative names. A durable atomic baseline
records common external and private-mirror content hashes.

- New content is published with an atomic no-replacement rename from held private directory capabilities.
- Identical content is skipped. An unchanged Android source does not replace
  a newer peer-edited mirror file.
- When only the Android source changes and the private mirror still exactly
  matches the known common hash, the app copies and independently verifies the previous mirror bytes into
  private history, synchronizes the history directory, then atomically replaces
  the **private mirror** filename. It does not replace the external source.
- When both versions changed, no common baseline is known, or safe replacement
  cannot be proven, separately named hash-suffixed copies preserve both.
- Unchanged copies previously generated by **Save mirror** are recognized by
  document identity and independent content hash, avoiding re-import feedback.
  A user edit to such a saved copy is treated as independent content.

Peer sync reads the private mirror through the same Go preview/approval,
transfer, conflict and recovery workflow as desktop. **Save mirror** explicitly
exports verified new/versioned copies to the connected folder; it never
overwrites or deletes the provider's existing canonical documents. **Save
previous mirror versions** exports retained prior private mirror bytes to a
folder you choose. A corrupt baseline cannot authorize private replacement;
safe no-overwrite export still recovers the private copies. No previous files
are automatically pruned.

This is a real local folder import/peer synchronization/export workflow, but
**not direct, continuous, in-place synchronization of arbitrary Android
storage**. Android folder import/export holds an exclusive mirror operation
gate so peer sync cannot mutate the same folder while copies are being
prepared.

Revoke folder permission from the app or Android settings. Imported private
copies remain and the mirror stays associated with its original selected tree;
retargeting to another unrelated folder is blocked in this release so old
peer-authorized contents cannot silently mix with another folder. The LAN
sync profile can be removed separately. After a grant is revoked, external
import/save cannot proceed until the original tree is re-authorized.

## Background and interrupted work

By default the app pauses its Go engine a few seconds after leaving the UI
(unless a system picker/explicit storage operation is in progress).
An explicit **Keep transfers running** action enables a visible Android
`dataSync` foreground service, with a notification permission request only
when needed. Stop mode from Settings or notification. No boot receiver or
sticky service is installed; dismissing the task, force-stop, platform battery
restrictions or data-sync time limits can end background work. The app does not
promise continuous Android background sync, or revive itself after force-stop.
Interrupted peer jobs retain staged data/progress in app-private state; reopen
and retry/resume as indicated by the interface. Android no-Internet and
hotspot routing vary by device; physical cross-platform testing remains
important.

## Primary platform references

- [Android Storage Access Framework](https://developer.android.com/training/data-storage/shared/documents-files)
- [Android WebView native bridge security](https://developer.android.com/privacy-and-security/risks/insecure-webview-native-bridges)
- [Android local-network permission](https://developer.android.com/privacy-and-security/local-network-permission)
- [Android Keystore](https://developer.android.com/privacy-and-security/keystore)
- [Android network state](https://developer.android.com/develop/connectivity/network-ops/reading-network-state)
- [Foreground data-sync services](https://developer.android.com/develop/background-work/services/fgs/service-types#data-sync)


## Native Android workspace and optional full WebView

Android starts in native transfer mode by default without initializing System WebView. Settings offers **Open once** or **Open & remember** for the richer full workspace. Remember is saved only after the trusted page actually uses the authenticated native bridge. A failed renderer marks full mode unhealthy; the next cold launch uses native mode instead of retrying failure. Explicit native mode selection returns to the native workspace and remembers it. Active transfers/private files stay saved when switching; unsubmitted selections may be cleared.

Native mode uses the same one-use authenticated 127.0.0.1 Go service, pinned TLS peers, explicit fingerprint-confirmed pairing, trusted peer management, file selection and separate Send/Accept, progress/cancel/retry, actual SAF Inbox Save, and mirror import/save/history. It includes an offline native QR image/photo reader (ZXing Core 3.5.3 exact pinned Apache-2.0 dependency), strict JSON schema, single bounded immutable compressed snapshot (16 MiB), sampled decoding, canonical displayed fingerprint review and explicit pairing approval. It never opens arbitrary QR URLs. A delegated installed camera is optional; QR image and paste remain available.

Android Share sheet accepts only temporarily granted content documents. A native review prompt appears before any metadata or byte read, then the user chooses a trusted recipient and separately confirms Send. Text-only/URL/ungranted/file-scheme shares are rejected. Review can temporarily open native mode without changing startup preference. Share drafts are held in the current Activity only.

Native linked-folder setup accepts matching exact relative exclusions (one file/subtree per line, no wildcard or absolute path). Local SAF import/save can still copy the full selected tree privately; excluded paths never enter linked network sync. Recreate matching links to change scope. Native mode supports manual/Review/Safe policy, explicit standing consent, actual Check status and reviewed apply. Incoming file offers use sequential pages of 24 files, and separately staged linked updates use 12-file pages, each supporting a complete 512-file receipt. Exact paths, sizes and hashes are reviewed before affirmative final acknowledgement. Reviews are time-bounded (a linked plan expires after ten minutes; reopen if needed). The native linked review defaults to keeping both versions or an unchanged deletion; selecting an allowed original-name replacement/restoration requires a separate affirmative confirmation and a fresh exact receipt/grant check. Previous bytes remain retained. No partial list is accepted. Local-only recovery uses a short-lived grant, paginated local retained paths/version pages, explicit alternate relative target and no-clobber verified restore. Recovery itself does not reconnect or send; if an overlapping Safe link may later include the restored path, the backend requires separate acknowledgement or Safe mode off. Native mode still routes outbound folder comparison previews over 256 entries, local archive/delete review, interrupted-write repair and forgetting version records to full WebView. The supported incoming native review code and JVM checks are not by themselves installed-phone certification; see the exact release QA report.

Full WebView renderer crashed in the API34 software TCG emulator historically even when actual Go JNI and native UI worked; a real physical Android phone's WebView/camera/foreground lifecycle/Wi-Fi remains separate QA. Consult exact artifact tests, not source compilation alone.

### Long-lived Inbox and interrupted storage work

The private Inbox is an accumulation of independently approved receipts, not
one synchronization index. Save received files visits published files in
bounded batches, including distinct case-equivalent names on case-sensitive
storage, then applies the same SAF collision and SHA-256 verification rules.
Select an authorized destination each time. A large save can take time;
cancelled or interrupted saves may leave some already verified copies, which
are checked on retry. A storage provider can still impose its own folder,
quota or throughput limits. No existing provider document is replaced or
deleted by this export. Mirror and retained-history indexing limits remain
separate.

Reviewed native operations use bounded longer local timeouts matched to the
engine's work. If an approved mutation's response is still lost or times
out, inspect Activity/current folder/retained versions before retrying.
Repeated force-stops during SAF imports may leave private preparatory files,
which consume app storage; they will not be automatically deleted when their
redundancy cannot be proven. Do not clear application data as a cleanup step
without first saving important received and mirrored files.
