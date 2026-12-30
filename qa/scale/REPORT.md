# Pre-reset Large-tree synchronization evaluation

Three real two-process Linux loopback scale runs passed before a cloud
transport/computer reset on 2026-12-29 ~21:39 UTC. The raw JSON did not survive
the reset. These are historical tool-observed measurements, not fresh rebuilt
artifact claims or physical radio/hardware tests.

Runs 1–2 candidate SHA256 83f83911f254b9aa876e3fa1a4ea7ca4ebe3a0a03fec1c3ea4ebba2d7a1e769f.
Run 3 SHA256 ddc967fca65cfad78ca9b10761ef1ec7d8b8cf9ab32c5c4a737f0d1949a63ea5.

832 included files, 4,857,981 bytes total; A768/B192/common128.
4,098 excluded entries per root (including excluded symlink).
704 actual paired TLS payloads in 512+128+64 batches, 4,172,873 bytes.
Private staging retained until reviewed. Initial exact inventories equal.

Churn: 24 A and 17 B edits, 6 equal concurrent edits, 8 divergent conflicts,
19 new files, 2 review-only deletions. Stale preview rejected before sending.
76 payloads, 261,270 bytes; keep-both/explicit primary, 49 replacement +2
archive histories, all 51 prior frozen/captured objects independently checked.
Restore refused existing primary and produced three alternate recoveries;
final 860 included files and 4,964,126 bytes on both, excluded scope untouched.
Old 512-file receipt replay skipped 512 already-applied records, no edits
undone. Real processes restarted with same common baseline and history.

| Run 3 metric | Observed |
|---|---:|
| Initial isolated full SHA scan A/B | 24.989 / 5.480 ms |
| Pure plan | 1.403 ms |
| Authenticated preview | 71.966 ms |
| Fresh queue/stage | 1.175s |
| Accept+poll all private receipts | 6.088s |
| 512-file reviewed commit | 2.440s |
| 12 clean previews | median 85.136ms, max103.171ms |
| 512-file completed receipt replay | 14.047ms |
| Final full state A/B | 282,916 / 200,571 B |
| Final compact state A/B | 8,231 / 8,138 B |
| Median polls full / compact A | 3.141 / 0.509ms |
| Combined CLI RSS | 41.066 MiB normal peak; 42.535 MiB count limit |

A separate 16,385 zero-byte fixture revealed imprecise count-limit messaging.
Fixed typed local and peer messages exactly identifying the 16,384 included
file cap with matching-exclusion/narrow-folder guidance, no partial job/baseline.
Reconstructed root tests independently pass after reset; fresh scale exact build
will be reported separately. No assertion that lost prior raw JSON was restored.

## Fresh post-second-reset R8 exact source revalidation

Rebuilt Linux CLI from immutable 409-member R8 source SHA a9923d62…5a26.
Executable SHA256 `a409f20cf186f5c0b38465815d8eebf0755727984a6f8376bfd7e840fc837f76`.
Actual new `qa/scale/live_scale.py` completed in **13.302 seconds**, PASS,
with fresh machine-readable evidence `qa/scale/rebuilt-r8.json`. 832 initial
included files, 704 payloads / 4,172,873 bytes in three batches 128+512+64,
4,098 excluded fixture entries per root untouched. Initial preview 55.919 ms,
queue .250s, private transfer 2.828s, largest 512-file reviewed commit .718s.
Sparse churn 76 payloads, 49 exact frozen/captured versions (hashes independently
verified), existing originals kept, explicit divergence choices and review-only
deletions. Two local recoverable archive actions and three alternate restores,
final 860 exact included files / 4,964,111 bytes after process restart; 51 prior
versions. Median 12 clean previews 84.7115 ms, restart preview 90.41 ms. Sampled
combined app RSS peaked 41,029,632 B (39.1 MiB); final compact state 8,490/8,418
bytes vs full 299,620/211,914. Different synthetic payload strings from
historical runs, not identical old raw results. No claim real Wi-Fi or phone.

Reproduce (use isolated Linux, not a user's real folders): 
```sh
go build -trimpath -buildvcs=false -o offlinebridge ./cmd/offlinebridge
python3 qa/scale/live_scale.py --binary ./offlinebridge --output rebuilt-scale.json
```
