# OfflineBridge · first device, first file

**A private line between your devices.** OfflineBridge transfers files over a local Wi-Fi network or personal hotspot, with no cloud account or internet connection. Use it for a one-time file exchange or to compare and reconcile a deliberately selected folder.

> This is a release candidate. Start with copies of non-critical files. Consult the release notes and independent quality reports for the platforms and features actually tested. Do not use a synchronization tool as your only backup.

## 1. Install safely

| Windows x64 | Android (API 26+, arm64 or x86-64) |
| --- | --- |
| Download the setup executable or portable executable for this release. | Download the APK for this release. |
| Compare the SHA-256 digest to its entry in the release's SHA256SUMS.txt. In PowerShell: `Get-FileHash -Algorithm SHA256 -LiteralPath '.\OfflineBridge-1.0.0-rc.1-r12-windows-x64-setup.exe'`. Use the actual downloaded filename. | Verify the APK digest using your PC or a trusted local checksum utility. A test-signed APK cannot be upgraded by an APK signed with a different key. |
| The installer is per-user and does not need administrator privileges; choose OfflineBridge from Start. Portable mode uses the same application and still stores private state in your Windows profile. | Open the APK from Files. Android may ask you to permit installation from that source. Grant it only to install this verified build, then remove that special permission if no longer needed. Open OfflineBridge. |

### Android: native mode and optional full workspace

The release source opens **Native transfer mode (Lite)** by default on a cold launch. It uses the same encrypted Go peer engine and saved identity; no second APK or new pairing is needed. Full workspace uses Android System WebView and is optional.

Choose **Settings → Open full workspace → Open once** to try it without changing startup preference. **Open & remember** saves full mode only after the trusted page successfully uses its local bridge. If it stays loading or fails, choose **Use native transfer mode**; failed full mode is not remembered as healthy. Unsubmitted selections may be cleared when switching; active transfer jobs and private files remain saved.

Lite supports reviewed QR image/text invitations, pairing, ordinary send/receive, system document selection, private Inbox export, manual folder comparison, paginated complete incoming file and linked-update review (up to 512 files), explicit nondefault conflict selection with separate acknowledgement, background policy and separate-name local recovery. Scroll each complete review page before advancing; no action is taken until the final affirmative review, and original-name changes require a separate acknowledgement. For outbound folder comparisons over 256 entries, local archive, interrupted-write repair or forgetting versions, use the full workspace. No partial or truncated review is silently accepted. If WebView does not render, stay with supported native operations rather than forcing an advanced action. See the exact candidate report for installed UI coverage.

The release candidate Windows executable is not Authenticode-signed. A checksum identifies the expected artifact; it does not independently certify its creator. If you cannot verify the package's origin, do not run it. Do not disable SmartScreen, antivirus or firewall protection. Source and build instructions are provided so you can produce your own trusted build.

## 2. Connect, without internet

1. Connect your PC and phone to the **same** trusted home Wi-Fi. Alternatively, enable your phone's hotspot and join it from your PC.
2. Open OfflineBridge on both devices. If Windows Firewall offers access, allow it only on a trusted private network.
3. A hotspot with no mobile data, or a router with no WAN, is sufficient when it permits direct local connections. Do not forward ports on your router.

Nearby names are discovery hints, not verified identities. To control your visibility, turn off discovery in **Preferences**. You can still pair using an invitation's local IP and port.

## 3. Pair the PC and phone once

**Invite:** On the first device open **Transfer desk → Pair a device** (Lite: **Devices → Create one-time invitation**). Choose an address reachable by the other device. The invitation is one-use and expires after about two minutes.

**Review before connecting:** On the other device choose **Use an invitation**. Paste the entire invitation, use **Read QR image…** (full: **Read a QR image…**), or **Take QR photo…** where a camera is available. The image is decoded locally; unrelated web links are rejected. Choose **Review invitation**, inspect the inviting name, LAN address, expiry and **full certificate fingerprint**. There is no short PIN and no pairing request while reading/inspecting the invitation. Compare every fingerprint character with the intended inviter's own identity display (Lite: **Show my fingerprint**, full: own device details). Affirm that it matches, then choose **Request pairing**.

**Approve on the inviter:** Compare the incoming request's fingerprint against the requesting device. Lite: **Devices → Review fingerprint → I checked the exact fingerprint → Trust**. Decline unexpected or mismatched requests. Both devices now appear trusted.

