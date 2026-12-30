# Stress, fuzz and constrained-network evidence

All files and identities in these tests are synthetic, on the Dot's isolated Linux cloud computer or disposable Android emulator. No real user files or physical Windows/Android/Wi-Fi throughput tested.

## Actual three-process transfer soak (R2)
- 321 verified offers, 38,618,386 file bytes across three actual local CLI processes using paired TLS and recipient approval.
- 320 generated offers plus a deliberately pending offer held through terminal-history compaction; 280 files on receiver B, 41 on C. Every previously received file's SHA-256 retested after the soak.
- 57.061s wall duration, sampled combined peak RSS 63,836,160 bytes (~60.9 MiB). Sender recent terminal history 256, receiver B retained receipts 193. No silent overwrite, pending offer survived compaction.
- Exact Linux candidate SHA-256 `04c5f9557f8157aa046e1de66868be5ee8eff81471fb366df4ee76877aedfd73`. Historical candidate, not final Windows/Android artifacts.
- First harness attempt failed before any application case because the test launcher readiness parent did not meet private-directory requirements; corrected disposable 0700 fixture. R2 passed.
- Reproduce: build current source with `go build -buildvcs=false -o offlinebridge ./cmd/offlinebridge`, then `python3 qa/stress/soak.py --exe ./offlinebridge --count 320 --out soak.json`.

## Compact state and metadata limits
- Synthetic nine-record ×512-file state: full JSON 1,634,508 bytes, compact 9,639 bytes (0.59%), full detail and last hidden filename search verified; verified again in actual browser 512-file lifecycle.
- Manager compact summary benchmark 12 retained maximal records, 50 samples: 0.254ms/~8.9KB allocations vs full clone 1.109ms/~952KB allocations (~107× less). Conservative metadata reservation target 24 MiB unpinned, hard total 64 MiB; not a device RSS guarantee.
- Actual 512-file maximal manifest (448-byte paths, exact 256 KiB path/hash budget) published and reopened all verified empty files. 3.2s Linux cloud, cumulative allocation not resident memory.

## Fuzz campaign
- `FuzzManifestPathSafety` 10-minute run, 2 workers: 20,087,983 executions, 375 new interesting inputs, PASS. Source seed groups include traversal, Unicode, Windows reserved names, aliases and size boundaries.
- Three-way planner 10min 6,719,593 executions; strict protocol JSON 10min 4,839,387 executions; both passed. The three campaigns totaled **31,646,963 executions** over 30 minutes. Historical test results were observed before the cloud reset; raw cache/corpus/logs after the hour-one checkpoint were lost.

## Discovery caveat
Raw UDP multicast on this isolated cloud had no network route: multicast group join returned ENODEV and send returned ENETUNREACH. Actual virtual and loopback pinned TLS, manual invitation, endpoint/mode and revoke tests passed; physical LAN automatic discovery is not established by this environment. User can always use a local QR/manual invitation where peers are reachable.

## Additional pre-reset observed tests

The cloud environment reset at 21:39 UTC, 2026-12-29. The hour-one source
checkpoint was restored and later code reconstructed, but ephemeral raw
evidence/corpus from the previous instance was not retained. Numbers below are
actual earlier observed development test results, not assertions about a later
rebuilt exact candidate.

