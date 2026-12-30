"""Independent, deterministic transfer oracle. Standard library only. Use synthetic data."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import random
import stat
import sys
from pathlib import Path

BLOCK = 65536


def fingerprint(path: Path) -> dict[str, object]:
    h = hashlib.sha256()
    n = 0
    with path.open('rb') as f:
        while block := f.read(BLOCK):
            n += len(block)
            h.update(block)
    return {'bytes': n, 'sha256': h.hexdigest()}


def inventory(root: Path) -> dict[str, dict[str, object]]:
    """Never follow links in fixture/received folders; outputs stable relative names."""
    if root.is_symlink() or not root.is_dir():
        raise SystemExit('Expected real isolated fixture directory.')
    data: dict[str, dict[str, object]] = {}
    for base, dirs, files in os.walk(root, followlinks=False):
        outdirs = []
        for name in sorted(dirs):
            p = Path(base, name)
            if p.is_symlink():
                data[p.relative_to(root).as_posix()] = {'type': 'symlink'}
            else:
                outdirs.append(name)
        dirs[:] = outdirs
        for name in sorted(files):
            p = Path(base, name)
            rel = p.relative_to(root).as_posix()
            attr = p.lstat()
            if stat.S_ISREG(attr.st_mode):
                data[rel] = fingerprint(p)
            elif stat.S_ISLNK(attr.st_mode):
                data[rel] = {'type': 'symlink'}
            else:
                data[rel] = {'type': 'special'}
    return dict(sorted(data.items()))


def create(root: Path, megabytes: int) -> None:
    # Fail on any existing path. Never overwrite existing user fixtures.
    if not 0 <= megabytes <= 2048:
        raise SystemExit('Payload cap is 0–2048 MiB; this tool is for disposable local fixtures only.')
    root.mkdir(mode=0o700, parents=False, exist_ok=False)
    (root / 'empty.bin').write_bytes(b'')
    (root / 'hello world.txt').write_bytes(b'OfflineBridge independent QC\r\nsecond line\n')
    (root / 'notes').mkdir()
    (root / 'notes' / 'Cebu – 水 🐋.txt').write_text('Hello, Kumusta, and こんにちは.\n', encoding='utf-8')
    (root / 'asym.bin').write_bytes(bytes(range(256)) * 257 + b'\x00\x01\xfb\xff')
    small = root / 'tiny'
    small.mkdir()
    for index in range(33):
        (small / ('page-%02d.txt' % index)).write_text(str(index) + '|' + ('x' * index), encoding='ascii')
    rng = random.Random(20261230)
    with (root / 'stream.bin').open('xb') as f:
        remaining = (megabytes << 20) + 31
        while remaining:
            n = min(remaining, BLOCK)
            f.write(rng.randbytes(n))
            remaining -= n


def difference(expected: dict, observed: dict) -> dict[str, object]:
    return {
        'missing': sorted(expected.keys() - observed.keys()),
        'extra': sorted(observed.keys() - expected.keys()),
        'different': sorted(k for k in expected.keys() & observed.keys() if expected[k] != observed[k]),
    }


def main(args: list[str]) -> int:
    p = argparse.ArgumentParser(description=__doc__)
    sub = p.add_subparsers(dest='action', required=True)
    mk = sub.add_parser('create', help='Create synthetic fixture; target must not exist')
    mk.add_argument('directory', type=Path)
    mk.add_argument('--mib', type=int, default=8)
    st = sub.add_parser('inventory', help='Compute a byte-exact inventory')
    st.add_argument('directory', type=Path)
    cmp = sub.add_parser('compare', help='Independent end-to-end byte AND name check')
    cmp.add_argument('expected', type=Path)
    cmp.add_argument('received', type=Path)
    a = p.parse_args(args)
    if a.action == 'create':
        create(a.directory, a.mib)
        data = inventory(a.directory)
        print(json.dumps({'files': len(data), 'bytes': sum(int(r.get('bytes', 0)) for r in data.values())}))
    elif a.action == 'inventory':
        print(json.dumps(inventory(a.directory), sort_keys=True, indent=2, ensure_ascii=False))
    else:
        source = inventory(a.expected)
        d = difference(source, inventory(a.received))
        ok = not any(d.values())
        print(json.dumps({'ok': ok, 'files': len(source), **d}, ensure_ascii=False))
        return 0 if ok else 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main(sys.argv[1:]))