- Do not post live QR images, invitation text or local app launch URLs. Names alone are not identities.
- Withdraw trust in device details via **Remove trust…** (Lite: **Manage trusted device → Revoke trust**). It denies future authorized exchanges on your side; cannot recall received copies.
- If the peer's LAN address changes, choose **Update a known address** or the Lite trusted-device address verification. Enter the actual peer's new local IP and port. Trust still requires the saved certificate pin. Do not reset identity just because its IP changed.

## 4. Send a first file

1. Full workspace: **Transfer desk → Browse files** or drop the intended files/folder. Lite: **Send → Choose documents…** and select the intended files in Android's system picker.
2. Choose a trusted recipient and **Send offer** (Lite: **Send selected files**, then confirm Send). A temporary Android Share sheet document grant is also an explicit choice: review the share first, separately choose the recipient and confirm Send. Preparing files is not delivery.
3. Receiver: review sender, all filenames/sizes and destination (Lite: **Inbox → Review incoming files**), accept or decline. Windows can choose its receive folder; Android accepts into its private Inbox.
4. Check Activity → **Completed**. A SHA-256-verified file is published without replacing existing content. Names, including valid leading spaces, are kept exactly. Separate alternate names preserve collisions. No received file auto-opens or executes.
5. **Android:** explicitly export to normal shared storage. Lite: **Inbox → Save received files → Save to local folder…**. Full UI: **Activity → Save to folder…**. Select a local folder and approve the system picker grant.

### Android export is a separate copy

A verified file inside the private Inbox is not automatically in Android Files. Repeated exports skip identical destinations as **already current**. If a destination differs, the original provider document is left unchanged and the received bytes are saved under a separate conflict/version name. New copies are re-read and SHA-256/size checked; failed provider writes are reported, and may leave an incomplete newly created object that needs local inspection. Never delete an original to force an export.

### Interrupted transfers

Keep both apps available, reconnect to the LAN, and reopen OfflineBridge if either process stopped. Manually approved interrupted jobs can continue from the last durable receiver-confirmed byte offset; use the outgoing Activity item's **Retry** when offered. After an application restart, a paused manual sender needs Retry. Old automatic permission is not a manual retry permission (see the policy section below). If the peer obtained another IP/port, update its known address first. A cancelled, rejected, revoked or expired/invalid job may require a new offer, not a retry.

**Cancel transfer…** stops that job and cleans its incomplete private staging when safe; verified files already delivered remain. If a receiver's selected folder was moved or replaced meanwhile, restore the original location or make a fresh offer into the intended folder. Never reset the device identity as ordinary transfer troubleshooting.

Use **Preferences** (Lite: **Settings**) for appearance, discovery and outgoing bandwidth; Windows additionally configures its default receive folder. A single offer permits up to 512 ordinary files, 64 GiB per file/128 GiB total, subject to available space/platform budgets. Lite requires the full workspace for a complete incoming review over 256 entries; divide a large selection if that interface is unavailable. Large sends require temporary disk space on the sender and receiver. Do not remove app-owned temporary files while a job is active.

## 5. Link a folder: review, transfer, review again

A folder link grants **one trusted peer** access to the relative filenames, SHA-256 hashes, sizes and reviewed file content of that selected folder. It is not a whole-device file browser. Begin with a small dedicated folder, not your Documents root or system folder.

### Set up the two matching links

- On Windows create a test folder such as `Documents\Bridge demo`. Put a file named `welcome.txt` in it.
- On Android create a local subfolder (e.g. `Documents/Bridge demo`) in Files. Full workspace: **Folder links → Phone folder access → Choose Android folder… → Import folder…**. Lite: **Folder links** (or Settings → Folder links) → **Choose / re-authorize folder… → Refresh private mirror**. Approve only your dedicated local tree. Its private mirror is the peer share, not the entire phone.
- On both devices choose **Folder links → New link** (Lite: **Create folder link**). Enter exactly the same share name, select the trusted peer and explicitly approve that folder. Windows chooses its local folder; Android uses the private mirror.

#### Selective scope

Enter any exclusions in both link forms: one exact relative file or subtree prefix per line, e.g. `.git`, `node_modules`, `private/.env`. Do not indent or add arbitrary spaces. Significant leading spaces in a valid name are preserved; trailing spaces/dots invalid on portable paths are rejected. No wildcards, absolute or drive paths. The normalized policy is matched without case distinctions; duplicate or redundant descendants can normalize to the same result. Both peers must have equivalent rules before either folder is indexed/manifested. The full UI **Scope** shows canonical excluded paths.

