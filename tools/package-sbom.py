#!/usr/bin/env python3
"""Generate SPDX 2.3 and a release manifest only from independently verified package bytes.
No network/publish, private paths, signer keys, raw runtime evidence or vulnerability claims.
"""
import argparse,datetime,hashlib,json,re,stat,subprocess,tempfile,uuid,zipfile
from pathlib import Path,PurePosixPath
from urllib.parse import quote,urlsplit
HERE=Path(__file__).resolve().parent
SCHEMA_LOCK=json.loads((HERE/'spdx-schema.lock.json').read_text())
HEX=re.compile(r'^[a-f0-9]{64}$')
SAFE_FILE=re.compile(r'^[A-Za-z0-9][A-Za-z0-9_.+-]{0,159}$')
GO_LICENSES={'github.com/skip2/go-qrcode':('MIT','Copyright (c) 2014 Tom Harwood'),
             'golang.org/x/mobile':('BSD-3-Clause','Copyright 2009 The Go Authors.'),
             'golang.org/x/sys':('BSD-3-Clause','Copyright 2009 The Go Authors.'),
             'golang.org/x/text':('BSD-3-Clause','Copyright 2009 The Go Authors.')}
WEB={'qrcode-generator':('2.0.4','MIT','qrcode.mjs'),
     'jsQR':('1.4.0','Apache-2.0','jsqr.js')}
ZXING=('com.google.zxing:core','3.5.3','Apache-2.0','8d8064c1636fdaef7189dd9055c7d59950a8940a12f2293956446ec3c109fd82')
TOOLS={
 'go':('Go distribution','1.27.5','go1.27.5.linux-amd64.tar.gz','BSD-3-Clause'),
 'jdk':('Eclipse Temurin JDK','21.0.13.1+2','OpenJDK21U-jdk_x64_linux_hotspot_21.0.13.1_2.tar.gz','NOASSERTION'),
 'android-platform':('Android SDK platform','36-r02','platform-36_r02.zip','NOASSERTION'),
 'android-build-tools':('Android SDK build tools','36.0.0','build-tools_r36_linux.zip','NOASSERTION'),
 'android-platform-tools':('Android SDK platform tools','37.0.4','platform-tools_r37.0.4-linux.zip','NOASSERTION'),
 'android-ndk':('Android NDK','28.2.13676358 (r28c)','android-ndk-r28c-linux.zip','NOASSERTION'),
 'nsis':('NSIS Debian build tool','3.11-1','nsis_3.11-1_amd64.deb','NOASSERTION'),
 'nsis-common':('NSIS Debian installer resources','3.11-1','nsis-common_3.11-1_all.deb','NOASSERTION'),
 'windres':('GNU MinGW-w64 binutils','2.44-3+12+b1','binutils-mingw-w64-x86-64_2.44-3+12+b1_amd64.deb','NOASSERTION')}
TARGET={'windows-x64':('windows','amd64'),'android-arm64-v8a':('android','arm64'),'android-x86_64':('android','amd64')}

def require(ok,msg):
 if not ok:raise ValueError(msg)
def sha(b):return hashlib.sha256(b).hexdigest()
def file_sha(p):
 with p.open('rb') as f:return hashlib.file_digest(f,'sha256').hexdigest()
def valid_digest(x):return isinstance(x,str) and HEX.fullmatch(x) is not None
def load(p):return json.loads(p.read_text())
def checked_file(p,r):
 require(p.is_file() and not p.is_symlink(),'Missing or linked artifact')
 size=p.stat().st_size; digest=file_sha(p)
 require(size==r.get('bytes') and digest==r.get('sha256'),'Artifact size/digest differs from evidence: '+p.name)
 return {'name':p.name,'bytes':size,'sha256':digest}
