#!/usr/bin/env python3
"""Create an allowlisted, deterministic, source-only OfflineBridge archive.
No build cache, operational data, raw logs, reports with live invites, signing credentials,
unpublished working notes or memory snapshots are included. Does not upload anything.
"""
from __future__ import annotations
import argparse,hashlib,os,re,stat,tempfile,zipfile
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
EXACT={'README.md','PRIVACY.md','.github/PULL_REQUEST_TEMPLATE.md','LICENSE','NOTICE','THIRD_PARTY_NOTICES.txt','SECURITY.md','CONTRIBUTING.md','CODE_OF_CONDUCT.md','CHANGELOG.md','RELEASE_NOTES.md','REFERENCES.md','go.mod','go.sum','.gitignore','.gitattributes','Makefile','web/.prettierrc.json'}
ALLOW={'.github/workflows':{'.yml','.yaml'},'.github/ISSUE_TEMPLATE':{'.yml','.yaml','.md'},'cmd':{'.go','.py'},'internal':{'.go','.sql','.json','.txt'},'mobile':{'.go'},
       'web':{'.css','.html','.js','.mjs','.go','.py','.md','.svg','.png','.webp','.ico','.json','.txt','.woff2'},
       'platform':{'.go','.sh','.ps1','.cmd','.java','.kt','.kts','.xml','.png','.webp','.ico','.svg','.gradle','.properties','.c','.h','.nsi','.in','.manifest','.txt','.md'},
       'tools':{'.py','.sh','.go','.json','.md','.ps1','.cmd'},'docs':{'.md','.svg','.txt','.png','.webp','.html','.css'},'qa':{'.md','.py','.sh','.js','.mjs','.go','.ps1','.java','.xml'}}
# Explicitly reviewed neutral documentation derivatives for the recovered guide.
# Native derivatives are individually named and must be reviewed before adding.
DOC_IMAGES={'docs/media/desktop-cloud-browser.png','docs/media/mobile-cloud-browser.png',
 'docs/media/screens/desk.webp','docs/media/screens/draft.webp','docs/media/screens/preview.webp',
 'docs/media/screens/transfer.webp',
 'docs/media/screens/scope.webp','docs/media/screens/recovery-consent.webp',
 'docs/media/screens/native-incoming.webp','docs/media/screens/native-export.webp','docs/media/screens/native-mode.webp'}
EXCLUDED={'.git','.toolchain','.toolcache','.venv','__pycache__','node_modules','.gradle','secrets','private','evidence','raw','captures','screenshots','artifacts','out','dist','generated','reports','test-results'}
def want(p):
 r=p.relative_to(ROOT);key=r.as_posix()
 if key in EXACT:return True
 if len(r.parts)>=6 and r.parts[0]=='internal' and r.parts[-4:-2]==('testdata','fuzz') and r.parts[-2].startswith('Fuzz') and re.fullmatch(r'[0-9a-f]{16,64}',p.name):
  try:
   return p.is_file() and not p.is_symlink() and p.stat().st_size<=65536 and p.read_bytes().startswith(b'go test fuzz v1\n')
  except OSError:return False
 if key.startswith('docs/') and p.suffix.lower() in {'.png','.webp','.jpg','.jpeg'} and key not in DOC_IMAGES:return False
 # Operational exact-runtime test runs are private evidence, not reusable source.
 if re.match(r"qa/android/r[0-9]+-exact-runtime/",key):return False
 # Raw Android UI hierarchy evidence is not source. Only instrumentation XML ships.
 if key.startswith('qa/android/') and p.suffix.lower()=='.xml' and not key.startswith('qa/android/instrumentation/'):return False
 for prefix,ext in ALLOW.items():
  if key.startswith(prefix+'/'):
   parts=r.parts[len(Path(prefix).parts):]
   return (not any(x.startswith('.') or x.lower() in EXCLUDED for x in parts) and p.suffix.lower() in ext and
           not any(s in p.name.lower() for s in ('keystore.','keyring.','passwords.','identity.pem','adbkey','local.properties','session.token')))
 return False
