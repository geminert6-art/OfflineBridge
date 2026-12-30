# Independent QC R8 — recovered UI consent regressions

Candidate production Linux executable SHA-256:
`5d162bdbdb34dbb0825edc99747faf2358f59e382f54d457e6dd9d74dc515a68`.
Tested December 29, 2026 UTC against two real isolated loopback CLI processes and actual Chromium. Synthetic data only. Independent script:
`python3 qa/independent/r8_whitespace_browser.py --binary .toolchain/ui-r8-revoked-final --chrome .toolchain/ui-browser/chrome-headless-shell-linux64/chrome-headless-shell --axe .toolchain/ui-axe.min.js --output qa/independent/browser-r8`.

## Result

- **19 substantive checks passed.** Actual four-file synchronization and retained version transfer confirmed exact contents for two similar names (` history.txt`, `history.txt`) and two legal whitespace-only names (one U+00A0 NBSP, two U+00A0 NBSPs). Each old name and its content survived in its own retained version; all original bytes unchanged after receipt until explicit apply.
- Actual mobile and desktop preview and active/revoked inventory show distinct visible literal-path badges, preserve original text, and have exact path titles. Inventory accessible names explicitly distinguish leading whitespace and one/two NBSP-only names. Actual manual reading of screenshots confirms labels are clearly differentiated, not just DOM attributes. Literal root ends in space; UI labels it; selected root unaffected by ordinary sibling.
- Real peer revocation while linked version inventory was open caused old linked path lookup to be denied. Retained inactive profile has disabled Preview, no active Policy or linked Versions control, no misleading Safe headline, and explicit disabled sharing scope. No reauthorized peer.
- Real keyboard Tab reaches standalone local-recovery control in two presses, visible focus ring, Enter opens, Escape returns focus.
- Real owner selects original root and separately confirms local-recovery authorization after revoke. No stale Safe consent checkbox. Chooses **one NBSP only** via its accessible marker label and restores the correct old bytes to ` recovered NBSP-one.bin`. Exact request path values and independent bytes verified; other existing files, other peer and sibling root unchanged. Temporary grant closed afterward; inactive link stays inactive.
- No unexpected outside browser requests or runtime script errors.
- **7 of 8 real-screen WCAG A/AA axe audits passed. One actual serious accessibility defect.** Desktop replacement review has vertically clipped fourth row and `.plan-list` is not keyboard focusable (`scrollable-region-focusable`). Thus the final aggregate check is FAIL. The product needs a focusable, accessible named scroll region with visible focus and tested keyboard PageDown to review all destinations, before claiming accessibility pass. Apply the same principle to any actual scrollable review list which lacks focusable children. No unauthorized mutation was observed; this is a meaningful consent/readability issue, not backend data loss.
- Minor visuals: inactive consecutive inline metadata strings lack a separator/linebreak; local-only history helper says linked folder instead of selected folder. Reported, not hard safety blockers.

Evidence: `qa/independent/browser-r8/r8-browser-report.json`, nine actual screenshots, independent script. Saved immutable sanitized checkpoint `OfflineBridge-R8-Independent-QC-checkpoint.zip`, SHA-256 `10bbaa7a82748473f8515b4d918a2c4bd1a2dd59945784175646c4f79b955c20`. The checkpoint is retained in owner Library. No real user data, invitation secret, or private key included.

R7 historical independently verified (lost after cloud executor reset): 71 distinct black-box passes, 23 substantive actual browser passes and seven clean axe audits, not a new R8 pass count. R7 exposed collapsed leading-space labels, corrected and independently verified in R8. R7 keyboard focus assertion was improperly programmatic after pointer activity; no actual keyboard failure inferred, superseded by real R8 Tab pass. The R8 exact binary is not the earlier R7 binary.

## Decision

Coverage C (Linux core and browser); does **not** verify Windows native installer/runtime or physical Android device/LAN. Accessibility gate fails for exact R8 candidate until keyboard review defect corrected and independently rerun. Full product release as production-certified remains HOLD on physical platform evidence. Candidate may be an honestly labeled preliminary testing artifact, not production certification.