def safe_archive_entries(p):
 z=zipfile.ZipFile(p)
 try:
  infos=z.infolist();seen=set()
  require(len(infos)<=10000 and sum(f.file_size for f in infos)<=256_000_000,'Unreasonable ZIP expansion')
  for f in infos:
   n=f.filename;q=PurePosixPath(n)
   require(f.file_size<=100_000_000 and not stat.S_ISLNK(f.external_attr>>16),'Oversized or linked ZIP member')
   require(not q.is_absolute() and '..' not in q.parts and '\\' not in n and not re.match(r'^\w:',n)
           and n==q.as_posix()+('/' if f.is_dir() else ''),'Unsafe ZIP path')
   require(n.lower() not in seen,'Case-ambiguous ZIP path');seen.add(n.lower())
   require(not {v.lower() for v in q.parts}&{'.git','.aws','.toolchain','.toolcache','.checkpoints','.venv','__pycache__','node_modules'},'Private or cache directory in ZIP')
   require(q.suffix.lower() not in {'.p12','.pfx','.jks','.keystore','.key','.pem','.log','.db-wal','.db-shm'},'Potential private material in ZIP')
  require(z.testzip() is None,'Corrupt ZIP');return z
 except BaseException:z.close();raise
def read_suffix(z,suffix):
 names=[n for n in z.namelist() if n==suffix or n.endswith('/'+suffix)]
 require(len(names)==1,'Expected one source entry: '+suffix)
 return z.read(names[0])
def find_evidence(report,digest):
 items=[c['evidence'] for c in report['checks'] if c.get('status')=='PASS' and isinstance(c.get('evidence'),dict) and c['evidence'].get('sha256')==digest]
 require(len(items)==1,'No unique passed verification record for artifact')
 return items[0]
def actual_go(path):
 text=subprocess.check_output(['go','version','-m',str(path)],text=True,stderr=subprocess.STDOUT)
 version=text.splitlines()[0].rsplit(': ',1)[-1];deps={};settings={}
 for line in text.splitlines()[1:]:
  v=line.strip().split('\t')
  if len(v)>=3 and v[0]=='dep' and v[1]!='offlinebridge':
   d={'module':v[1],'version':v[2]}
   if len(v)>3 and re.fullmatch(r'h1:[A-Za-z0-9+/=]+',v[3]):d['goModuleChecksum']=v[3]
   deps[(v[1],v[2])]=d
  elif len(v)>=2 and v[0]=='build':
   kv=v[1].split('=',1)
   if len(kv)==2 and kv[0] in ('-buildmode','-compiler','-trimpath','CGO_ENABLED','GOARCH','GOOS','GOAMD64','GOARM64'):settings[kv[0]]=kv[1]
 return {'version':version,'settings':settings},deps
def check_go(inv,target,path):
 runtime,deps=actual_go(path);declared={}
 require(runtime==inv['goRuntimeBuilds'].get(target),'Go runtime metadata mismatch: '+target)
 for dep in inv['compiledGoDependencies']:
  if target in dep['targets']:
   d={k:dep[k] for k in ('module','version','goModuleChecksum') if k in dep};k=(d['module'],d['version'])
   require(k not in declared,'Duplicate Go module');declared[k]=d
 require(declared==deps,'Compiled Go module inventory mismatch: '+target)
 require(tuple(runtime['settings'].get(k) for k in ('GOOS','GOARCH'))==TARGET[target],'Native target mismatch')
 return runtime
def signer_info(apk,evidence,profile):
 text=subprocess.check_output(['apksigner','verify','--verbose','--print-certs','--min-sdk-version','26',str(apk)],text=True,stderr=subprocess.STDOUT)
 h=re.search(r'Signer #1 certificate SHA-256 digest:\s*([a-f0-9]{64})',text); count=re.search(r'Number of signers:\s*(\d+)',text)
 require(h and count and count.group(1)=='1' and h.group(1)==evidence.get('certificate_sha256'),'Signer differs from verification')
 for scheme in ('v2','v3'):
  require(re.search('Verified using '+scheme+r' scheme[^\n]*: true',text) and scheme in evidence['signatures'],'APK signature scheme mismatch')
 dn=re.search(r'Signer #1 certificate DN:\s*([^\n]+)',text);require(dn,'No public signer label')
 dev='OfflineBridge Development Test Key' in dn.group(1)
 require(dev==(profile=='development'),'APK signer identity does not match declared development/release signing profile')
 return {'status':'verified-apk-signatures','profile':'development-test-key' if dev else 'owner-declared-release-key','certificateSha256':h.group(1),'schemes':['v2','v3'],'publisherIdentityIndependentlyCertified':False}

