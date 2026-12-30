# Independent short-viewport and high-contrast receipt check

**10/10 passed**, December 30, 2026 11:39–11:40 UTC. This additional independent run brought the focused real-Linux/Chromium total to **45/45**, alongside the eight earlier clean real-screen axe audits in R9-REPORT.md. Same production CLI SHA-256: `fb1600ad8a0de7cbb06199062ec05f64ae9fcbbdf00901ae497657e51c19e33c`.

Two disposable loopback peers; recipient reviewed a real ten-file offer under Chromium forced colors and a **320 by 256 CSS-pixel viewport** with user text spacing (1.5 line height, .12em letter spacing, .16em word spacing, 2em after paragraphs). This is a narrow-CSS-viewport test, not physical screen-reader or actual OS magnifier evidence.

- Transfer desk and workspace measured 320/320 px. Receipt measured 280/280 px and scrolled vertically through 852 px in 223 px of visible height. No horizontal scrolling required, including after showing a full SHA-256 hash.
- Actual Tab and Enter keys, not injected element focus, reached and visibly focused Review (94 × 44 visible px), search (242 × 45), matching file (242 × 57) and Decline (116 × 44). Each focus was outlined and its midpoint hit the focused target rather than an overlay. Keyboard filtering selected the expected name and opening it showed the exact independently calculated digest. Declining the offered files produced a real rejected receipt and wrote nothing to the receiver's Inbox.

Reproduce with `qa/independent/reflow_browser.py --binary <exact-bin> --expected-sha <sha> --chrome <local-Chromium> --output <private-output>`. Raw sanitized result: `qa/independent/reflow-r9/reflow-report.json`. The report contains no pairing tokens, device IDs or private keys.
