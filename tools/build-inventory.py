#!/usr/bin/env python3
"""Create an auditable runtime/build inventory from actual package bytes.
No online scan, telemetry, secret key data, absolute filesystem paths or claimed CVE verdict.
"""
from __future__ import annotations
import argparse,datetime,hashlib,json,re,subprocess,tempfile,zipfile
from collections import defaultdict
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def sha(f):
    with f.open('rb') as stream:return hashlib.file_digest(stream,'sha256').hexdigest()
def sha_data(data):return hashlib.sha256(data).hexdigest()
def metadata(path):
    t=subprocess.check_output(['go','version','-m',str(path)],text=True)
    version=t.splitlines()[0].rsplit(': ',1)[-1]
    deps=[];settings={}
    for line in t.splitlines()[1:]:
        v=line.strip().split('\t')
        if len(v)>=3 and v[0]=='dep' and v[1]!='offlinebridge':
            if not re.fullmatch(r'[A-Za-z0-9./_-]+',v[1]) or not re.fullmatch(r'[A-Za-z0-9.+_-]+',v[2]):raise ValueError('Unexpected runtime module metadata')
            item={'module':v[1],'version':v[2]}
            if len(v)>3 and re.fullmatch(r'h1:[A-Za-z0-9+/=]+',v[3]):item['goModuleChecksum']=v[3]
            deps.append(item)
        elif len(v)>=2 and v[0]=='build':
            kv=v[1].split('=',1)
            if len(kv)==2 and kv[0] in ('-buildmode','-compiler','-trimpath','CGO_ENABLED','GOARCH','GOOS','GOAMD64','GOARM64'):settings[kv[0]]=kv[1]
    return version,deps,settings
def inventory(dist,version):
    paths={'windows-x64':dist/f'OfflineBridge-{version}-windows-x64.exe',
           'windows-setup':dist/f'OfflineBridge-{version}-windows-x64-setup.exe',
           'android':dist/f'OfflineBridge-{version}-android.apk'}
    if not all(f.is_file() for f in paths.values()):raise SystemExit('Build all packages before generating runtime inventory')
    components=defaultdict(lambda:dict(targets=set()))
    gos={}
    def collect(p,target):
        v,deps,settings=metadata(p)
        if settings.get('GOOS') not in ('android','windows') or settings.get('-trimpath')!='true':
            raise ValueError('Unexpected target or missing path-trimming')
        gos[target]={'version':v,'settings':settings}
        for dep in deps:
            key=(dep['module'],dep['version']);c=components[key];c.update(dep);c['targets'].add(target)
    collect(paths['windows-x64'],'windows-x64')
    with zipfile.ZipFile(paths['android']) as z,tempfile.TemporaryDirectory() as td:
        for abi in ('arm64-v8a','x86_64'):
            f=Path(td)/'libgojni.so';f.write_bytes(z.read(f'lib/{abi}/libgojni.so'));collect(f,'android-'+abi)
    compiled=[]
    for key,c in sorted(components.items()):
        c['targets']=sorted(c['targets']);compiled.append(c)
    web=[]
    for n,file,v,lic,orig in [
        ('qrcode-generator','qrcode.mjs','2.0.4','MIT','https://github.com/kazuhikoarase/qrcode-generator'),
        ('jsQR','jsqr.js','1.4.0','Apache-2.0','https://github.com/cozmo/jsQR')]:
        p=ROOT/'web/assets/vendor'/file;web.append({'name':n,'version':v,'license':lic,'source':orig,'sha256':sha(p),'targets':['windows-x64','android-arm64-v8a','android-x86_64']})
    locked=json.loads((ROOT/'tools/toolchains-linux-x64.json').read_text())
    artifacts=[{'name':p.name,'bytes':p.stat().st_size,'sha256':sha(p)} for label,p in paths.items()]
    return {'schema':'offlinebridge-release-inventory/v1','product':'OfflineBridge','version':version,
            'scope':'Observed Go runtime/module metadata in actual executables, explicitly vendored web assets, pinned Android Java QR runtime and installer/runtime tooling. Not a CVE audit and not certification.',
            'artifacts':artifacts,'goRuntimeBuilds':gos,'compiledGoDependencies':compiled,'embeddedWebDependencies':web,
            'installerRuntime':{'maker':'NSIS','version':'3.11','licenseNotices':'THIRD_PARTY_NOTICES.txt','target':'windows-setup'},
            'androidSystemRequirements':['Android API 26+','System WebView optional for full workspace; native mode default','OS-provided libc, liblog, libandroid and libdl; not bundled'],
            'androidJavaDependencies':[{'module':'com.google.zxing:core','version':'3.5.3','license':'Apache-2.0','artifactSha256':'8d8064c1636fdaef7189dd9055c7d59950a8940a12f2293956446ec3c109fd82','source':'https://github.com/zxing/zxing/tree/zxing-3.5.3','targets':['android-arm64-v8a','android-x86_64']}],
            'buildToolArchiveLocks':locked['archives'],'projectLicense':{'identifier':'Apache-2.0','sha256':sha(ROOT/'LICENSE')},
            'thirdPartyNoticesSha256':sha(ROOT/'THIRD_PARTY_NOTICES.txt')}
def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--dist',type=Path,default=ROOT/'dist');p.add_argument('--version',default='1.0.0-rc.1');p.add_argument('--out',required=True,type=Path)
    a=p.parse_args();result=inventory(a.dist.resolve(),a.version);a.out.parent.mkdir(parents=True,exist_ok=True);a.out.write_text(json.dumps(result,indent=2)+'\n');print(f'{a.out.name}: {len(result["compiledGoDependencies"])} compiled module components, {len(result["embeddedWebDependencies"])} pinned UI components, {len(result["artifacts"])} actual artifacts')
if __name__=='__main__':main()
