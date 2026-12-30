#!/usr/bin/env python3
"""Stage only main-module build inputs for the chosen Go target, plus embedded assets.
This keeps generated Windows .syso resources out of a developer's working tree.
Android builds stage the same target inputs before gomobile records its local module
replacement path; no private checkout path enters native build metadata.
"""
import argparse,json,pathlib,shutil,subprocess
p=argparse.ArgumentParser();p.add_argument('package');p.add_argument('destination',type=pathlib.Path);p.add_argument('--root',type=pathlib.Path,default=pathlib.Path.cwd());p.add_argument('--library',action='store_true',help='Allow a non-main target package')
a=p.parse_args(); src=a.root.resolve(); dst=a.destination.resolve(); dst.mkdir(parents=True,exist_ok=True)
def copy(path):
    p=(src/path).resolve(strict=True)
    if not p.is_relative_to(src):raise SystemExit(f'Source outside module: {path}')
    target=dst/path; target.parent.mkdir(parents=True,exist_ok=True);shutil.copy2(p,target)
for filename in ('go.mod','go.sum'):
    if (src/filename).is_file():copy(pathlib.Path(filename))
data=subprocess.check_output(['go','list','-buildvcs=false','-mod=readonly','-deps','-json',a.package],cwd=src,text=True)
decoder=json.JSONDecoder();pos=0;seen=set();main=None
while pos<len(data):
    while pos<len(data) and data[pos].isspace():pos+=1
    if pos==len(data):break
    pkg,end=decoder.raw_decode(data,pos);pos=end
    if not pkg.get('Module',{}).get('Main'):continue
    d=pathlib.Path(pkg['Dir']).resolve().relative_to(src)
    if (a.library or pkg.get('Name')=='main') and not pkg.get('DepOnly'):main=d
    for name in ('GoFiles','CgoFiles','SFiles','CFiles','CXXFiles','HFiles','MFiles','FFiles','SwigFiles','SwigCXXFiles','SysoFiles','EmbedFiles'):
        for f in pkg.get(name,[]):
            rel=d/f
            if rel not in seen:copy(rel);seen.add(rel)
if main is None:raise SystemExit('Expected a single target Go package')
print(main.as_posix())
