#!/usr/bin/env python3
"""Package reviewed **synthetic** QA evidence, separately from source and binaries.

No raw logs, readiness JSON, tokens, keystores, device identifiers, paths, or URLs are
copied. A custom evidence plan lets the release lead select exact later test rounds.
Screenshots must be manually reviewed before adding to a plan; no automated scanner
can guarantee an image contains no sensitive data.
"""
from __future__ import annotations
import argparse, hashlib, json, re, stat, zipfile
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
DEFAULT={
  'notes': 'Historical development evidence for specific builds, not final release certification.',
  'groups': [
    {'label':'Independent Linux production-CLI and browser acceptance R3',
     'report':'qa/independent/core-r3.json',
     'summary':'qa/independent/R3-REPORT.md',
     'images':[]},
    {'label':'Independent Chromium R3 — actual embedded UI in desktop and phone-size viewports (not native Windows/Android)',
     'report':'qa/independent/browser-r3/browser-report.json',
     'images':[
       ['qa/independent/browser-r3/desktop-fresh.png','desktop-fresh'],
       ['qa/independent/browser-r3/mobile-fresh.png','mobile-viewport-fresh'],
       ['qa/independent/browser-r3/mobile-review.png','mobile-viewport-receiver-review'],
       ['qa/independent/browser-r3/desktop-complete-ledger.png','desktop-completed-transfer'],
       ['qa/independent/browser-r3/mobile-complete-ledger.png','mobile-viewport-completed-transfer']]},
    {'label':'Integrated standing synchronization consent (actual cloud loopback UI)',
     'report':'web/test-results/live/policy-results.json',
     'images':[['web/test-results/live/live-auto-policy-review.png','safe-auto-consent']]},
    {'label':'Integrated conflict resolution (actual cloud loopback UI)',
     'report':'web/test-results/live/conflict-results.json',
     'images':[['web/test-results/live/live-conflict-review.png','keep-both-conflict']]},
    {'label':'Integrated sender/receiver UI (actual cloud loopback)',
     'report':'web/test-results/live/live-browser-results.json',
     'images':[['web/test-results/live/live-desk-windows-size.png','desktop-viewport'],
               ['web/test-results/live/live-desk-mobile-size.png','mobile-viewport'],
               ['web/test-results/live/live-sync-preview.png','folder-sync-preview']]},
    {'label':'Transfer resilience and mobile layout (actual cloud loopback UI)',
     'report':'web/test-results/live/resilience-results.json',
     'images':[['web/test-results/live/live-partial-transfer.png','interrupted-transfer'],
               ['web/test-results/live/live-selected-mobile.png','mobile-viewport-file-selection']]},
  ]
}
NUMERIC_DETAIL={'code','statusCode','bytes','files','elapsedSeconds','durationSeconds','offset','count','actual','expected','received','sent','w','scroll','width','height','samples','rss','size','peakBytes','milliseconds'}
METRIC_ALLOW={'files','bytes','stageWallSeconds','payloadBytes','acknowledgedBeforeKill','offsetAfterRelaunch','restartUntilCompletedSeconds','wallSecondsFromApproval','combinedProcessRSSObservedBytes','rssSamples','manualReviewCount','convergedUserFileCount','privateRecoveryRecordsExcluded','productionLauncher','verifiedBytes','wallSecondsAfterApprove','offsetBeforeReceiverCrash','offsetAfterReceiverRestart','newPeerPort'}
PATHEX=re.compile(r'(?i)(?:[A-Z]:\\[^\s<>`]+|/(?:home|Users|tmp|var|workspace)/[^\s<>`"\)]+|https?://[^\s<>`"\)]+)')
TOKENEX=re.compile(r'(?i)(\b(?:token|secret|password|bootstrap|invite|identity|key)\s*[=:]\s*)\S+')
IDEX=re.compile(r'(?i)\b[0-9a-f]{32,}\b')
def txt(x,limit=800):
    x=str(x)[:limit]
    x=PATHEX.sub('[test location omitted]',x)
    x=TOKENEX.sub(r'\1[omitted]',x)
    x=IDEX.sub('[identifier omitted]',x)
    return ''.join(c for c in x if c in '\n\t' or ord(c)>=32)