def main():
 parser=argparse.ArgumentParser(description=__doc__);parser.add_argument('--out',type=Path,default=ROOT/'dist'/'OfflineBridge-1.0.0-rc.1-source.zip');parser.add_argument('--version',default='1.0.0-rc.1')
 a=parser.parse_args(); checked=re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._+-]*',a.version)
 if not checked:raise SystemExit('Unsafe version')
 candidates=[ROOT/name for name in EXACT if (ROOT/name).is_file()]
 for pref in ALLOW:
  base=ROOT/pref
  if not base.is_dir():continue
  for cur,dirs,files in os.walk(base,followlinks=False):
   dirs[:]=[v for v in dirs if not v.startswith('.') and v.lower() not in EXCLUDED and not (Path(cur)/v).is_symlink()]
   candidates.extend(Path(cur)/n for n in files if want(Path(cur)/n))
 wanted=sorted(set(candidates),key=lambda p:p.relative_to(ROOT).as_posix().encode('utf-8'))
 required={'LICENSE','README.md','THIRD_PARTY_NOTICES.txt','go.mod','go.sum','tools/build-windows.sh','tools/build-android.sh','tools/fetch-android-zxing.sh','platform/android/vendor/ZXING-LICENSE.txt','platform/android/vendor/ZXING-NOTICE.txt','platform/android/vendor/ZXING-PROVENANCE.txt','platform/android/app/src/main/AndroidManifest.xml','cmd/offlinebridge/testdata/process_smoke.py','cmd/offlinebridge/testdata/transfer_shutdown_smoke.py','qa/android/instrumentation/AndroidManifest.xml','qa/android/instrumentation/src/org/offlinebridge/app/qa/NativeSmoke.java','web/tests/browser_flows.py','web/assets/vendor/NOTICE.txt','web/assets/vendor/JSQR-LICENSE.txt','web/assets/vendor/QR-LICENSE.txt','docs/RELEASING.md','tools/package-sbom.py','tools/spdx-schema.lock.json','qa/packaging/test_spdx_exporter.py'}
 names={p.relative_to(ROOT).as_posix() for p in wanted}
 if 'docs/media/quickstart.html' in names:
  html=(ROOT/'docs/media/quickstart.html').read_text(encoding='utf-8')
  required|={'docs/media/'+v for v in re.findall(r'screens/[A-Za-z0-9_.-]+\.(?:webp|png)',html)}
 miss=required-names
 if miss:raise SystemExit('Source incomplete: '+', '.join(sorted(miss)))
 dest=a.out.resolve();dest.parent.mkdir(parents=True,exist_ok=True)
 with tempfile.NamedTemporaryFile(dir=dest.parent,prefix='.source-',delete=False) as temp: tmp=Path(temp.name)
 try:
  with zipfile.ZipFile(tmp,'w',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
   for p in wanted:
    if p.is_symlink() or not p.is_file():raise SystemExit(f'Refusing non-regular input: {p.name}')
    b=p.read_bytes()
    if p.stat().st_size>16_000_000 or re.search(br'-----BEGIN (?:[A-Z ]+ )?PRIVATE KEY-----\r?\n[A-Za-z0-9+/=\r\n]{80,}',b):
     raise SystemExit(f'Review unusually large input or suspected private key: {p.name}')
    rel=p.relative_to(ROOT).as_posix();name='OfflineBridge-'+a.version+'/'+rel
    info=zipfile.ZipInfo(name,(1980,1,1,0,0,0));info.create_system=3;info.compress_type=zipfile.ZIP_DEFLATED
    exe=p.suffix=='.sh' or b.startswith(b'#!'); info.external_attr=(stat.S_IFREG|(0o755 if exe else 0o644))<<16
    z.writestr(info,b,compresslevel=9)
  with zipfile.ZipFile(tmp) as z:
   if z.testzip():raise SystemExit('Written archive failed CRC validation')
  tmp.chmod(0o644);tmp.replace(dest)
 finally:tmp.unlink(missing_ok=True)
 print(f'{dest.name}: {len(wanted)} source files, {dest.stat().st_size} bytes, sha256 {hashlib.sha256(dest.read_bytes()).hexdigest()}')
if __name__=='__main__':main()