class Document:
 def __init__(self,v,digest,created,mode):
  u=uuid.uuid5(uuid.NAMESPACE_URL,'offlinebridge-spdx2.3:'+mode+':'+digest+':'+created)
  self.packages={};self.relations={}
  self.data={'spdxVersion':'SPDX-2.3','dataLicense':'CC0-1.0','SPDXID':'SPDXRef-DOCUMENT',
   'name':'OfflineBridge-'+v+('-historical-windows' if mode!='full' else ''),
   'documentNamespace':f'https://spdx.org/spdxdocs/OfflineBridge-{v}-{u}',
   'creationInfo':{'created':created,'creators':['Tool: OfflineBridge package-sbom.py 1.0']},
   'comment':'Selected artifact provenance only; no publication or production certification.' if mode=='full' else 'Historical Windows-only verification; NOT a full release.'}
 def package(self,key,name,version=None,purpose='OTHER',license_id='NOASSERTION',concluded='NOASSERTION',copyright_text='NOASSERTION',source='NOASSERTION',filename=None,digest=None,purl=None,comment=None):
  ident='SPDXRef-'+re.sub(r'[^A-Za-z0-9.-]+','-',key).strip('-')
  require(ident not in self.packages and re.fullmatch(r'SPDXRef-[A-Za-z0-9.-]+',ident),'Duplicate/invalid package identifier')
  p={'SPDXID':ident,'name':name,'downloadLocation':source,'filesAnalyzed':False,'licenseConcluded':concluded,
   'licenseDeclared':license_id,'copyrightText':copyright_text,'primaryPackagePurpose':purpose}
  if version:p['versionInfo']=version
  if filename:
   require(SAFE_FILE.fullmatch(filename),'Unsafe package filename');p['packageFileName']=filename
  if digest:
   require(valid_digest(digest),'Invalid SHA-256');p['checksums']=[{'algorithm':'SHA256','checksumValue':digest}]
  if purl:p['externalRefs']=[{'referenceCategory':'PACKAGE-MANAGER','referenceType':'purl','referenceLocator':purl}]
  if comment:p['comment']=comment
  self.packages[ident]=p;return ident
 def relate(self,a,k,b,comment=None):
  require(a!=b,'Self relationship');self.relations[(a,k,b)]=comment
 def finish(self,root):
  ids=set(self.packages)|{'SPDXRef-DOCUMENT'};require(root in ids,'Missing root')
  rel=[]
  for (a,k,b),comment in sorted(self.relations.items()):
   require(a in ids and b in ids,'Dangling SPDX relationship')
   r={'spdxElementId':a,'relationshipType':k,'relatedSpdxElement':b}
   if comment:r['comment']=comment
   rel.append(r)
  return {**self.data,'documentDescribes':[root],'packages':[self.packages[k] for k in sorted(self.packages)],'relationships':rel}
def check_schema(doc,path):
 require(path.stat().st_size==SCHEMA_LOCK['bytes'] and file_sha(path)==SCHEMA_LOCK['sha256'],'SPDX schema bytes differ from pinned official schema')
 import jsonschema
 try:jsonschema.Draft7Validator(load(path),format_checker=jsonschema.Draft7Validator.FORMAT_CHECKER).validate(doc)
 except jsonschema.ValidationError as e:raise ValueError('Official SPDX schema check failed at '+str(list(e.absolute_path))) from e
def atomic_write(p,data):
 p.parent.mkdir(parents=True,exist_ok=True)
 with tempfile.NamedTemporaryFile(dir=p.parent,prefix='.metadata-',delete=False) as temp:
  t=Path(temp.name);temp.write(data)
 try:t.chmod(0o644);t.replace(p)
 finally:t.unlink(missing_ok=True)

