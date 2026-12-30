#!/usr/bin/env python3
"""Refresh redistributable notices from pinned modules/SDK. Requires tools/cloud-env.sh."""
import argparse, json, os, subprocess
from collections import defaultdict
from pathlib import Path
root=Path(__file__).resolve().parents[1]
parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('--output',type=Path,default=root/'THIRD_PARTY_NOTICES.txt')
args=parser.parse_args()
def out(*cmd):
    return subprocess.check_output(cmd,text=True,cwd=root).strip()
goroot=Path(out('go','env','GOROOT'))
gp=Path(out('go','env','GOMODCACHE'))
catalog=defaultdict(list)
def add(name,path):
    catalog[path.read_text(encoding='utf-8').strip()].append(name)
add('Go runtime and standard library — https://go.dev (BSD-3-Clause)',goroot/'LICENSE')
add('Go runtime and standard library — additional patent grant',goroot/'PATENTS')
# Conservative inclusion for the standard library's vendored packages.
for p in sorted((goroot/'src/vendor').rglob('*')):
    if p.is_file() and p.name in ('LICENSE','PATENTS'):
        add('Go bundled '+str(p.relative_to(goroot/'src/vendor')),p)
# Include all pinned Go module licenses, including build-time mobile glue; SBOM records runtime membership separately.
modules=out('go','list','-m','-f','{{if not .Main}}{{.Path}}@{{.Version}}{{end}}','all').splitlines()
for m in sorted(x for x in modules if x.strip()):
    meta=json.loads(out('go','mod','download','-json',m))
    d=Path(meta['Dir']); files=[f for f in d.iterdir() if f.is_file() and f.name.upper().split('.')[0] in ('LICENSE','COPYING','PATENTS','NOTICE')]
    if not files and m.split('@',1)[0].startswith('golang.org/x/tools/'):
        # The two deprecated Go tools submodules contain no separate license file.
        _,_,ver=m.partition('@')
        toolsdir=next((v for v in modules if v.startswith('golang.org/x/tools@')),None)
        if toolsdir: files=[Path(json.loads(out('go','mod','download','-json',toolsdir))['Dir'])/'LICENSE']
    if not files:raise SystemExit(f'Review license manually: {m}')
    for f in sorted(files):add(m+' — '+f.name,f)
# The self-contained UI embeds these exact offline JS bundles and notices on both platforms.
vendor=root/'web/assets/vendor'
for label,filename in [
    ('Web QR components provenance — verified distribution versions and integrity', 'NOTICE.txt'),
    ('qrcode-generator 2.0.4 (MIT; Kazuhiko Arase)', 'QR-LICENSE.txt'),
    ('jsQR 1.4.0 (Apache-2.0; jsQR contributors)', 'JSQR-LICENSE.txt'),
]:
    add(label,vendor/filename)

# Android native offline QR runtime and exact provenance.
vendor=root/'platform/android/vendor'
for label,filename in [
    ('ZXing Core 3.5.3 (Android only) — verified artifact provenance and integrity', 'ZXING-PROVENANCE.txt'),
    ('ZXing Core 3.5.3 (Apache-2.0; ZXing authors)', 'ZXING-LICENSE.txt'),
    ('ZXing upstream notice (conservative inclusion of all upstream attributions)', 'ZXING-NOTICE.txt'),
]:
    add(label,vendor/filename)

# NSIS's linked installer stub/plugins aren't Go modules. Preserve the exact license/copyright document of
# the known pinned Debian build; includes some NSIS components not used by OfflineBridge.
nsis=Path(os.environ.get('OB_NSIS_COPYRIGHT',root/'.toolchain/nsis/usr/share/doc/nsis/copyright'))
if not nsis.exists():raise SystemExit('Supply the NSIS license inventory via OB_NSIS_COPYRIGHT.')
add('NSIS 3.11 (installer only) — complete Debian upstream notices, including unused optional components',nsis)
# JNI compilation may incorporate small C runtime/compiler-rt objects from the NDK.
# Include the official NDK and LLVM notices conservatively; compilers/SDKs do not ship.
ndk=Path(os.environ.get('ANDROID_NDK_HOME',root/'.toolchain/android-sdk/ndk/28.2.13676358'))
add('Android NDK r28c (Android JNI native runtime fragments; conservative official NDK notice)',ndk/'NOTICE')
add('LLVM Android native toolchain (Android JNI startup/compiler runtime; conservative upstream notices)',ndk/'toolchains/llvm/prebuilt/linux-x86_64/NOTICE')
sections=['OfflineBridge — third-party notices\n\nThese are the license/patent notices of the Go runtime, pinned modules, self-contained UI libraries, Android native runtime fragments and Windows installer tooling. Some listed modules or tool components are only used while building and are not redistributed as complete packages. OfflineBridge source itself uses the LICENSE in this distribution. No affiliation or endorsement implied.\n']
for txt,names in catalog.items():
    sections.append('\n'+'='*72+'\n'+'\n'.join(names)+'\n'+'='*72+'\n\n'+txt+'\n')
args.output.write_text(''.join(sections),encoding='utf-8')
print('Wrote',args.output,len(catalog),'unique notices')