- Real scheduled Safe reconciliation R1: 1,550.94 seconds, verified both
  directions, previous version, independent conflict/deletion review, Off kept
  through actual polling interval, explicit re-opt-in and subsequent quiet
  metadata/full check; peak combined 34,246,656 B (32.7 MiB). A same-size
  restored-mtime edit was detected by a fresh hash (metadata or scheduled
  full scrub; this case doesn't distinguish the two).
- Real filtered scheduler/restart: 694.13 seconds, exact included transfers,
  excluded-only edits didn't advance full verification or cross network, peer
  stopped for a whole poll interval, pinned identity manual endpoint update on
  restart, recreated same-name differing grant/policy refused; explicit matching
  reauthorization propagated only allowed content. Peak combined 34,516,992 B.
  Historical candidate SHA256 9c6478431002c1fd36b09faa7db104c6a33bf502549c0a6b441dc6b9ed8e80ea.
- Reference-model filesystem transfer journal fuzz: **432,970** executions
  / 721.018 seconds, PASS. 201 generated interesting regressions, 205 replay
  seeds passed twice with race verification and crossbuild. Original 201
  generated payloads lost in reset, not represented as surviving. Reconstructed
  test model and four original authored seeds preserved in current code.
- Sync actual filesystem safety fuzz 944,122/10min PASS (source/corpus after
  earlier backup lost); strict invitation schema 1,753,862/5min1s PASS, 306
  newly interesting earlier cases. Reconstructed invitation parser and seed
  regression in current source.
- Initial 264MiB three-peer paced ring interrupted by cloud reset before final
  completion. At ~220 seconds, rates 131.83 KiB/s each vs 128; live settings
  measured 250.26/125.13/93.85 vs 256/128/96. Graceful A restart retained
  12,582,912 acknowledged bytes; abrupt B restart retained 44,302,336 bytes,
  identities/receipts/pending review; held 63,488-byte receipt published only
  after explicit approval and SHA verified. Peak sampled combined ~52.1 MiB.
  **Full bulk completion not verified on that interrupted run.** Reconstructed
  reproducible harness `qa/stress/large_resilience.py`; exact new run later.
- For separate real large-folder scale and churn, see `qa/scale/REPORT.md`.

## Post-reset new state corpus (R2)

Reconstructed transfer model and four authored seeds, then a new bounded
3-minute single-worker campaign: **123,543 executions / 181.022 seconds**,
100 newly interesting inputs, PASS. These are new generated regressions,
not recovered bytes from the previous 201-case corpus. New inputs copied
from the actual successful fuzz cache into testdata and replayed with race
detector. Old historical result remains separately identified above.

Post-second-reset large-ring R2 fresh attempt actually confirmed all three initial and live-adjusted rates (131.73 KiB/s vs 128; 250.64/125.32/93.99 vs 256/128/96), peak 54,910,976 B sampled RSS by 112.663s. It then stopped due **harness-only** missing `Peer.address` field inherited from an older recovery checkpoint, before restart. Restored helper now handles persistent root, unique readiness and advertised endpoint; separate real two-peer ordinary pair/restart/address-update fixture passed exact identity. R3 is the complete new exact rerun. No product failure or final bulk success inferred from R2.

## Completed resumed R8 three-peer bulk integrity (R4)

After the user explicitly resumed the project on Dec 30, the exact recovered
R8 Linux executable SHA256 a409f20cf186f5c0b38465815d8eebf0755727984a6f8376bfd7e840fc837f76
completed a bounded faster version of the real three-peer ring. All three
main offers contained 92,274,705 bytes each plus a separately pending 63,488 B
receipt. **Total 276,887,603 bytes, 13 payload files, all SHA-256 verified,
107.607 seconds wall**, every original and every visible final Inbox file
rehashed. Duplicate receipt count zero, prior collision originals retained,
eligible private finished stages cleared explicitly. Real graceful A restart
preserved 24,641,536 acknowledged incoming bytes exactly and same identity;
abrupt B restart preserved 45,088,768 bytes, pending approval and identity;
new pinned endpoint confirmed and send explicitly retried. After held offer
approved and exact bytes verified, final live rate boosted to 2048 KiB/s.
Initial 512 cap measured 527.6 KiB/s across three; changed 768/512/384 measured
752.6/501.73/376.3 KiB/s, within harness tolerance. Sampled combined app RSS
90,898,432 B and fixture logical disk peak 822,294,181 B. This is genuine
loopback application traffic, not physical radio throughput.
Exact report: `qa/stress/large-resilience-r4.json`, reproduce with:
```sh
python3 qa/stress/large_resilience.py --exe ./offlinebridge --mib 88 --fast-complete --out result.json
```

## Exact R9 bounded desktop/mobile sustained segment

Actual two CLI services and one Chromium with desktop/mobile contexts,
same source-derived exact preserved R9 binary
`fb1600ad8a0de7cbb06199062ec05f64ae9fcbbdf00901ae497657e51c19e33c`.
Fresh **274.317 seconds measurement / 281.323 s total, 20/20 checks PASS**.
Three separate 17-file approved transfers (51 files/6,293,490 B total),
each independently verified SHA-256 and withheld before explicit approval;
each ~33.79–33.915s at configured 64KiB/s. During active hidden-manifest
search/details refresh, expanded path and keyboard focus retained. Closing
details stopped full manifest refresh, compact ordinary polling continued.
165/166 compact polls desktop/mobile, no ordinary full-state polls.
P95 compact request 3.189/2.920ms, median body 4563/4561 B, max5297/5285 B.
Zero reported JavaScript/console/external/unexpected API failures.
Sampled peak Chromium RSS sum 701,059,072 B (counts shared pages), renderer
sum344,580,096 B; actual Go peer peaks18,423,808/18,231,296 B. Sampled peak
JS used heap ~4.54/4.67 MB, explicit final GC ~3.33/3.51MB versus initial
2.50/2.59MB; UI histories increased as expected. A bounded segment is not
proof of zero leaks, physical-device performance, nor a 24-minute uninterrupted
soak. The earlier 216.538s transport-interrupted session remains incomplete.
Harness `qa/performance/sustained_segment.py`, separately preserved sanitized
report, no product modification after R9 source freeze.
