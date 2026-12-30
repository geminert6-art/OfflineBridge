#!/usr/bin/env python3
"""Check a fresh Linux/WSL source tree against its OfflineBridge source ZIP.

Run before and after building. Checks every byte, ordinary POSIX file mode,
missing/extra files and directories, and links. Reports only aggregate hashes
and counts, not file paths or contents. This is source concordance, not a code
or security audit; the caller must establish trust in the archive separately.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import stat
import sys
import zipfile


def require(condition, text):
    if not condition:
        raise ValueError(text)


def digest(stream):
    value = hashlib.sha256()
    for block in iter(lambda: stream.read(1024 * 1024), b''):
        value.update(block)
    return value.hexdigest()


def verify(archive, tree):
    require(not tree.is_symlink() and tree.is_dir(), 'Source tree must be a real directory')
    require(not archive.is_symlink() and archive.is_file(), 'Source ZIP must be a regular file')
    with archive.open('rb') as af, zipfile.ZipFile(af) as z:
        infos = z.infolist()
        require(0 < len(infos) <= 10000 and sum(i.file_size for i in infos) <= 256_000_000,
                'Unexpected source archive size')
        expected, known_names, roots = {}, set(), set()
        for info in infos:
            name = info.filename
            member = PurePosixPath(name)
            require(len(member.parts) >= 2 and not member.is_absolute() and '..' not in member.parts
                    and '\\' not in name and ':' not in name and name == member.as_posix(),
                    'Unsafe or ambiguous member path')
            roots.add(member.parts[0])
            rel = PurePosixPath(*member.parts[1:]).as_posix()
            require(rel.casefold() not in known_names, 'Case-colliding or duplicate source path')
            known_names.add(rel.casefold())
            mode = info.external_attr >> 16
            require(stat.S_ISREG(mode) and stat.S_IMODE(mode) in (0o644, 0o755)
                    and info.file_size <= 16_000_000, 'Unexpected file type, mode, or size')
            with z.open(info) as src:
                expected[rel] = (info.file_size, stat.S_IMODE(mode), digest(src))
        require(len(roots) == 1 and all(re.fullmatch(r'OfflineBridge-[A-Za-z0-9][A-Za-z0-9._+-]*', r)
                for r in roots), 'Expected one versioned OfflineBridge source root')
        af.seek(0)
        archive_sha = digest(af)

    dirs = {p.as_posix() for rel in expected for p in PurePosixPath(rel).parents if str(p) != '.'}
    require(not (dirs & set(expected)), 'File/directory collision in source ZIP')
    found, total = set(), 0
    def fail_walk(error):
        raise ValueError('Cannot traverse complete source tree') from error
    for folder, dirnames, names in os.walk(tree, onerror=fail_walk, followlinks=False):
        for n in dirnames:
            f = Path(folder) / n
            rel = f.relative_to(tree).as_posix()
            require(not f.is_symlink() and rel in dirs, 'Extra or linked directory: ' + rel)
        for n in names:
            f = Path(folder) / n
            rel = f.relative_to(tree).as_posix()
            require(rel in expected, 'Extra file: ' + rel)
            size, mode, sha = expected[rel]
            fs = f.lstat()
            require(stat.S_ISREG(fs.st_mode) and fs.st_nlink == 1, 'Linked or special file: ' + rel)
            require(fs.st_size == size and stat.S_IMODE(fs.st_mode) == mode, 'Size or POSIX mode mismatch: ' + rel)
            with f.open('rb') as src:
                require(digest(src) == sha, 'Contents differ: ' + rel)
            found.add(rel)
            total += size
    require(found == set(expected), 'Source tree is missing archive files')
    manifest = hashlib.sha256()
    for rel, (size, mode, sha) in sorted(expected.items()):
        entry = json.dumps([rel, size, oct(mode), sha], ensure_ascii=True, separators=(',', ':'))
        manifest.update((entry + '\n').encode('ascii'))
    return {'schema': 'offlinebridge-source-concordance/v1', 'versionedRoot': next(iter(roots)),
            'sourceArchiveSha256': archive_sha, 'fileManifestSha256': manifest.hexdigest(),
            'fileCount': len(found), 'uncompressedBytes': total, 'posixModesAndFileBytesMatched': True,
            'unexpectedFilesOrDirectories': 0, 'scope': 'Exact source ZIP vs extracted input tree; not runtime testing.'}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--archive', required=True, type=Path)
    p.add_argument('--tree', required=True, type=Path)
    p.add_argument('--out', type=Path, help='Optional JSON proof; must be outside the source tree')
    args = p.parse_args()
    try:
        if args.out:
            require(not args.out.resolve().is_relative_to(args.tree.resolve()), 'Proof must be outside the source tree')
            require(not args.out.is_symlink() and args.out.resolve() != args.archive.resolve(), 'Refusing unsafe proof destination')
        result = json.dumps(verify(args.archive, args.tree), indent=2) + '\n'
        if args.out:
            args.out.write_text(result, encoding='utf-8')
        sys.stdout.write(result)
    except (OSError, ValueError, RuntimeError, zipfile.BadZipFile) as exc:
        p.exit(1, 'Source concordance failed: ' + str(exc) + '\n')


if __name__ == '__main__':
    main()
