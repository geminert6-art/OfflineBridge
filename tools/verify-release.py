#!/usr/bin/env python3
"""Inspect real packaged bytes. A passing report is packaging evidence, not a hardware/UI test."""
from __future__ import annotations
import argparse, collections, datetime, hashlib, json, os, re, shutil, struct, subprocess, sys, tempfile, zipfile
from pathlib import Path

def sha(p):
    d=hashlib.sha256()
    with p.open('rb') as f:
        for b in iter(lambda:f.read(1<<20),b''): d.update(b)
    return d.hexdigest()

def checked(ok,msg):
    if not ok: raise ValueError(msg)

def pe(path):
    b=path.read_bytes(); checked(b[:2]==b'MZ','Not an executable (MZ header)')
    off=struct.unpack_from('<I',b,0x3c)[0];checked(b[off:off+4]==b'PE\x00\x00','Invalid PE signature')
    machine,nsect=struct.unpack_from('<HH',b,off+4); optlen=struct.unpack_from('<H',b,off+20)[0];opt=off+24
    magic=struct.unpack_from('<H',b,opt)[0]; subsys=struct.unpack_from('<H',b,opt+68)[0]
    dirs=opt+(112 if magic==0x20b else 96); rrva,rsize=struct.unpack_from('<II',b,dirs+16)
    auth_offset,auth_size=struct.unpack_from('<II',b,dirs+32)
    secs=[]
    for i in range(nsect):
        it=opt+optlen+i*40; name=b[it:it+8].rstrip(b'\0').decode('ascii','replace')
        vlen,rva,size,pos=struct.unpack_from('<IIII',b,it+8);secs.append((rva,max(vlen,size),pos,name))
    def raw(r):
        for first,count,p,name in secs:
            if first<=r<first+count:return p+r-first
        raise ValueError(f'Unmapped PE resource address: {r}')
    contents={}
    if rrva:
        base=raw(rrva)
        def visit(offset,names,depth):
            checked(depth<6 and offset>=0 and offset+16<=rsize,'Bad resource directory')
            a,c=struct.unpack_from('<HH',b,base+offset+12);checked(a+c<=1024,'Bad PE resource count')
            for i in range(a+c):
                n,next_=struct.unpack_from('<II',b,base+offset+16+i*8);label=n if not n&0x80000000 else f'string@{n&0x7fffffff}'
                if next_&0x80000000:visit(next_&0x7fffffff,names+[label],depth+1)
                else:
                    ptr,sz=struct.unpack_from('<II',b,base+next_);checked(sz<=len(b),'Bad PE resource size')
                    at=raw(ptr);checked(at+sz<=len(b),'Truncated PE resource')
                    contents.setdefault(names[0] if names else label,[]).append(b[at:at+sz])
        visit(0,[],0)
    return dict(machine=machine,subsystem=subsys,magic=magic,resources=contents,authenticode_table_bytes=auth_size)

def no_private_build_paths(data):
    forbidden=[str(Path(v).resolve()).encode() for v in [os.environ.get('HOME',''),os.environ.get('OB_TOOLS',''),str(Path(__file__).resolve().parents[1])] if v and len(str(Path(v).resolve()))>5]
    checked(not any(x in data for x in forbidden),'Binary exposes a private checkout or build-environment path')
def elf(data,machine):
    no_private_build_paths(data)
    checked(data[:6]==b'\x7fELF\x02\x01','Expected ELF64 little-endian JNI library')
    checked(struct.unpack_from('<H',data,18)[0]==machine,'Wrong JNI ABI')
    phoff=struct.unpack_from('<Q',data,32)[0]; ents,num=struct.unpack_from('<HH',data,54); align=[]
    for i in range(num):
        at=phoff+i*ents
        if struct.unpack_from('<I',data,at)[0]==1:
            align.append(struct.unpack_from('<Q',data,at+48)[0])
    checked(align and all(a>=16384 for a in align),'Native library not compatible with 16-KiB Android pages')
    return min(align)

def verify_notices(data, expected):
    checked(data==expected, 'Package third-party notices differ from archived notice')
    for marker in (b'qrcode-generator 2.0.4', b'jsQR 1.4.0', b'Copyright (c) 2014 Tom Harwood',
                   b'Kazuhiko Arase', b'ZXing Core 3.5.3', b'NSIS 3.11', b'Android NDK r28c', b'LLVM Exceptions'):
        checked(marker in data, f'Missing runtime notice: {marker.decode()}')
