# Independent QC: keyboard review and explicit root selection

**Result:** 35/35 focused checks passed on the exact Linux CLI candidate below, with no violations from eight real-screen axe WCAG A/AA scans. Two genuine, disposable loopback peers and a real Chromium renderer were used. These are measured cloud results, not Windows or Android install claims.

Candidate: SHA-256 `fb1600ad8a0de7cbb06199062ec05f64ae9fcbbdf00901ae497657e51c19e33c` (14,972,281 bytes). 30 December 2026, 11:36–11:39 UTC. This supersedes the serious missing keyboard navigation reported on the older R8 binary for the replacement-review flow. It does **not** prove all screens or all disabilities have been covered.

## What was observed

- **Browser, 23/23.** Comparing four colliding-looking but distinct valid names (` history.txt`, `history.txt`, one nonbreaking space, two nonbreaking spaces), the app independently preserved literal paths, staged the update without premature publication, retained each correct old version, and updated exactly the four selected targets. In the actual desktop replacement review, 422 CSS px of content occupy a 304 px region. Two real Tab presses reached **Reviewed incoming file changes** with visible focus; PageDown scrolled the region and brought its previously clipped fourth entry into view. Mobile and desktop previews, incoming/replacement review, active inventory, disabled sharing scope and revoked folder page/recovery were audited; all eight had zero automated WCAG A/AA violations in that configuration. No unapproved remote browser request or runtime JS error was seen.
- **Revocation and local recovery.** Old linked inventory stopped operating on revocation; disabled record had no live policy/version control. Two actual Tabs reached standalone recovery on mobile-size layout. Enter opened and Escape restored focus. The operator had to select the exact directory and explicitly authorize recovery; recovering only one NBSP (not two) restored the right retained bytes to a separate file. The recovery grant then closed; the peer remained revoked. The four existing files, other peer and ordinary sibling were unchanged. No credentials or account records were used.
- **CLI owner actions, 12/12.** An actually existing relative directory and current-directory input were refused with an absolute-path message, including adding a link, default Inbox, standalone recovery and manually approving a real incoming file. The refused offer stayed pending; settings, profile list and original bytes were unchanged. An absolute folder whose basename starts and ends with a space was preserved, distinct from its ordinary sibling. Correcting the destination and approving normally completed on both peers, retained the original under a filename collision, and produced a separate byte-identical new file. Relaunch preserved the exact Inbox spelling, profile and received bytes. Evidence JSON contains no synthetic session tokens, private keys or device IDs.

## Reproduce

From the source tree with Python Playwright and a pinned local Chrome/axe:

```sh
sha=fb1600ad8a0de7cbb06199062ec05f64ae9fcbbdf00901ae497657e51c19e33c
bin=.toolchain/ui-resumed-focus
out=qa/independent/browser-r9
python3 qa/independent/r8_whitespace_browser.py --binary "$bin" --expected-sha "$sha" \
  --chrome .toolchain/ui-browser/chrome-headless-shell-linux64/chrome-headless-shell \
  --axe .toolchain/ui-axe.min.js --check-scroll --output "$out"
python3 qa/independent/root_selection_acceptance.py --binary "$bin" \
  --expected-sha "$sha" --output "$out/root-selection-report.json"
```

Source files under `qa/independent`. Library evidence checkpoint only contains allowlisted synthetic reports and selected actual screenshots, not peer state, invites, credentials, executables or personal files. The test corpus and peers are deleted automatically at exit.

## Gate

**Coverage C: targeted desktop browser/Linux candidate passes.** The review-specific keyboard blocker is resolved. An exact final frozen candidate still requires release verification. No physical or native Windows/Android runtime or real Wi-Fi/hotspot user experience was measured here. A clean axe result is not a screen-reader compliance certification. The entire Windows–Android product is **not certified for production** by these results.