Excluded paths cannot participate in the linked peer's file lists, hashes, network transfers, conflict/apply or archive/deletion actions. Rules are immutable for that grant. To change rules, remove and recreate the matching links on both devices; the old documents remain. Exclusion is a path rule, not a content classifier. The same secret under a different included name can still be shared. Android's explicit local mirror import/save can copy the full selected provider tree privately; network exclusions are not local deletion or export filters.

#### Bounded folder indexes and typed limits

One link indexes at most 16,384 regular files and 65,536 enumerated entries, with depth 32, up to 64 GiB per file, a 16 TiB total tree budget and a 4 MiB total path metadata budget. Portable relative paths are limited to 1,024 UTF-8 bytes with at most 240 per component; additional request/payload budgets apply. Remote folder hashing and reverse-offer preparation have a bounded two-minute work budget per authorized request; very large or slow folders may require matching exclusions or smaller dedicated links even below the file-count/size limits. If a peer response times out, check existing transfers in Activity before reviewing again. Ordinary selected-file offers do not use this folder-indexing budget. If the UI reports an actual **index limit** with a scope-review action, no partial listing or false deletion preview is usable. Narrow the requested folder or use matching exact exclusions on both devices (new grants); then preview again. Do not increase permissions, drop a scan error or blindly retry a partial state.

### Exchange updates

1. Click **Preview** (Lite: **Preview changes**) on either matching link. Inspect the relative paths and actions. Nothing has been written to a linked folder at this stage.
2. **Apply preview** approves the transfer plan. Accept the corresponding sync offer on its receiver; these received bytes remain private until reviewed.
3. On the receiver, find the staged update under **Folder links** and press **Review update**. Lite supports the complete bounded default review; for >256 entries or explicit nondefault choices use the full workspace. Review replacements and conflict-copy names. Click **Apply received update** (or **Mark reviewed** for an identical set).
4. On Android, use **Phone folder access → Save to phone folder…** (Lite: **Save verified mirror copies**) to export new or differing mirror files through the local folder grant.
5. Preview again to confirm matching data, including any still-unresolved divergent originals. Repeat import before preview when the external phone folder has changed.

The initial manual preview binds the exact two directory grants, not just their share names. If either link is removed or recreated, remove and recreate the matching link at the other end and manually preview again. An older queued revision is checked against the common version recorded for that file at both ends; even identical link names cannot authorize an old baseline or roll back a newer primary.

### Understand a folder preview

| When you see | What OfflineBridge does |
| --- | --- |
| A new or one-sided changed file | Offers the whole changed file. Identical files send zero payload. This is file-level incremental sync, not binary-delta transfer. |
| Both sides now equal | No file payload needed. |
| Same path edited independently on both devices | Keeps separate versions; inspect the proposed conflict names. It does not merge document contents. In the incoming review, **Keep both versions** is the default; there is also an explicit **Use peer version** choice for a divergent original. Confirm the exact original path and review its current content; the local old bytes are retained as a version. If the original was deleted, keep the deletion by default and preserve the peer edit separately, or explicitly choose **Restore peer copy at the original name** only while that path remains absent. |
| Deleted on one side | Shows a review-only deletion or delete/edit conflict. It does not propagate deletion. A rename may show as addition plus deletion review. In the full UI, an eligible unchanged local survivor may instead be **Archive local copy…** after a separate one-path confirmation. Prior bytes become a recoverable local version. A delete/edit conflict cannot be archived by this action, and automatic sync never archives. |
| Another program edited the folder since preview | Stops a stale operation; refresh the preview instead of forcing an overwrite. |
| Case clash, unsafe name/link, missing folder, or read error | Stops rather than treating unavailable files as deleted. Fix the local name or permissions and preview again. |

### Recover an earlier copy

On the modified device in the full workspace, select the folder link's **Versions**. Enter the original path relative to the root, such as `notes/week-one.md`, then inspect its available versions. **Restore** an earlier version to a new filename so the current file is preserved. If an abrupt stop left a replacement interrupted, use the history's **Repair** action for that interrupted transaction and inspect the result. Do not manually delete hidden `.offlinebridge-` recovery objects to fix a missing file. Explicitly forgetting a settled recovery record frees its retained bytes but cannot undo that forget.