def select_path(value,suffixes):
    part=Path(value)
    if part.is_absolute() or '..' in part.parts or not part.parts:
        raise ValueError('Evidence files must be project-relative')
    if not (part.parts[0]=='qa' or part.parts[:2]==('web','test-results')):
        raise ValueError('Not a QA evidence directory')
    target=ROOT/part
    if target.is_symlink() or not target.resolve().is_relative_to(ROOT.resolve()) or target.suffix.lower() not in suffixes:
        raise ValueError('Unsafe evidence path/type')
    if not target.is_file() or target.stat().st_size>15_000_000:raise ValueError('Missing or unexpectedly large evidence file')
    return target
def safe_report(p):
    raw=json.loads(p.read_text())
    d={}
    for k in ('kind','status','utc'):
        if k in raw:d[k]=txt(raw[k])
    for k in ('elapsedSeconds','seconds'):
        if isinstance(raw.get(k),(int,float)):d[k]=raw[k]
    d['binary']={}
    if isinstance(raw.get('binary'),dict):
        for k in ('sha256','bytes'):
            value=raw['binary'].get(k)
            if isinstance(value,int) or (isinstance(value,str) and re.fullmatch(r'[a-f0-9]{64}',value)):
                d['binary'][k]=value
    d['checks']=[]
    for item in raw.get('checks',[]):
        if isinstance(item,str):
            # These separately authored suites use a list of successful assertions.
            d['checks'].append({'check':txt(item),'status':'PASS' if raw.get('status')=='PASS' else 'OBSERVED'})
        elif isinstance(item,dict):
            t={k:txt(item[k]) for k in ('id','name','check','status') if k in item}
            if 'status' not in t:t['status']='OBSERVED'
            detail=item.get('detail')
            if isinstance(detail,dict):
                public={k:detail[k] for k in detail if k in NUMERIC_DETAIL and isinstance(detail[k],(int,float,bool))}
                if public:t['numericDetail']=public
            if t['status']=='FAIL':
                t['failureDetail']='See separately reviewed failure summary; potentially sensitive raw diagnostic omitted.'
            d['checks'].append(t)
    counts={}
    if isinstance(raw.get('counts'),dict):
        counts={txt(k):v for k,v in raw['counts'].items() if isinstance(v,int)}
    d['counts']=counts or {s:sum(1 for x in d['checks'] if x.get('status')==s) for s in ('PASS','FAIL','BLOCKED','OBSERVED')}
    for group in ('measurements','evidence','productEvidence'):
        if group not in raw or not isinstance(raw[group],dict):continue
        def metrics(z):
            out={}
            for key,val in z.items():
                if key in METRIC_ALLOW and isinstance(val,(int,float,bool)):out[key]=val
                elif key in ('sha256','launcherSHA256','binarySHA256','sourceSHA256','fullFileSHA256') and isinstance(val,str) and re.fullmatch(r'[0-9a-f]{64}',val):out[key]=val
                elif key in ('corpus','resume','large') and isinstance(val,dict):out[key]=metrics(val)
            return out
        d[group]=metrics(raw[group])
    if isinstance(raw.get('axe'),list):
        d['automatedAccessibilityAudits']=[{'view':txt(s.get('view','Unknown')),'violationCount':len(s.get('violations',[]))} for s in raw['axe'] if isinstance(s,dict)]
    for k in ('runtimeErrors','outsideRequests','jsErrors','pageErrors','axeViolations'):
        if isinstance(raw.get(k),list):d[k+'Count']=len(raw[k])
    for k in ('unverified','notVerified'):
        if isinstance(raw.get(k),list):d[k]=[txt(item) for item in raw[k]]
    return d
