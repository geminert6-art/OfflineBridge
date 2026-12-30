#!/usr/bin/env python3
"""Install verified, pinned build tools under .toolchain on Linux x86-64.
No sudo, system package installation, profile edits, signing keys, or product launch.
Requires curl, tar, unzip and dpkg-deb. Review toolchains-linux-x64.json first.
"""
from __future__ import annotations
import argparse, concurrent.futures, hashlib, json, os, platform, shutil, subprocess, tempfile
from pathlib import Path

BASE = Path(__file__).resolve().parents[1]
LOCK = json.loads((BASE/'tools'/'toolchains-linux-x64.json').read_text())
FILES = BASE/'.toolchain'
CACHE = FILES/'downloads'

def digest(file: Path) -> str:
    obj = hashlib.sha256()
    with file.open('rb') as f:
        for block in iter(lambda: f.read(1<<20), b''):
            obj.update(block)
    return obj.hexdigest()

def install(record: dict) -> None:
    name, filename = record['name'], record['file']
    dest = FILES/record['dest']
    marker = FILES/'installed'/f'{name}.sha256'
    sha = record['sha256']
    if marker.is_file() and marker.read_text().strip() == sha and dest.is_dir():
        print(f'Already installed: {name}', flush=True); return
    archive = CACHE/filename
    if archive.is_file() and (archive.stat().st_size != record['bytes'] or digest(archive) != sha):
        raise SystemExit(f'Remove corrupted cached download and retry: {archive}')
    if not archive.exists():
        print(f'Downloading {name} ({record["bytes"]//1_000_000} MB)', flush=True)
        part = archive.with_suffix(archive.suffix+'.part')
        subprocess.run(['curl','-fLsS','--retry','2','--max-time','900','--proto','=https',
                        '--proto-redir','=https',record['url'],'-o',str(part)],check=True)
        if part.stat().st_size != record['bytes'] or digest(part) != sha:
            raise SystemExit(f'Verification failed: {name}; downloaded file is not installed')
        part.replace(archive)
    with tempfile.TemporaryDirectory(dir=FILES,prefix='extract-') as tmp_s:
        tmp = Path(tmp_s)
        fmt = record['format']
        if fmt == 'zip': subprocess.run(['unzip','-q',str(archive),'-d',str(tmp)],check=True)
        elif fmt == 'tgz': subprocess.run(['tar','-xzf',str(archive),'-C',str(tmp)],check=True)
        elif fmt == 'deb':
            dest.mkdir(parents=True, exist_ok=True)
            subprocess.run(['dpkg-deb','-x',str(archive),str(dest)],check=True)
        else: raise SystemExit('Unknown archive format')
        if fmt != 'deb':
            subs = [e for e in tmp.iterdir() if e.name != '__MACOSX']
            if len(subs) != 1 or not subs[0].is_dir(): raise SystemExit(f'Unexpected archive layout: {name}')
            # Do not replace an existing unrecognized tool installation.
            if dest.exists():
                raise SystemExit(f'Unmanaged directory already exists: {dest}. Set up from a clean checkout or configure PATH manually.')
            dest.parent.mkdir(parents=True,exist_ok=True)
            subs[0].rename(dest)
    marker.write_text(sha+'\n')
    print(f'Installed {name}', flush=True)

def main() -> None:
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--platform',choices=('windows','android','all'),default='all')
    p.add_argument('--print-lock',action='store_true',help='Print pinned URLs and checksums without downloading')
    args=p.parse_args()
    if args.print_lock:
        print(json.dumps(LOCK,indent=2)); return
    if platform.system()!='Linux' or platform.machine() not in ('x86_64','AMD64'):
        raise SystemExit('Bootstrap supports Linux x86-64 (including WSL2). See tools/BUILD.md for manual setup.')
    required=['curl','tar','unzip','dpkg-deb']
    for exe in required:
        if not shutil.which(exe): raise SystemExit(f'Install prerequisite: {exe}')
    CACHE.mkdir(parents=True,exist_ok=True);(FILES/'installed').mkdir(exist_ok=True)
    by_group={'windows':{'go','nsis','nsis-common','windres'},'android':{'go','jdk','android-platform','android-build-tools','android-platform-tools','android-ndk'}}
    chosen=by_group.get(args.platform,by_group['windows']|by_group['android'])
    # nsis and nsis-common overlap a directory; extract the .deb pair serially.
    records=[r for r in LOCK['archives'] if r['name'] in chosen]
    parallel=[r for r in records if r['format']!='deb']
    with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool: list(pool.map(install,parallel))
    for r in records:
        if r['format']=='deb': install(r)
    if args.platform in ('android','all'):
        env={**os.environ,'GOPATH':str(FILES/'gopath'),'GOCACHE':str(FILES/'gocache'),'GOTOOLCHAIN':'local'}
        env['PATH']=str(FILES/'go'/'bin')+':'+env['PATH']
        ver=LOCK['xMobile']
        subprocess.run([str(FILES/'go'/'bin'/'go'),'install',f'golang.org/x/mobile/cmd/gomobile@{ver}',f'golang.org/x/mobile/cmd/gobind@{ver}'],
                       check=True,env=env,cwd=BASE)
    print('Ready. Read tools/BUILD.md; source tools/cloud-env.sh before building.')

if __name__ == '__main__': main()
