#!/usr/bin/env python3
"""Generate .rsrc COFF for the temporary staged Windows main package."""
import argparse,json,os,re,shutil,subprocess
from pathlib import Path
p=argparse.ArgumentParser();p.add_argument('version');p.add_argument('tempdir',type=Path);p.add_argument('mainpkg',type=Path)
a=p.parse_args();v=a.version;match=re.fullmatch(r'(\d+)\.(\d+)\.(\d+)(?:[-+][0-9A-Za-z.\-+]+)?',v)
if not match or any(int(i)>65535 for i in match.groups()):raise SystemExit('Invalid Windows version')
w=a.tempdir.resolve();w.mkdir(exist_ok=True)
root=Path(__file__).resolve().parents[1]; src=root/'platform/windows'; windres=shutil.which('x86_64-w64-mingw32-windres')
if not windres:raise SystemExit('Install binutils-mingw-w64-x86-64 (windres); see tools/BUILD.md.')
for f in ('OfflineBridge.ico','OfflineBridge.manifest'):shutil.copyfile(src/f,w/f)
shutil.copyfile(root/'LICENSE',w/'LICENSE.txt')
shutil.copyfile(root/'THIRD_PARTY_NOTICES.txt',w/'THIRD_PARTY_NOTICES.txt')
rc=(src/'resources.rc.in').read_text().replace('@TUPLE@',','.join([*match.groups(),'0'])).replace('@VERSION@',v)
(w/'resources.rc').write_text(rc)
# No Windows headers/macros needed. Use the installed, native C preprocessor.
subprocess.run([windres,'--target','pe-x86-64','--preprocessor','cpp','--preprocessor-arg=-P','-I',str(w),'-O','coff','-i','resources.rc','-o','resource.syso'],check=True,cwd=w)
a.mainpkg.mkdir(parents=True,exist_ok=True)
shutil.copy2(w/'resource.syso',a.mainpkg/'offlinebridge_brand_windows_amd64.syso')
