# Quick-start guide source

Open `quickstart.html` in Chromium (or a compatible browser). It is original HTML/CSS with locally bundled, lossless WebP screenshot crops/copies; there are no network resources. Choose Print → Save as PDF, A4 portrait, no margins, backgrounds on, headers/footers off, 100% scale.

For reproducible headless rendering with Python Playwright and an installed Chrome/Chromium:

```python
from pathlib import Path
from playwright.sync_api import sync_playwright
with sync_playwright() as p:
    browser = p.chromium.launch(executable_path="/path/to/chrome-or-headless-shell", headless=True)
    page = browser.new_page()
    page.goto(Path("docs/media/quickstart.html").resolve().as_uri())
    page.emulate_media(media="print")
    page.evaluate("document.fonts.ready")
    page.pdf(path="OfflineBridge-Quick-Start.pdf", prefer_css_page_size=True,
             print_background=True, display_header_footer=False, tagged=True)
    browser.close()
```

## Screenshot provenance and privacy

The locally bundled screenshots were captured by actual current restored production-Go services running in cloud Linux Chromium with isolated synthetic peers, not mockups or physical Windows/Android. These specific screen states are not a substitute for the complete final independent verdict. Source files from the real browser tests:

| Included lossless WebP | Actual screenshot and crop |
| --- | --- |
| desk | `web/test-results/live/live-desk-windows-size.png`, whole neutral screen |
| draft | `live-selected-mobile.png`, whole synthetic draft workspace |
| transfer | `live-partial-transfer.png`, ledger cropped above default receive folder detail |
| preview | `live-filter-preview.png`, actual filtered comparison modal |
| scope | `live-filter-canonical-scope.png`, canonical policy excerpt below selected private folder |
| recovery-consent | `live-linked-recovery-consent.png`, actual overlap acknowledgement and alternate relative filename; selected private directory excluded |

Only reviewed neutral derivatives ship with the source. Do not include original QA directories, hierarchy/XML, runtime state, secrets, private paths, session URLs or live QR invitations. See the exact final report for final device coverage. Fresh native screenshots, when available, will be added separately and labeled by the installed emulator candidate rather than presented as physical-device evidence.