def export(a):
 outs={a.out.resolve(),a.manifest.resolve()}
 require(len(outs)==2 and not outs&{p.resolve() for p in (a.inventory,a.packaging_report,a.source_zip,*([a.schema] if a.schema else []),*([a.qa_evidence] if a.qa_evidence else []))},'Output paths must be distinct from input paths')
 require(SAFE_FILE.fullmatch(a.out.name) and SAFE_FILE.fullmatch(a.manifest.name),'Unsafe metadata filenames')
 inv=load(a.inventory);report=load(a.packaging_report);v=inv.get('version');full=not a.historical_windows
 require(isinstance(v,str) and re.fullmatch(r'\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.+-]+)?',v),'Invalid version')
 require(inv.get('schema')=='offlinebridge-release-inventory/v1' and inv.get('product')=='OfflineBridge','Unexpected compiled inventory')
 require(report.get('release')==v and report.get('selected_packaging_checks_passed') is True,'Packaging verification did not pass')
 require((report.get('target')=='all' and report.get('all_packaging_checks_passed') is True) if full else report.get('target')=='windows','A complete release requires the all-platform verified package set; historical Windows scope is separate')
 require(all(c.get('status')=='PASS' for c in report.get('checks',[])),'Package check failed')
 names={'windows-x64':f'OfflineBridge-{v}-windows-x64.exe','windows-setup':f'OfflineBridge-{v}-windows-x64-setup.exe','android':f'OfflineBridge-{v}-android.apk'}
 active=['windows-x64','windows-setup']+(['android'] if full else [])
 records={x['name']:x for x in inv['artifacts']};require(set(records)=={names[t] for t in active} and len(records)==len(inv['artifacts']),'Inventory artifacts differ from verified scope')
 artifacts={};ev={};paths={}
 for t in active:
  p=a.dist/names[t];require(p.resolve() not in outs,'Output would overwrite artifact');paths[t]=p
  d=checked_file(p,records[p.name]);e=find_evidence(report,d['sha256']);require(e.get('bytes')==d['bytes'],'Verification size differs')
  artifacts[t]=d;ev[t]=e
 require(ev['windows-setup'].get('embedded_exe_sha256')==artifacts['windows-x64']['sha256'],'Installer extraction parity missing')
 se=find_evidence(report,file_sha(a.source_zip));src=checked_file(a.source_zip,{'sha256':se['sha256'],'bytes':se['size']})
 with safe_archive_entries(a.source_zip) as z:
  require(se['files']==sum(not f.is_dir() for f in z.infolist()),'Source member count differs')
  lic=sha(read_suffix(z,'LICENSE'));notices=sha(read_suffix(z,'THIRD_PARTY_NOTICES.txt'))
  require(inv['projectLicense']=={'identifier':'Apache-2.0','sha256':lic} and inv['thirdPartyNoticesSha256']==notices,'Source/project notice mismatch')
  require(inv['buildToolArchiveLocks']==json.loads(read_suffix(z,'tools/toolchains-linux-x64.json'))['archives'],'Source toolchain lock differs from inventory')
  require(len(inv['embeddedWebDependencies'])==len(WEB) and {w['name'] for w in inv['embeddedWebDependencies']}==set(WEB),'Unexpected or duplicate Web QR components')
  web_bytes={};win=paths['windows-x64'].read_bytes()
  for w in inv['embeddedWebDependencies']:
   ver,license_id,file=WEB[w['name']];b=read_suffix(z,'web/assets/vendor/'+file)
   require((w['version'],w['license'],w['sha256'])==(ver,license_id,sha(b)) and b in win,'Web asset differs from archived source or actual PE')
   web_bytes[w['name']]=b
  sums=set(read_suffix(z,'go.sum').decode().splitlines())
  for dep in inv['compiledGoDependencies']:
   require(dep.get('goModuleChecksum') and f'{dep["module"]} {dep["version"]} {dep["goModuleChecksum"]}' in sums,'Compiled module not bound by source go.sum')
  if full:
   j=inv['androidJavaDependencies'];require(len(j)==1 and tuple(j[0][k] for k in ('module','version','license','artifactSha256'))==ZXING,'Unexpected native Java dependency')
   require(ZXING[3].encode() in read_suffix(z,'platform/android/vendor/ZXING-PROVENANCE.txt'),'ZXing pin missing from source provenance')
 runtimes={'windows-x64':check_go(inv,'windows-x64',paths['windows-x64'])};jni={}
 if full:
  with safe_archive_entries(paths['android']) as z,tempfile.TemporaryDirectory() as td:
   require(sha(z.read('assets/offlinebridge-notices/LICENSE.txt'))==lic and sha(z.read('assets/offlinebridge-notices/THIRD_PARTY_NOTICES.txt'))==notices,'APK license/notice differs')
   require(any(b'Lcom/google/zxing/qrcode/QRCodeReader;' in z.read(n) for n in z.namelist() if re.fullmatch(r'classes(?:[0-9]+)?\.dex',n)),'Missing native ZXing decoder')
   for abi in ('arm64-v8a','x86_64'):
    data=z.read(f'lib/{abi}/libgojni.so');t='android-'+abi
    require(all(x in data for x in web_bytes.values()),'Android JNI embedded QR bundle mismatch')
    p=Path(td)/'libgojni.so';p.write_bytes(data);runtimes[t]=check_go(inv,t,p);jni[t]={'bytes':len(data),'sha256':sha(data)}
  artifacts['android']['signing']=signer_info(paths['android'],ev['android'],a.android_signing)
  artifacts['android']['platform']={'os':'Android','minApi':26,'targetApi':36,'abis':['arm64-v8a','x86_64']}
 for t in ('windows-x64','windows-setup'):
  n=ev[t].get('authenticode_table_bytes');require(isinstance(n,int) and n>=0,'Missing Authenticode result')
  artifacts[t]['signing']={'status':'unsigned' if not n else 'certificate-table-present-not-verified','authenticodeTableBytes':n,'publisherIdentityIndependentlyCertified':False}
  artifacts[t]['platform']={'os':'Windows','target':'x64 application'}
 created=datetime.datetime.now(datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
 verified=datetime.datetime.fromisoformat(report['generated_utc'].replace('Z','+00:00')).astimezone(datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
 doc=Document(v,sha(''.join([src['sha256'],*(artifacts[t]['sha256'] for t in active)]).encode()),created,'full' if full else 'historical')
 root=doc.package('OfflineBridge','OfflineBridge',v,'APPLICATION',license_id='Apache-2.0',comment='Project-authored source is Apache-2.0; vendored dependencies retain own licenses.')
 doc.relate('SPDXRef-DOCUMENT','DESCRIBES',root)
 source=doc.package('OfflineBridge-Source','OfflineBridge source distribution',v,'SOURCE',license_id='Apache-2.0',filename=src['name'],digest=src['sha256'])
 doc.relate(source,'DISTRIBUTION_ARTIFACT',root);refs={}
 for t in active:
  d=artifacts[t]
  refs[t]=doc.package('OfflineBridge-'+t,'OfflineBridge '+t,v,'APPLICATION' if t=='windows-x64' else 'INSTALL',filename=d['name'],digest=d['sha256'],comment=f'{d["bytes"]} bytes; signing: {d["signing"]["status"]}; combined license conclusion NOASSERTION.')
  doc.relate(refs[t],'DISTRIBUTION_ARTIFACT',root);doc.relate(refs[t],'GENERATED_FROM',source)
 doc.relate(refs['windows-setup'],'CONTAINS',refs['windows-x64'],'Installer extracted executable digest matched.')
 for t,d in jni.items():
  refs[t]=doc.package('JNI-'+t,'OfflineBridge JNI '+t,v,'LIBRARY',filename='libgojni.so',digest=d['sha256'],comment=f'Actual APK JNI library; {d["bytes"]} bytes.')
  doc.relate(refs['android'],'CONTAINS',refs[t]);doc.relate(refs[t],'GENERATED_FROM',source)
 go_refs={}
 for t,r in runtimes.items():
  version=r['version']
  if version not in go_refs:go_refs[version]=doc.package('Go-runtime-'+version,'Go runtime and standard library',version,'LIBRARY',license_id='BSD-3-Clause',copyright_text='Copyright 2009 The Go Authors.',source='https://go.dev/',comment='Go runtime metadata; broader vendor notices accompany distribution.')
  doc.relate(refs[t],'STATIC_LINK',go_refs[version])
 for d in sorted(inv['compiledGoDependencies'],key=lambda x:(x['module'],x['version'])):
  mod=d['module'];ver=d['version'];require(re.fullmatch(r'[A-Za-z0-9._/-]+',mod) and re.fullmatch(r'[A-Za-z0-9.+_-]+',ver),'Unsafe module identity')
  license_id,copy=GO_LICENSES.get(mod,('NOASSERTION','NOASSERTION'));h=d['goModuleChecksum']
  require(re.fullmatch(r'h1:[A-Za-z0-9+/=]+',h),'Invalid directory checksum')
  ident=doc.package('Go-module-'+sha((mod+'@'+ver).encode())[:16],mod,ver,'LIBRARY',license_id=license_id,copyright_text=copy,source='https://proxy.golang.org/'+quote(mod,safe='/')+'/@v/'+quote(ver,safe='.+-')+'.zip',purl='pkg:golang/'+quote(mod,safe='/')+'@'+quote(ver,safe='.+-'),comment='Observed module directory checksum '+h+'; not artifact SHA-256.')
  ts=[t for t in d['targets'] if t in runtimes];require(ts,'Unobserved dependency target')
  for t in ts:doc.relate(refs[t],'STATIC_LINK',ident)
  doc.relate(source,'DEPENDS_ON',ident)
 for w in inv['embeddedWebDependencies']:
  name=w['name'];ver,license_id,file=WEB[name]
  ident=doc.package('Web-'+name,name,ver,'LIBRARY',license_id=license_id,filename=file,digest=w['sha256'],purl='pkg:npm/'+name.lower()+'@'+ver,comment='Exact embedded vendored bundle digest verified in source and executable bytes; no standalone download location asserted.')
  doc.relate(source,'CONTAINS',ident)
  for t in runtimes:doc.relate(refs[t],'CONTAINS',ident)
 stub=doc.package('NSIS-runtime','NSIS installer stubs and plugins','3.11','LIBRARY',source='https://nsis.sourceforge.io/',comment='Composite runtime; see complete notices.')
 doc.relate(refs['windows-setup'],'CONTAINS',stub)
 if full:
  z=doc.package('ZXing-Core','ZXing Core',ZXING[1],'LIBRARY',license_id=ZXING[2],filename='core-3.5.3.jar',digest=ZXING[3],purl='pkg:maven/com.google.zxing/core@3.5.3',source='https://repo.maven.apache.org/maven2/com/google/zxing/core/3.5.3/core-3.5.3.jar',comment='Pinned upstream JAR checksum; D8-transformed classes observed in APK DEX, not JAR bytes.')
  doc.relate(refs['android'],'GENERATED_FROM',z)
  oslib=doc.package('Android-OS','Android OS libraries and WebView (system-provided)',purpose='OPERATING_SYSTEM',comment='System dependencies, not redistributed.')
  doc.relate(refs['android'],'DEPENDS_ON',oslib)
  ndk=doc.package('NDK-runtime','Android NDK native-link runtime fragments','28.2.13676358 (r28c)','LIBRARY',comment='Conservative native link provenance; exact per-object membership and combined license conclusion not asserted; official notices included.')
  for t in jni:doc.relate(refs[t],'OTHER',ndk,'Compiler/CRT provenance, not exact object inventory.')
 keys=set()
 for x in inv['buildToolArchiveLocks']:
  key=x['name'];require(key in TOOLS and key not in keys,'Unreviewed build tool');keys.add(key)
  n,ver,file,license_id=TOOLS[key];require(x['file']==file and valid_digest(x['sha256']),'Pinned tool changed; review declarations')
  if not full and (key.startswith('android-') or key=='jdk'):continue
  url=urlsplit(x['url']);require(url.scheme=='https' and url.netloc in ('dl.google.com','github.com','deb.debian.org') and not url.query,'Unexpected tool URL')
  ident=doc.package('Build-tool-'+key,n,ver,license_id=license_id,filename=file,digest=x['sha256'],source=x['url'],comment='Pinned build archive, not redistributed as whole tool.')
  ts=(['windows-x64']+(['android'] if full else [])) if key=='go' else ['windows-setup'] if key.startswith('nsis') else ['windows-x64'] if key=='windres' else ['android']
  for t in ts:doc.relate(ident,'TEST_TOOL_OF' if key=='android-platform-tools' else 'BUILD_TOOL_OF',refs[t])
 require(keys==set(TOOLS),'Incomplete build locks')
 spdx=doc.finish(root)
 if a.schema:check_schema(spdx,a.schema)
 manifest={'schema':'offlinebridge-release-manifest/v1','product':'OfflineBridge','version':v,'channel':'release-candidate','scope':'complete-package-verification' if full else 'historical-windows-only-not-a-release','publication':'not-published-by-this-tool','releaseReadiness':'not-asserted-by-packaging','verifiedUtc':verified,'createdUtc':created,'source':src,'artifacts':[artifacts[t] for t in active],'nativeAndroidLibraries':[{'target':t,**d} for t,d in sorted(jni.items())],'projectLicense':'Apache-2.0','projectLicenseSha256':lic,'thirdPartyNoticesSha256':notices,'verification':{'allPackageChecksPassed':full,'selectedPackageChecksPassed':True,'reportSha256':file_sha(a.packaging_report),'boundInventorySha256':file_sha(a.inventory),'scope':'Artifact integrity only; native hardware and production QC independent.'},'spdx':{'standard':'SPDX-2.3','name':a.out.name,'documentNamespace':spdx['documentNamespace'],'officialSchemaValidated':bool(a.schema),'officialSchemaSha256':SCHEMA_LOCK['sha256'] if a.schema else None},'warnings':['Release candidate; keep independent backups.','SHA-256 does not certify publisher identity or freedom from vulnerabilities.','Android updates require same verified signer and increasing version code.','Never distribute signing material, runtime identities, logs or live invitations.']}
 if a.qa_evidence:
  q=a.qa_evidence
  with safe_archive_entries(q) as z:
   m=json.loads(z.read('INDEX.json'));d={x['name']:x for x in m['files']}
   require(len(d)==len(m['files']) and set(z.namelist())==set(d)|{'INDEX.json','README.txt'},'QA evidence archive has undeclared files')
   for n,x in d.items():
    b=z.read(n);require(len(b)==x['bytes'] and sha(b)==x['sha256'],'Curated evidence digest mismatch')
  manifest['qaEvidence']={'name':q.name,'bytes':q.stat().st_size,'sha256':file_sha(q),'scope':'Curated test evidence; exact individual report scopes authoritative.'}
 data=(json.dumps(spdx,indent=2,ensure_ascii=False)+'\n').encode();manifest['spdx']['sha256']=sha(data)
 atomic_write(a.out,data);atomic_write(a.manifest,(json.dumps(manifest,indent=2)+'\n').encode())
 print(f'{a.out.name}: {len(spdx["packages"])} SPDX packages, {len(spdx["relationships"])} relationships; scope={manifest["scope"]}; official schema validated={bool(a.schema)}')
def main():
 p=argparse.ArgumentParser(description=__doc__)
 for k in ('dist','inventory','packaging-report','source-zip','out','manifest'):p.add_argument('--'+k,type=Path,required=True)
 p.add_argument('--schema',type=Path);p.add_argument('--qa-evidence',type=Path);p.add_argument('--android-signing',choices=('development','release'),default='development');p.add_argument('--historical-windows',action='store_true')
 a=p.parse_args()
 try:export(a)
 except (ValueError,KeyError,OSError,subprocess.CalledProcessError,zipfile.BadZipFile,ImportError) as e:p.exit(1,'SPDX/manifest generation rejected: '+str(e)+'\n')
if __name__=='__main__':main()