Version history stores content displaced by reviewed sync updates, not every local edit. Completed, unreviewed folder receipts are retained until reviewed/applied or intentionally discarded. **Discard receipt** removes its private downloaded copies and makes that old update unavailable; it does not remove live or applied documents or retained replacement versions. In Preferences, clearing finished temporary copies removes only eligible, app-owned staging. Drafts, paused/resumable jobs and source or received files remain. In Activity, clearing finished outgoing history does not erase incoming records or files. **After unlink or revocation:** choose **Recover versions from a folder** in Folder links/Preferences, explicitly reselect the original folder, then browse/search retained paths. In Lite choose **Folder links → Recover a retained version…** or **Settings → Local-only version recovery** for the fixed private mirror. This is a 15-minute process-local grant, not a peer authorization. Restore to a different unused relative filename, checked under the original rooted selection. Expired or replaced folder grants need reselection. If an active Safe link overlaps the destination, the app requires explicit acknowledgement of possible later automatic sharing (or turn the policy Off first). Recovery itself makes no peer request and sends nothing. Full workspace is required for record repair/forgetting and archive.

Local history is not replicated to all your devices and is not a substitute for an independent backup. Check free disk space before very large reconciliations; old-content recovery needs extra space.

### Android: why import and save are separate

Android grants selected document/folder access through its Storage Access Framework. OfflineBridge cannot transparently synchronize all external storage like a desktop daemon.

- One external local-provider tree is associated with this app's private mirror. Retargeting to an unrelated tree is blocked to prevent accidental sharing of contents imported from the old tree. Choose dedicated input on the first run.
- Import makes verified private copies. Equal files skip; unchanged external content does not replace a newer peer edit. If only the external source changed and the mirror matches known common content, retain the prior verified bytes and update the private mirror's canonical copy. Independent edits or unknown ancestry preserve separately named copies. This is **private mirror** replacement, not an overwrite of the external source.
- Save exports verified new/versioned copies, skips identical ones and does not overwrite or delete the provider's existing canonical documents. Unchanged previous exports are recognized so repeatedly importing doesn't duplicate them as new content; changed exports are independent copies. **Save previous mirror versions…** exports prior private import bytes; separate recovery controls cover peer sync versions.
- Each device's folder link is a separate peer grant. Revoking Android's external tree access stops import/save; it does not erase private mirror files or revoke a peer grant. Remove the peer link separately in Folder links if it should no longer share mirror content. Reauthorize the original tree if its OS grant expired.
- Android 11+ restricts selecting broad storage and Downloads roots. Use a dedicated local subfolder. Cloud-backed document trees are rejected for folder links.
- **Before clearing app data or uninstalling**, explicitly save the important files in the private Inbox and mirror. Android removes private state and the old identity when its app data is removed.

### Optional background policies

Use **Manual only** by default. First perform one explicit manual preview on the matching links. In **Folder links → Policy** (Lite: **Change folder policy…**), consent is specific to the bound folder grant and trusted peer:

| Policy combination | What can happen |
| --- | --- |
| Either end is **Manual only** | No background file lists, hashes, counts or file contents are exchanged. A small permission probe carries only the link label, opaque grant IDs and exclusion-policy digest before a scan happens. Explicit manual comparisons are still permitted. |
| Both enable comparisons (both Review, or one Review and one Safe) | **Review only**: the app can compare metadata and show a pending-change count. It does not transfer file payloads automatically. This is in-app state, not a guaranteed system notification. |
| Both explicitly confirm **Apply safe changes** | Independently matching verified additions and one-sided replacements of unchanged common-baseline files can apply automatically to this link, while retaining prior versions. Conflicts, deletions, changed preconditions and oversize batches need manual review. A session allows up to 128 files and 512 MiB per direction, expiring after 15 minutes. |

The app checks while the engine runs, roughly every two minutes desktop/five Android, longer for slow scans. Quiet metadata hints can follow an unchanged fully verified comparison; these are not fresh content hashes. Last-full-verification status and recheck deadline remain visible. A full check is due within 15 minutes desktop/30 Android on the next eligible tick. **Check now** requests full hashing, never bypasses consent. One deterministic device initiates Safe comparison. An opaque hint cannot authorize payloads or content application. Pending/manual work, unavailable peers or exhausted budgets block automatic replacement of your decisions.

Turn a policy back to Manual only to withdraw automatic permission and cancel its unsettled automatic jobs. Removing the link or revoking the device withdraws sharing. Automatic sessions do not survive restart or expiry as manual retry permits. If a completed private receipt exists, review and apply manually; if an incomplete/expired automatic job is stopped, cancel it and create a fresh Preview. Already applied files remain. Do not force a stale or incomplete job.

Independent R4 core and UI tests passed background consent, mutual Safe mode, stale automatic sessions and manual fallback in two-process cloud Linux runs; the report still holds full platform acceptance. These are not native Android/Windows sleep or Wi-Fi acceptance. The Android policy only affects the private mirror; import and save your external folder explicitly. See [Background folder links](BACKGROUND.md) and the final acceptance report.