def cmd(*xs):
    return subprocess.check_output([str(x) for x in xs],stderr=subprocess.STDOUT,text=True)

def inspect_source(path, expected_notice=None, expected_license=None):
    with zipfile.ZipFile(path) as z:
        checked(z.testzip() is None,'Corrupt source archive'); terms=set();count=0
        forbidden={'.git','.toolchain','.toolcache','node_modules','.gradle','.android','.aws','__pycache__'}
        for f in z.infolist():
            n=f.filename; p=Path(n); checked(not n.startswith(('/','\\')) and not re.match(r'^\w:',n) and '..' not in p.parts,'Unsafe archive path')
            checked('\\' not in n and n.lower() not in terms,'Ambiguous archive path');terms.add(n.lower())
            checked(not (forbidden&set(p.parts)),'Source archive contains private, cache or vendored working directory')
            checked(p.suffix.lower() not in {'.p12','.pfx','.jks','.keystore','.key','.log','.db-wal','.db-shm'},'Private key or transient state file in source archive')
            checked(not n.endswith(('/adbkey','/.sign.lock','/password')),'Secret-bearing path in source archive')
            if not f.is_dir():
                count+=1
                if f.file_size<16_000_000:
                    data=z.read(f)
                    checked(not re.search(br'-----BEGIN (?:[A-Z ]+ )?PRIVATE KEY-----\r?\n[A-Za-z0-9+/=\r\n]{80,}',data),'Embedded private key material in source archive')
        checked(any(n=='go.mod' or n.endswith('/go.mod') for n in terms),'Missing go.mod')
        def read_unique(suffix):
            names=[n for n in z.namelist() if n==suffix or n.endswith('/'+suffix)]
            checked(len(names)==1,'Expected exactly one '+suffix+' in source archive')
            return z.read(names[0])
        if expected_license is not None:checked(read_unique('LICENSE')==expected_license,'Source LICENSE differs from package inputs')
        if expected_notice is not None:verify_notices(read_unique('THIRD_PARTY_NOTICES.txt'),expected_notice)
        for required in ('README.md','go.sum','tools/build-windows.sh','tools/build-android.sh','tools/fetch-android-zxing.sh','platform/android/vendor/ZXING-LICENSE.txt','platform/android/vendor/ZXING-NOTICE.txt','platform/android/vendor/ZXING-PROVENANCE.txt','cmd/offlinebridge/testdata/process_smoke.py','qa/android/instrumentation/AndroidManifest.xml','qa/android/instrumentation/src/org/offlinebridge/app/qa/NativeSmoke.java','web/tests/browser_flows.py'):
            checked(any(n==required.lower() or n.endswith('/'+required.lower()) for n in terms),'Source missing '+required)
        checked(any(n=='license' or n.endswith('/license') for n in terms),'Missing LICENSE')
        checked(any(n.endswith('platform/android/app/src/main/androidmanifest.xml') for n in terms),'Missing Android platform source')
        return {'files':count,'size':path.stat().st_size,'sha256':sha(path)}

