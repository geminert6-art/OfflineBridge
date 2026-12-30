# Embedded interface verification

Tests never use your existing OfflineBridge identity, real inbox, OS document permissions or nearby devices. The live suites use **two isolated, freshly launched native services on loopback**, separate Chromium contexts and generated disposable files. The real TLS pairing, production API, transfer engine, on-disk results and browser UI are exercised. A phone-sized Chromium window is not an Android device.

## Run all

Development-only requirements: Go (project version in the repository), Node ≥20, Python 3 with Playwright, and local Chromium/Chrome. Install Python Playwright and Chromium in a disposable virtual environment if needed. Optionally supply a local copy of axe-core. The application itself does not require any of these browser test dependencies, and the runner downloads nothing.

```sh
python3 web/tests/run_ui_checks.py --output /tmp/offlinebridge-ui-evidence
# Use existing binaries instead:
python3 web/tests/run_ui_checks.py --chrome /path/to/chromium --peer /path/to/offlinebridge --axe /path/to/axe.min.js --output /tmp/offlinebridge-ui-evidence
# Pure helpers only:
node --test web/tests/ui.test.mjs
```

The runner builds the current native launcher to a temporary directory unless `--peer` or `--fixtures-only` is given. Use an executable built for the host performing the test. On Windows, run the Python script with `py` and an ordinary writable output directory. It leaves a JSON aggregate, per-suite JSON and screenshots. A nonzero exit status is a failed gate. Cloud results in this repository are from Linux; this is not a claim of a completed native Windows device run.

## What each suite establishes

| Suite | Evidence |
|---|---|
| `ui.test.mjs` | Safe display of untrusted strings, names and sizes; QR representation; progress/rate and stale ETA; Android permission labels; light/dark contrast token checks; effective conflict paths and frozen policy choices; confirmed/partial results; keyboard guards. |
| `browser_flows.py` | Real bundled UI, synthetic loopback API. QR generation/decoding with non-ASCII names, first-run pairing, local selection/upload, receiving, plan confirmation, theme, failure/recovery, focus, widths, optional axe. |
| `advanced_fixture.py` | Test-only simulated native bridge responses, 121-member manifests and draft selection/removal, 46-path version search/pagination, keyboard shortcuts, native-back API semantics, permission loss, Android partial receipts and opt-in controls. This does **not** exercise Android SAF or a camera. |
| `incoming_review_race.py` | Real browser UI with delayed synthetic local review success/error replies. Closing receipt A and opening B must never surface stale receipt A, including when paths coincide. Exact local destination, correct peer and explicit selected-plan consent; mismatched identities fail closed. |
| `live_browser.py --production` | Two actual native processes. QR ➜ pinned TLS ➜ fingerprint verification, file + empty file, receiver consent, collision preservation, bidirectional folder grants, approval/review/apply, prior-version recovery, stale-plan refusal, trust revocation. |
| `resilience_browser.py` | Real 1 MiB/s pacing and measured progress; forced receiver process loss mid-file, preserved committed offset, same identity on new port, continuation of the original approved offer, hash verification, explicit storage/history cleanup, confirmed desktop quit. |
| `policy_browser.py` | Manual first; remote Off withholds background metadata; mutual review sends no bytes. Bilateral Safe opt-in delivers bounded additions/replacements, retains versions, defers conflicts/deletions, and can be withdrawn. |
| `conflict_browser.py` | Divergent originals, safe Keep both default, explicit Use peer, version retention, complete convergence of user-file names/hashes, explicit restore after deletion, changed-after-review refusal, version inventory lookup, chosen mobile conflict paths, explicit version cleanup, and consented local-only survivor archive → searchable version inventory → verified alternate-path recovery. App-private recovery records are not part of the shared manifest. |

| `compact_browser.py` | Real 512-file offer plus two terminal 512-file histories. Measures compact vs. full response sizes; tests hidden filename search; injects one incomplete details response to prove no acceptance or payload; verifies complete review, in-place hidden-file progress and final on-disk bytes. Also verifies aggregate staging counts with eight sampled copies, server-side private-copy cursor paging, hidden staged-file search, active-stage discard refusal, and finished-copy removal without disturbing published files. |
| `exclusions_browser.py` | Real paired selective folder policy: wildcard rejection/consent reset, initial mismatch refusal, canonical equivalent policy, included-only transfer receipts, unchanged excluded files, and actual 16,385-file typed index-limit refusal with persistent Scope/limit remediation and successful narrowed preview. |
| `pair_review_browser.py` | Actual strict raw invitation inspection and independent sender/receiver fingerprint consent; malformed duplicates/aliases/unknown/trailing text never dispatch; valid local review, simulated elapsed expiry, cancel/retry, exact canonical request. Oversized still-image header blocked before decoder, actual QR decode and pair succeeds. |

All screenshots created from synthetic services/bridge responses include `fixture` in the filename. Live JSON records identify actual binary hashes and scope. Automated accessibility scans do not certify conformance or substitute for real screen-reader, system-level file picker, radio, battery or OS testing. The production live suite also verifies literal leading/trailing/whitespace-only names with visible markers in the actual mobile offer, preview and retained-version inventory; distinct content/path restoration; an actual pre-revoke in-flight snapshot drains into a forced newer read that renders revoked state. It also verifies Safe overlap enabled after local recovery review blocks unacknowledged recovery, reselect/consent exact restoration, revokes both devices and restores pre-sync bytes with the original peer stopped, refusing changes to a replaced root. Simulated Android fixtures verify fixed mirror scope, separate local copy/network exclusions, and explicit native-mode switch request. With an actual four-file replacement, the live suite also Tabs into the clipped named review area, scrolls the final row fully into view with PageDown, and Tabs onward to the required confirmation. A single-row review must not add a redundant stop. The same test checks that disabled link metadata remains separated and re-selected recovery is described as local rather than linked. The production path also deletes one already-prepared private draft just before submission, verifies a typed pre-admission refusal, and explicitly retries while restaging only the missing file and queuing exactly one offer. The only application code served over HTTP is in `web/assets`; nothing in `web/tests` or `web/test-results` is embedded.