## 6. Leave or reopen

**Windows:** Closing the app window is not quitting. The tray icon can reopen or quit the service. **Preferences → Quit OfflineBridge** closes the service and stops listening. A second launch reopens the authenticated existing instance; it does not generate a second identity. Shutdown stops all local work.

**Android:** Keep OfflineBridge open during transfers for the simplest experience. In full Preferences, **Background transfer on Android → Enable notification** (Lite: **Settings → Keep transfers running**) is explicit opt-in to a visible data-transfer service where supported. Stop it with **Disable background**, Lite **Stop background mode**, or its notification. Android may pause or stop it because of battery restrictions, system resource limits, task dismissal or force-stop. The app does not restart itself indefinitely. Reopen to retry supported jobs. This setting is separate from the folder-link automatic policy.

## Troubleshooting without weakening security

| Problem | Try this |
| --- | --- |
| Nothing in Nearby | Open both apps and confirm the same network. Discovery may be disabled or the router may suppress multicast. Use the fresh invitation's local address instead. |
| QR pairing not working | Generate a fresh one-use invitation and read an image or paste its text; check the local IP/port. Do not accept unrelated QR codes or certificate warnings. |
| Same Wi-Fi but connection fails | Guest/client isolation, hotspot policies and VPNs can block peer-to-peer traffic. Try a trusted personal hotspot or another private network. Check Windows' private-network firewall allowance rather than turning it off. `127.0.0.1` is this device only. |
| Trusted peer has a new address | Open its own device info and update the saved address on the other side. Do not re-pair just because IP changed. Re-pair only after verifying a genuinely new identity. |
| Files not visible in Android Files | Export explicitly via Activity → **Save to folder…** (Lite Inbox → **Save to local folder…**); for links use **Save to phone folder…** (Lite **Save verified mirror copies**). Private Inbox/mirror are not shared storage. |
| Folder preview says peer unavailable or scope/limit mismatch | Both matching links need the same peer identity, share name and equivalent exclusion rules. Narrow the folder with new matching grants if the index budget is exceeded. The local folder must still be the approved directory. Resume permission or create a fresh intentional grant; do not force a stale update. |
| Not enough space / unsupported name | Free space without removing active staging; shorten/correct names or choose a supported local filesystem. Do not use hidden app-state names in your linked tree. |
| Local app says reopen/expired | Launch normally to create another local session. Never share its browser launch URL or readiness record. |
| Android full workspace does not render | Choose **Use native transfer mode** again. Settings → Open full workspace retries it. If advanced review remains unavailable on this device, do not apply an incomplete review. |

## Where to read more

- [Windows behavior](WINDOWS.md) and [Android behavior](ANDROID.md): app storage, lifecycle and OS restrictions.
- [File transfer guarantees and restart behavior](TRANSFER.md); [folder reconciliation and recovery](SYNC.md).
- [Security model](SECURITY.md): what encrypted peer connections protect, what storage remains local, and limitations.
- [Architecture](ARCHITECTURE.md) and [build instructions](../tools/BUILD.md): for developers and reviewers.
- Real-device acceptance checklist (DEVICE_VALIDATION.md): both Android modes, Windows, actual LAN and hotspot with disposable files.

OfflineBridge does not require its website, a paid API or external relay at runtime. Pinned mutual TLS 1.3 protects peer transport; ordinary document bytes at rest rely on OS protection. Keep independent backups.

### What has actually been verified

Historical independent Linux R5 pre-reset candidate passed 202/202 black-box, 21/21 new browser checks and nine clean automated accessibility audits, with the full-platform production gate held. These historical results are not verification of the recovered/final binary. The current test report determines candidate acceptance.

Historical installed R4 on a cloud API 34 software emulator exercised actual Lite send/receive with a synthetic Linux device, Android system document and folder pickers, repeated identical export and separate differing-copy preservation. Separate native instrumentation recorded 32 passing checks including linked-folder add/replace/restore backend. R5 in-place same-signer test preserved both previous exports; 28 installed instrumentation checks included offline QR bitmap/provider decoding and invalid-invitation refusal. Those were earlier builds, not physical Android or Windows. The previous full WebView rendered unsuccessfully in the emulator, so native startup was made default. Consult the final report for fresh restored-product and native-default evidence. Virtual NAT/forwarding is not real Wi-Fi. No production Windows startup/installer/DPAPI or physical ARM phone, battery, radio and native assistive-technology claim is inferred from these tests.