def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--dist',type=Path,default=Path('dist'));p.add_argument('--version',default='1.0.0-rc.1')
    p.add_argument('--target',choices=('all','windows','android'),default='all');p.add_argument('--sevenzip',default='');p.add_argument('--source-zip',type=Path);p.add_argument('--report',type=Path);p.add_argument('--checksums',type=Path)
    a=p.parse_args();d=a.dist.resolve();v=a.version
    source=Path(__file__).resolve().parents[1]; expected_notice=(source/'THIRD_PARTY_NOTICES.txt').read_bytes();expected_license=(source/'LICENSE').read_bytes()
    win=d/f'OfflineBridge-{v}-windows-x64.exe';setup=d/f'OfflineBridge-{v}-windows-x64-setup.exe';apk=d/f'OfflineBridge-{v}-android.apk'
    outcomes=[];files=([win,setup] if a.target=='windows' else [apk] if a.target=='android' else [win,setup,apk])+([a.source_zip] if a.source_zip else [])
    def run(name,func):
        try:
            info=func(); outcomes.append(dict(name=name,status='PASS',evidence=info))
        except Exception as e:
            outcomes.append(dict(name=name,status='FAIL',evidence=str(e)))
    def w():
        no_private_build_paths(win.read_bytes());obj=pe(win);r=obj['resources'];checked(obj['machine']==0x8664 and obj['subsystem']==2 and obj['magic']==0x20b,'Not native x64 PE GUI')
        checked({3,10,14,16,24}.issubset(r),'Missing icon/group, license, version or manifest resource'); man=b''.join(r[24]);checked(b'level="asInvoker"' in man,'Unexpected execution privileges')
        checked(v.encode('utf-16le') in b''.join(r[16]),'Version differs from filename')
        checked(expected_license in r[10], 'Portable executable lacks embedded project LICENSE')
        checked(expected_notice in r[10], 'Portable executable lacks embedded third-party notices')
        verify_notices(expected_notice,expected_notice)
        return {'sha256':sha(win),'bytes':win.stat().st_size,'icon_entries':len(r[3]),'authenticode_table_bytes':obj['authenticode_table_bytes'],'execution':'asInvoker'}
    def s():
        obj=pe(setup);checked(obj['machine'] in (0x14c,0x8664),'Bad installer type')
        seven=a.sevenzip or next((shutil.which(x) for x in ['7zz','7z','7za'] if shutil.which(x)),None)
        checked(seven,'7-Zip needed for payload parity')
        with tempfile.TemporaryDirectory() as tmp:
            cmd(seven,'x','-y',f'-o{tmp}',setup,'OfflineBridge.exe','LICENSE.txt','NOTICE.txt')
            inner=Path(tmp)/'OfflineBridge.exe';checked(sha(inner)==sha(win),'Embedded executable differs from portable build')
            checked((Path(tmp)/'LICENSE.txt').read_bytes()==expected_license,'Installer license differs from source')
            verify_notices((Path(tmp)/'NOTICE.txt').read_bytes(),expected_notice)
        return {'sha256':sha(setup),'bytes':setup.stat().st_size,'embedded_exe_sha256':sha(win),'authenticode_table_bytes':obj['authenticode_table_bytes']}
    def android():
        with zipfile.ZipFile(apk) as z:
            checked(z.testzip() is None,'Corrupt APK'); names=z.namelist();checked(len(names)==len(set(names)),'Duplicate APK entry')
            checked(z.read('classes.dex')[:4]==b'dex\n','Invalid DEX')
            dex=[z.read(n) for n in names if re.fullmatch(r'classes(?:[0-9]+)?\.dex',n)]
            checked(any(b'Lcom/google/zxing/qrcode/QRCodeReader;' in d for d in dex),'Missing locked native QR decoder')
            checked(z.getinfo('assets/offlinebridge-notices/THIRD_PARTY_NOTICES.txt').file_size>1000,'No third-party notices')
            checked(z.read('assets/offlinebridge-notices/LICENSE.txt')==expected_license,'APK license differs from source')
            verify_notices(z.read('assets/offlinebridge-notices/THIRD_PARTY_NOTICES.txt'),expected_notice)
            aligns={}
            for abi,m in [('arm64-v8a',183),('x86_64',62)]:
                f=z.getinfo(f'lib/{abi}/libgojni.so');checked(f.compress_type==zipfile.ZIP_STORED,'JNI library must be stored uncompressed')
                data=z.read(f);aligns[abi]=elf(data,m)
                with tempfile.TemporaryDirectory() as td:
                    native=Path(td)/'libgojni.so';native.write_bytes(data)
                    metadata=cmd('go','version','-m',native)
                    for line in metadata.splitlines():
                        item=line.strip().split('	')
                        if item[0]=='=>' and len(item)>1 and item[1].startswith('/'):
                            checked(re.fullmatch(r'/tmp/offlinebridge-android\.[A-Za-z0-9]+/source',item[1]),'Unexpected absolute module replacement path in native binary')
        signs=cmd('apksigner','verify','--verbose','--print-certs','--min-sdk-version','26',apk)
        for k in ['v2','v3']:checked(re.search(r'Verified using '+k+r' scheme[^\n]+: true',signs),'Missing '+k+' signature')
        cert=re.search(r'Signer #1 certificate SHA-256 digest:\s*([0-9a-f]+)',signs).group(1)
        cmd('zipalign','-c','-P','16','4',apk)
        info=cmd('aapt','dump','badging',apk);checked("package: name='org.offlinebridge.app'" in info and "versionName='"+v+"'" in info,'Unexpected Android package/version')
        checked("sdkVersion:'26'" in info and "targetSdkVersion:'36'" in info,'Unexpected Android SDK targets')
        forbidden={'android.permission.MANAGE_EXTERNAL_STORAGE','android.permission.READ_EXTERNAL_STORAGE','android.permission.WRITE_EXTERNAL_STORAGE','android.permission.REQUEST_INSTALL_PACKAGES','android.permission.QUERY_ALL_PACKAGES','android.permission.CAMERA','android.permission.RECORD_AUDIO','android.permission.READ_CONTACTS','android.permission.ACCESS_FINE_LOCATION','android.permission.ACCESS_COARSE_LOCATION','android.permission.READ_MEDIA_IMAGES','android.permission.READ_MEDIA_VIDEO','android.permission.READ_MEDIA_AUDIO','android.permission.RECEIVE_BOOT_COMPLETED','android.permission.READ_PHONE_STATE'}
        checked(not any(q in info for q in forbidden),'Unexpected broad Android permissions')
        checked("launchable-activity: name='org.offlinebridge.app.MainActivity'" in info,'Missing launcher activity')
        manifest=cmd('aapt','dump','xmltree',apk,'AndroidManifest.xml');app=manifest.split('E: application',1)[1]
        for attr in ('debuggable','allowBackup','usesCleartextTraffic'):
            checked(re.search(r'A: android:'+attr+r'\([^)]*\)=\(type 0x12\)0x0\b',app),'Unexpected Android '+attr+' setting')
        for kind,cls in [('provider','.CaptureProvider'),('service','.BridgeService')]:
            section=app.split('E: '+kind,1)[1].split('\n      E:',1)[0]
            checked('="'+cls+'"' in section and re.search(r'A: android:exported\([^)]*\)=\(type 0x12\)0x0\b',section),'Unexpected exported Android '+kind)
        for action in ('android.intent.action.SEND','android.intent.action.SEND_MULTIPLE'):
            checked('="'+action+'"' in manifest,'Missing Android explicitly reviewed share entry')
        network=cmd('aapt','dump','xmltree',apk,'res/xml/network_security_config.xml')
        checked(re.findall(r'C: "([^\"]+)"',network)==['127.0.0.1'] and re.search(r'E: base-config[^\n]*\n\s*A: cleartextTrafficPermitted=\(type 0x12\)0x0\b',network),'Android cleartext scope not restricted to loopback')
        return {'sha256':sha(apk),'bytes':apk.stat().st_size,'certificate_sha256':cert,'signatures':['v2','v3'],'minimum_elf_load_alignment':aligns,'zip_alignment':16384,'native_qr':'ZXing Core 3.5.3 DEX present','android_privacy_manifest':'no broad storage/camera/location/media or boot permissions; private provider/service, nondebuggable, backup off, loopback cleartext only'}
    if a.target in ('all','windows'):
        run('Windows native PE, manifest and licenses',w);run('Windows setup extraction and payload parity',s)
    if a.target in ('all','android'):
        run('Signed Android package, ABI, content and alignment',android)
    if a.source_zip:run('Source archive integrity, notice consistency and private-material exclusion',lambda:inspect_source(a.source_zip,expected_notice,expected_license))
    ok=all(x['status']=='PASS' for x in outcomes);report={'generated_utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'release':v,'target':a.target,'selected_packaging_checks_passed':ok,'all_packaging_checks_passed':ok and a.target=='all' and a.source_zip is not None,
        'scope':'Artifact structure and signatures only; does not verify runtime, real hardware, or release readiness.','checks':outcomes}
    if a.report:a.report.parent.mkdir(parents=True,exist_ok=True);a.report.write_text(json.dumps(report,indent=2)+'\n')
    if a.checksums and ok:a.checksums.write_text(''.join(f'{sha(f)}  {f.name}\n' for f in files))
    print(json.dumps(report,indent=2))
    return 0 if ok else 1
if __name__=='__main__':sys.exit(main())
