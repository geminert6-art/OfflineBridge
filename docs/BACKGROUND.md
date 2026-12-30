# Background folder links

This policy applies to **one linked folder and one trusted peer**, not to every folder or every paired device. Start with copies of files you can replace. Keep an independent backup of important originals.

## Choose what may happen

Pair the devices, create matching folder links and **Preview once manually** to bind these exact two selected directories. Then open **Folder links → Policy** on each device. The default is **Manual only**.

| Modes on the two devices | What may happen without another click |
|---|---|
| Either side is **Manual only** | No background file lists, checksums, counts or file contents are exchanged. The enabled peer may make a small permission check naming the link and its two opaque grant IDs. It does not scan or send its file list if permission is denied. Manually requested comparison is still available on an explicitly linked folder. |
| Both enable **Review only**, or one chooses **Review only** and the other **Apply safe changes** | The devices may compare relative paths, sizes and content hashes for this link and report pending changes in the app. No file contents are transferred or applied automatically. This is an in-app status, not a guaranteed operating-system notification. |
| Both confirm **Apply safe changes** | Each independently identifies new files and one-sided changes against the last mutually confirmed contents. Only the matching decisions on both devices may move. Existing files are replaced only if the receiver still has the expected previous version, which it retains for recovery. |

A changed display name alone is never sufficient authority. Removing/recreating either folder link or replacing its directory requires fresh linking/authorization.

## What to expect

- Keep both instances on the same reachable local network. On Windows the running app can remain in the tray; quitting it, sleeping or powering off stops local work. On Android the default is to keep the app open; where supported, the Android **visible ongoing notification** can keep a data-transfer service alive. Android or battery policy can still stop it. There is no cloud relay or guaranteed OS job.
- The app checks due links **about every two minutes on desktop or five minutes on Android**, and eligible incoming receipts about every **five seconds**. Slow indexing lengthens the subsequent interval to four times the last operation duration, up to 15 minutes; this protects disks and battery. An eligible **Check now** bypasses the timer, not permissions or concurrency limits. Timers are not guarantees. At most two comparisons run concurrently and only one per peer. Safe mode uses one deterministic initiating device. The other listens; its **Check now** message tells you to start the comparison on its partner. Review-only checks can start from either side.
- When both linked folders have **no unresolved changes after a full SHA-256 comparison**, the app can remember a short-lived, process-local hint. Subsequent scheduled checks may compare local filesystem metadata and a peer's opaque token instead of re-reading every file. The token is scoped to the peer, both grants and current consent; content hashes and paths are not exchanged for this fast negative check. A changed or unavailable hint falls back to the full verified comparison. A peer using Manual only returns no hint or manifest.
- A quiet hint means **no metadata changes**, not a fresh verification of file contents. The status records the actual last full comparison and its full-recheck deadline. A new full scrub is due within 15 minutes on desktop and 30 minutes on Android; the next eligible scheduler tick performs it (both apps and folders must be reachable). **Check now always fully hashes both folders**, even if the hint matches. Neither a timestamp nor an opaque token can grant transfer, overwrite, deletion or baseline-advance permission. A restarted app forgets the hint.
- The policy status includes what happened and when another check is due. One automatic session is limited to **128 files and 512 MiB per direction**, for **15 minutes**. A large link still needs time to be indexed. Existing pending, paused or not-yet-applied folder transfers are resolved before another automatic plan replaces them.
- Automatic receipts first land in the app's private staging area, then the receiver rechecks the live destination. Independent edits, deletions, delete/edit conflicts and changed post-preview conditions **do not trigger automatic overwrite, deletion, resurrection or conflict-copy publication**. Open the link's manual preview or incoming review to decide what to do. Already-applied files remain recorded if later work cannot proceed.
- A forwarded or ordinary **Send offer** stays manual even when its name matches a linked file. A previously enabled folder policy does not accept normal Inbox offers.
- On Android this policy works on the **app-private mirror only**. Explicitly import through the system folder picker and save/export to external storage yourself. It does not continuously watch, populate or replace files in another app's provider.
- Reverting a policy to **Manual only** invalidates its old automatic permission and cancels its unsettled automatic work. Existing installed files are not deleted. If the app restarts, its explicit policy preference is retained but old automatic sessions **cannot resume**. For a completed private receipt, review and apply manually. For an incomplete/expired automatic job, cancel that stopped item, then preview the linked folders again. Regular manually approved transfers support offset-based retry; that never downgrades a stale automatic permission to a manual one.

For implementation details see [folder reconciliation](SYNC.md). For connection interruption, staging and the per-transfer speed cap see [transfer performance](PERFORMANCE.md).

## Verification

On a development computer with the documented Go toolchain:

```sh
go test -race ./internal/app -run '^TestBackground' -count=1 -v
```

The cloud integration tests use independently paired app instances, actual mutually authenticated TLS and temporary directories. They confirm safe changes travel both ways, prior contents survive replacement, conflicts/deletions stay untouched, stale sessions and restarted peers cannot receive more data, an Off peer sees no manifest, and ordinary Inbox offers remain manual. Timer tests exercise the actual foreground ticker: an idle poll reuses no content manifest and creates no session; Check now forces a full compare; real changed data triggers a verified transfer. A controlled same-size, restored-mtime fixture models a metadata-blind provider and confirms that both explicit and scheduled full scrubs discover changed bytes. A separate timer-only test performs an actual end-to-end copy with **no manual compare/accept/apply call after enabling the policy**. These are not physical Windows/Android, Wi-Fi or OEM sleep-mode benchmarks.