def png_bytes(path):
    # Preserve actual pixels, but strip ancillary text/EXIF/time chunks that may carry
    # tool metadata; image dimensions and screenshot content are not altered.
    import struct
    import zlib
    b=path.read_bytes();assert b[:8]==b'\x89PNG\r\n\x1a\n'
    out=bytearray(b[:8]);i=8;seen_end=False
    while i<len(b):
        n=struct.unpack_from('>I',b,i)[0];kind=b[i+4:i+8];end=i+n+12
        if end>len(b):raise ValueError('Truncated PNG')
        if zlib.crc32(b[i+4:end-4])&0xffffffff!=struct.unpack_from('>I',b,end-4)[0]:
            raise ValueError('Bad PNG CRC')
        if kind in (b'IHDR',b'PLTE',b'IDAT',b'IEND',b'tRNS',b'sRGB',b'gAMA',b'cHRM'):
            out+=b[i:end]
        i=end
        if kind==b'IEND':seen_end=True;break
    if not seen_end:raise ValueError('Invalid PNG')
    return bytes(out)
def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--out',type=Path,required=True);p.add_argument('--plan',type=Path,help='JSON with notes and explicit manually reviewed groups')
    a=p.parse_args()
    plan=json.loads(a.plan.read_text()) if a.plan else DEFAULT; files={}; groups=[]
    for i,item in enumerate(plan['groups'],1):
        label=txt(item['label'],250);prefix=f'{i:02}'
        g={'label':label,'files':[]}
        report=select_path(item['report'],{'.json'})
        summary=safe_report(report)
        f=f'{prefix}/report-sanitized.json';files[f]=(json.dumps(summary,indent=2)+'\n').encode();g['files'].append(f)
        g['buildSha256']=summary['binary'].get('sha256') or next((summary[k].get(v) for k in ('evidence','productEvidence') if k in summary for v in ('launcherSHA256','binarySHA256') if v in summary[k]),None)
        if 'summary' in item:
            src=select_path(item['summary'],{'.md'})
            f=f'{prefix}/review-summary.md';files[f]=txt(src.read_text(),100000).encode();g['files'].append(f)
        for path,name in item.get('images',[]):
            if not re.fullmatch(r'[a-z0-9][a-z0-9_-]{2,80}',name):raise ValueError('Use a sanitized descriptive screenshot label')
            f=f'{prefix}/{name}.png';files[f]=png_bytes(select_path(path,{'.png'}));g['files'].append(f)
        groups.append(g)
    manifest={'title':'OfflineBridge — curated synthetic QA evidence','scope':'Selected test builds identified by report hashes. These are historical or scoped verification records, not claims of native-device performance or production certification.', 'notes':txt(plan.get('notes',''),1500),'groups':groups,'files':[{'name':n,'bytes':len(b),'sha256':hashlib.sha256(b).hexdigest()} for n,b in sorted(files.items())]}
    files['INDEX.json']=(json.dumps(manifest,indent=2)+'\n').encode()
    files['README.txt']=('OfflineBridge QA evidence (synthetic tests only)\n\n'+manifest['scope']+'\n'+manifest['notes']+'\n\nScreenshots are original observed UI pixels, with ancillary PNG metadata excluded. Test folder paths and names displayed by the UI are disposable fixtures. No invitations or access keys are included. Reports preserve verdicts, counts, test names and selected numeric results; raw diagnostics are intentionally not bundled. Consult INDEX.json for exact groups and hashes.\n\n'+'\n'.join(f'{i}. {g["label"]} — {len(g["files"])} files' for i,g in enumerate(groups,1))+'\n').encode()
    a.out.parent.mkdir(parents=True,exist_ok=True)
    with zipfile.ZipFile(a.out,'w',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
        for n,b in sorted(files.items()):
            info=zipfile.ZipInfo(n,(1980,1,1,0,0,0));info.create_system=3;info.compress_type=zipfile.ZIP_DEFLATED;info.external_attr=(stat.S_IFREG|0o644)<<16;z.writestr(info,b)
    with zipfile.ZipFile(a.out) as z: assert z.testzip() is None
    print(f'{a.out.name}: {len(files)} curated files; {a.out.stat().st_size} bytes; sha256 {hashlib.sha256(a.out.read_bytes()).hexdigest()}')
if __name__=='__main__':main()
