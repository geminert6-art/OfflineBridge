#!/usr/bin/env python3
"""Independent black-box integration against the actual desktop entry point.

Only disposable loopback processes, synthetic files, synthetic identities.
Build the product normally; pass that binary. No product-module imports.
No secret, raw peer identity, private key, URL, or device ID is printed.
"""
from __future__ import annotations

import argparse
import base64
import contextlib
import datetime
import hashlib
import http.client
import http.cookiejar
import json
import os
from pathlib import Path
import random
import re
import signal
import ssl
import subprocess
import tempfile
import time
import traceback
import urllib.error
import urllib.parse
import urllib.request
import uuid
from fixtures import create, difference, fingerprint, inventory

CHECKS = []
CUR = ''
REPORT = {}

class QCFailure(Exception):
    pass

def check(name, success=True, detail=None):
    row = {'id': CUR, 'check': name, 'status': 'PASS' if success else 'FAIL'}
    if detail is not None:
        row['detail'] = detail
    CHECKS.append(row)
    print(f"{row['status']} [{CUR}] {name}" + (f" | {detail}" if detail is not None else ""), flush=True)
    if not success:
        raise QCFailure(name)

def blocked(name, detail):
    CHECKS.append({'id':CUR,'check':name,'status':'BLOCKED','detail':detail})
    print(f"BLOCKED [{CUR}] {name} | {detail}",flush=True)

def audit(name, fn):
    global CUR
    CUR=name
    print('BEGIN',name,flush=True)
    try: fn()
    except QCFailure as e:
        if not any(r["id"]==CUR and r["status"]=="FAIL" for r in CHECKS):
            CHECKS.append({"id":CUR,"check":"harness or application failure","status":"FAIL","detail":str(e)})
            print("FAIL",CUR,str(e),flush=True)
    except Exception as e:
        # Never print exception representations with unknown credentials/path data.
        CHECKS.append({'id':CUR,'check':'harness or application exception','status':'FAIL','detail':type(e).__name__})
        print('FAIL',name,type(e).__name__, [(Path(x.filename).name,x.lineno,x.name) for x in traceback.extract_tb(e.__traceback__)],flush=True)

def wait(fn, desc, timeout=35, interval=.06):
    end=time.monotonic()+timeout
    while time.monotonic()<end:
        v = fn()
        if v: return v
        time.sleep(interval)
    check(desc,False, f'timed out after {timeout}s')

def http_response(response):
    raw=response.read(32<<20)
    try: body=json.loads(raw)
    except Exception: body=None
    return response.status, body

class Peer:
    def __init__(self, binary, location, name, discovery=False, bind='127.0.0.1:0'):
        self.binary=str(binary)
        self.loc=location
        self.name=name
        self.loc.mkdir(mode=0o700,parents=True,exist_ok=True)
        self.inbox=location/'inbox'
        self.state_dir=location/'state'
        self.inbox.mkdir(parents=True, exist_ok=True)
        self.state_dir.mkdir(mode=0o700,parents=True,exist_ok=True)
        self.discovery=discovery
        self.bind=bind
        self.proc=None
        self.launch()
    def launch(self, preserve=False):
        rd=self.loc/('ready-'+uuid.uuid4().hex+'.json')
        bind=self.addr if preserve else self.bind
        opts=[self.binary,'--no-open','--ready-file',str(rd),'--state-dir',str(self.state_dir),'--inbox',str(self.inbox),'--name',self.name,'--listen',bind]
        if not self.discovery: opts.append('--disable-discovery')
        self.proc=subprocess.Popen(opts,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        until=time.monotonic()+15
        while not rd.is_file() and self.proc.poll() is None and time.monotonic()<until: time.sleep(.025)
        if not rd.exists(): raise QCFailure('production CLI did not create readiness file')
        data=json.loads(rd.read_text()); rd.unlink()
        self.url=data['url'];self.addr=data['peerAddress'];self.id=data['deviceId'];self.version=data['version']
        u=urllib.parse.urlsplit(self.url)
        assert u.hostname=='127.0.0.1'
        self.origin=f'{u.scheme}://{u.netloc}'
        self.host=u.netloc
        self.jar=http.cookiejar.CookieJar()
        self.opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(self.jar))
        with self.opener.open(self.url, timeout=15) as r: assert r.status==200
        self.url=None
    def request(self,path='/api/state',method='GET',data=None,content='application/json',origin=True,host=None):
        assert path.startswith('/')
        h={'Content-Type':content}
        if origin:h['Origin']=self.origin
        if host:h['Host']=host
        if data is not None and not isinstance(data,bytes):data=json.dumps(data).encode()
        req=urllib.request.Request(self.origin+path,data=data,headers=h,method=method)
        try:
            with self.opener.open(req,timeout=30) as r:return http_response(r)
        except urllib.error.HTTPError as e:
            return http_response(e)
    def action(self,action,status=200,**kw):
        code,body=self.request('/api/action','POST',{'action':action,**kw})
        if code!=status:
            check(f'{action}: expected HTTP {status}',False,f'got {code}: '+re.sub(r'(?i)[A-Za-z0-9_-]{20,}','<redacted>',str((body or {}).get('error',''))[:300]))
        return body
    def state(self):
        status,body=self.request()
        if status!=200:raise RuntimeError('state unavailable')
        return body
    def stage(self,name,file):
        sz=file.stat().st_size
        q=urllib.parse.urlencode({'name':name,'size':sz,'group':'qc-corpus'})
        hostname,port=self.host.split(':')
        conn=http.client.HTTPConnection(hostname,int(port),timeout=90)
        h={'Content-Type':'application/octet-stream','Content-Length':str(sz),'Origin':self.origin,'Cookie':'; '.join(f'{c.name}={c.value}' for c in self.jar)}
        with file.open('rb') as f:
            conn.request('POST','/api/stage?'+q,body=f,headers=h)
            r=conn.getresponse();code,body=http_response(r)
        conn.close()
        if code!=201:check(f'stage of {name}',False,f'HTTP {code}')
        if body['sha256']!=fingerprint(file)['sha256']:check('staging digest independently checked',False)
        return body['id']
    def rss(self):
        try:
            line=next(s for s in Path('/proc',str(self.proc.pid),'status').read_text().splitlines() if s.startswith('VmRSS:'))
            return int(line.split()[1])*1024
        except Exception:return 0
    def kill(self,force=False):
        if self.proc and self.proc.poll() is None:
            self.proc.kill() if force else self.proc.terminate()
            try:self.proc.wait(timeout=10)
            except subprocess.TimeoutExpired:self.proc.kill();self.proc.wait(timeout=10)
    def restart(self,force=False):
        oldid=self.id
        self.kill(force)
        self.launch(preserve=True)
        check('device certificate fingerprint persisted across restart',oldid==self.id)
    def peer(self,other):
        return next((p for p in self.state()['peers'] if p['id']==other.id),None)
    def job(self,j):
        return next((p for p in self.state()['transfers'] if p['id']==j),{})
    def offer(self,id):
        return next((p for p in self.state()['offers'] if p['id']==id),{})
    def close(self): self.kill()

def fresh(base,binary,label,**kw):
    a=Peer(binary,base/(label+'-a'),'QC Desk A',**kw)
    try:b=Peer(binary,base/(label+'-b'),'QC Field B',**kw)
    except Exception:a.close();raise
    return a,b

@contextlib.contextmanager
def peers(base,binary,label,**kw):
    a,b=fresh(base,binary,label,**kw)
    try:yield a,b
    finally:
        a.close()
        b.close()

def pairing(a,b):
    inv=b.action('createInvite')['invitation']
    a.action('pair',invitation=inv)
    wait(lambda:any(z['id']==a.id and z['status']=='pending' for z in b.state()['pairRequests']),'pending incoming pairing')
    check('one-use token is not trust; no peer record prior to approval', not a.peer(b) and not b.peer(a))
    b.action('approvePair',id=a.id)
    wait(lambda:a.peer(b) and b.peer(a),'mutual trusted peers')
    check('mutual trust requires explicit accepting side action')

def stage_send(a,b,root,names=None):
    names=names or sorted(inventory(root))
    ids=[a.stage(name,root/name) for name in names]
    j=a.action('send',peerId=b.id,files=ids)['id']
    offer=wait(lambda: next((o for o in b.state()['offers'] if o['id']==a.job(j).get('remoteId')),None),'pending file offer')
    return j,offer

def approve(a,b,j,o):
    check('receiver holds offer pending',o['status']=='pending')
    b.action('accept',id=o['id'])
    wait(lambda:b.offer(o['id']).get('status')=='completed','completed receiver receipt')
    wait(lambda:a.job(j).get('status')=='completed','completed sender receipt')
    check('both independently report completed transfer')

def tls_request(peer, method, path, data=None, cert=None, key=None):
    """Ordinary synthetic test-client request to our own loopback fixture."""
    host,port=peer.addr.split(':')
    assert host=='127.0.0.1'
    context=ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.minimum_version=ssl.TLSVersion.TLSv1_3
    context.check_hostname=False
    context.verify_mode=ssl.CERT_NONE
    if cert:context.load_cert_chain(cert,key)
    conn=http.client.HTTPSConnection(host,int(port),context=context,timeout=8)
    try:
        conn.connect()
        if hashlib.sha256(conn.sock.getpeercert(binary_form=True)).hexdigest()!=peer.id:raise QCFailure('independent TLS pin mismatch')
        if conn.sock.version()!='TLSv1.3':raise QCFailure('TLS1.3 was not negotiated')
        c='application/octet-stream'
        if data is not None and not isinstance(data, bytes):data=json.dumps(data).encode();c='application/json'
        conn.request(method,path,body=data,headers={'Content-Type':c})
        return http_response(conn.getresponse())
    except (ssl.SSLError,ConnectionResetError, BrokenPipeError):return 0,None
    finally:conn.close()

class SyntheticClient:
    def __init__(self,base):
        base.mkdir(mode=0o700)
        self.cert=base/'cert.pem'; self.key=base/'key.pem'
        subprocess.run(['openssl','req','-x509','-newkey','ed25519','-keyout',str(self.key),'-out',str(self.cert),'-nodes','-days','1','-subj','/CN=Independent QC synthetic peer'],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        self.id=hashlib.sha256(ssl.PEM_cert_to_DER_cert(self.cert.read_text())).hexdigest()
    def call(self,peer,method,path,data=None):
        return tls_request(peer,method,path,data,self.cert,self.key)
    def ask(self,p,inv):
        return self.call(p,'POST','/v1/pair',{'token':inv['token'],'name':'Synthetic QC peer','address':'127.0.0.1:55201'})
    def trust(self,p):
        inv=p.action('createInvite')['invitation']
        code,val=self.ask(p,inv)
        check('valid invitation creates pending request with mTLS',code==202 and val['status']=='pending')
        code,_=self.call(p,'GET','/v1/ping')
        check('unapproved invitation cannot use trusted routes',code==403)
        p.action('approvePair',id=self.id)
        code,val=self.call(p,'GET','/v1/ping')
        check('locally approved keyed peer can authenticate',code==200 and val['id']==p.id)
        return inv
    def offer(self,p,path,data,claimed=None,clientid=None):
        item={'path':path,'size':len(data),'sha256':hashlib.sha256(data if claimed is None else claimed).hexdigest()}
        return self.call(p,'POST','/v1/offer',{'files':[item],'clientId':clientid or uuid.uuid4().hex})
    def chunk(self,p,id,path,offset,bytes):
        q=urllib.parse.urlencode({'path':path,'offset':offset})
        return self.call(p,'PUT',f'/v1/offer/{id}/chunk?'+q,bytes)
    def finish(self,p,id,path):
        return self.call(p,'POST',f'/v1/offer/{id}/finish',{'path':path})

def auth_and_integrity(base,binary):
    with peers(base,binary,'auth') as (a,b):
        unauth=urllib.request.build_opener(urllib.request.ProxyHandler({}))
        try:unauth.open(b.origin+'/api/state',timeout=5);code=200
        except urllib.error.HTTPError as e:code=e.code
        check('unbootstrapped local state API denies access',code==401)
        code,_=b.request('/api/action','POST',{'action':'createInvite'},origin=False)
        check('cookie-authenticated mutation without matching Origin is refused',code==403)
        code,_=b.request('/api/state',host='offlinebridge-qc.invalid')
        check('unexpected host refused',code==403)
        code,_=tls_request(b,'GET','/v1/ping')
        check('LAN protocol needs client certificate',code==0 or code>=400)
        c=SyntheticClient(base/'auth-c')
        code,_=c.call(b,'GET','/v1/ping')
        check('unknown certificate cannot authenticate as paired peer',code==403)
        code,_=c.call(b,'GET','/v1/sync/manifest?name=qc')
        check('unknown certificate cannot read selected-folder manifest',code==403)
        # Real denial and token single-use.
        inv=b.action('createInvite')['invitation']
        code,res=c.ask(b,inv)
        check('invitation request pending',code==202 and res['status']=='pending')
        b.action('rejectPair',id=c.id)
        code,res=c.call(b,'POST','/v1/pair/status',{'id':res['id']})
        check('decline persists as reject and leaves no trust',code==200 and res['status']=='rejected' and not b.state()['peers'])
        code,_=c.ask(b,inv)
        check('redeemed invitation not reusable',code in(403,409))
        c2=SyntheticClient(base/'auth-d')
        c2.trust(b)
        badnames=['../outside.txt','/absolute.txt','C:/absolute.txt','NUL.txt','dir/../escape.txt','folder\\another.txt','.offlinebridge-attacker','foo.txt:stream']
        for path in badnames:
            code,_=c2.offer(b,path,b'x')
            check('nonportable or out-of-root test name rejected',code==400, path)
        stage_status,_=a.request('/api/stage?name=../sentinel&size=1','POST',b'x',content='application/octet-stream')
        check('unsafe path denied at local file staging',stage_status==400)
        name='content.bin';right=b'Saved independently verified payload';wrong=b'X'+right[1:]
        code,o=c2.offer(b,name,wrong,claimed=right)
        check('well-formed ordinary offer created',code==201)
        id=o['id']
        code,_=c2.chunk(b,id,name,0,right)
        check('paired peer cannot write payload before local approval',code==409 and not(b.inbox/name).exists())
        b.action('accept',id=id)
        code,_=c2.chunk(b,id,name,0,wrong)
        check('wrong payload held in staging, not visible at destination',code==200 and not(b.inbox/name).exists())
        code,_=c2.finish(b,id,name)
        check('digest mismatch denies finish; no final corrupt publication',code==409 and not(b.inbox/name).exists())
        code,o=c2.call(b,'GET','/v1/offer/'+id)
        check('digest mismatch resets offset, does not mark complete',code==200 and o['progress'].get(name,{}).get('offset',0)==0 and o['status']!='completed')
        code,_=c2.chunk(b,id,name,0,right)
        check('retry after integrity reset accepted',code==200)
        code,_=c2.chunk(b,id,name,0,right)
        check('identical repeated committed chunk accepts idempotently',code==200)
        code,_=c2.chunk(b,id,name,0,wrong)
        check('different replay at committed offset denied',code==409)
        code,_=c2.finish(b,id,name)
        check('verified content published on valid finish',code==200 and (b.inbox/name).read_bytes()==right)
        # Cancellation and revocation on a new offer.
        code,o=c2.offer(b,'cancelled.bin',right)
        b.action('accept',id=o['id'])
        code,_=c2.chunk(b,o['id'],'cancelled.bin',0,right[:4])
        check('partial data prior to cancellation',code==200)
        b.action('cancel',id=o['id'])
        code,_=c2.chunk(b,o['id'],'cancelled.bin',4,right[4:])
        check('cancelled transfer cannot continue and final name absent',code==409 and not(b.inbox/'cancelled.bin').exists())
        code,o=c2.offer(b,'revoke.bin',right)
        b.action('accept',id=o['id'])
        b.action('revoke',peerId=c2.id)
        code,_=c2.chunk(b,o['id'],'revoke.bin',0,right)
        check('revoked keyed peer cannot write into previously accepted offer',code==403 and not(b.inbox/'revoke.bin').exists())
        b.restart()
        code,_=c2.call(b,'GET','/v1/ping')
        check('revocation persists through production process restart',code==403)

def corpus_and_resume(base,binary,mib):
    with peers(base,binary,'corpus') as (a,b):
        check('fresh two-profile state does not invent peers/transfers/offers',all(not a.state()[k] and not b.state()[k] for k in ('peers','offers','transfers','profiles')))
        pairing(a,b)
        corpus=base/'corpus-files';create(corpus,8)
        t=time.monotonic()
        j,o=stage_send(a,b,corpus)
        elapsed_stage=time.monotonic()-t
        check('no unsolicited destination data before receiver acceptance',inventory(b.inbox)=={})
        approve(a,b,j,o)
        expected=inventory(corpus);actual={k:v for k,v in inventory(b.inbox).items() if not k.startswith('.offlinebridge')}
        d=difference(expected,actual)
        check('all 38 filenames and bytes match independent hash oracle',not any(d.values()),d)
        REPORT['corpus']={'files':len(expected),'bytes':sum(int(v['bytes']) for v in expected.values()),'stageWallSeconds':round(elapsed_stage,3)}
        new=base/'changed';new.mkdir()
        duplicate='hello world.txt';(new/duplicate).write_bytes(b'This is a distinct second file under an existing name.\n')
        before=fingerprint(b.inbox/duplicate)
        j,o=stage_send(a,b,new);approve(a,b,j,o)
        check('collision keeps original byte-exact',fingerprint(b.inbox/duplicate)==before)
        check('collision delivered as separate file',any(v==fingerprint(new/duplicate) for k,v in inventory(b.inbox).items() if k!=duplicate))
        # Large production transfer; observe committed progress before actual process death.
        large_dir=base/'large';large_dir.mkdir();large=large_dir/'stream-qa.bin'
        rg=random.Random(42);remaining=(mib<<20)+7
        with large.open('wb') as f:
            while remaining:
                n=min(1<<20,remaining);f.write(rg.randbytes(n));remaining-=n
        payload=large.stat().st_size
        j,o=stage_send(a,b,large_dir)
        id=o['id'];name=large.name
        t=time.monotonic();b.action('accept',id=id)
        progress=0;peak=a.rss()+b.rss();sample_count=1
        end=time.monotonic()+15
        while time.monotonic()<end:
            p=b.offer(id);progress=p.get('progress',{}).get(name,{}).get('offset',0)
            peak=max(peak,a.rss()+b.rss());sample_count+=1
            if 0<progress<payload:
                b.kill(force=True);break
            if p.get('status')=='completed':break
            time.sleep(.015)
        if b.proc.poll() is None:
            blocked('abrupt receiver interruption and resume','test completed before a killable acknowledged offset; enlarge fixture')
            wait(lambda:b.offer(id).get('status')=='completed','uninterrupted verification')
        else:
            check('acknowledged nonzero bytes immediately before abrupt receiver process kill',0<progress<payload,progress)
            check('name absent prior to restart when partial data received', not (b.inbox/name).exists())
            time.sleep(.2)
            paused=time.monotonic()
            b.launch(preserve=True)
            o=b.offer(id);after=o.get('progress',{}).get(name,{}).get('offset',0)
            check('receiver restart preserves previously acknowledged offset',after>=progress and o['status'] in('approved','completed'),{'before':progress,'after':after})
            REPORT['resume']={'payloadBytes':payload,'acknowledgedBeforeKill':progress,'offsetAfterRelaunch':after}
            end=time.monotonic()+90
            while time.monotonic()<end:
                peak=max(peak,a.rss()+b.rss());sample_count+=1
                if b.offer(id).get('status')=='completed':break
                time.sleep(.02)
            check('sender reconnects and completes original receiver job after restart',b.offer(id).get('status')=='completed')
            wait(lambda:a.job(j).get('status')=='completed','sender final status after restart')
            REPORT['resume']['restartUntilCompletedSeconds']=round(time.monotonic()-paused,3)
        wall=time.monotonic()-t
        check('large stream independent bytes + SHA-256 match',fingerprint(large)==fingerprint(b.inbox/name),{'bytes':payload,'wallSeconds':round(wall,3),'approxMiBpsIncludingRestart':round(payload/(1<<20)/wall,2)})
        REPORT['large']={'bytes':payload,'wallSecondsFromApproval':round(wall,3),'combinedProcessRSSObservedBytes':peak,'rssSamples':sample_count}
        a.restart()
        check('approved peer still trusted on sender process restart',bool(a.peer(b)))

def current_pending(p,profile=None):
    return [o for o in p.state()['offers'] if o['status']=='pending' and (profile is None or o.get('profileId')==profile)]
def sync_iteration(a,b,pa,pb,seal=None):
    plan=a.action('previewSync',id=pa)
    result=a.action('applySync',id=pa,planId=plan['planId'])
    expected=result['incoming']>0,result['outgoing']>0
    for p,pid,needed in [(a,pa,expected[0]),(b,pb,expected[1])]:
        if not needed:continue
        offers=wait(lambda: current_pending(p,pid),'sync transfer awaiting explicit local approval')
        for o in offers:p.action('accept',id=o['id'])
        for o in offers:
            wait(lambda:p.offer(o['id']).get('status')=='completed','sync temporary offer completion')
            review=p.action('reviewIncoming',id=o['id'])
            if seal:seal(p,pid,o,review)
            else:p.action('commitIncoming',profileId=pid,planId=review['planId'])
    return plan,result

def sync_and_grant(base,binary):
    with peers(base,binary,'sync') as (a,b):
        pairing(a,b)
        ar=base/'A-workspace';br=base/'B-workspace';ar.mkdir();br.mkdir()
        (ar/'original.txt').write_bytes(b'Alpha original')
        (br/'other.txt').write_bytes(b'Beta original')
        pa=a.action('addProfile',peerId=b.id,name='QC Link',root=str(ar))['id']
        pb=b.action('addProfile',peerId=a.id,name='QC Link',root=str(br))['id']
        pl=a.action('previewSync',id=pa)
        check('manifest preview is side-effect-free and includes both additions',len(pl['actions'])==2 and not(ar/'other.txt').exists() and not(br/'original.txt').exists())
        sync_iteration(a,b,pa,pb)
        check('accepted and reviewed two-way copies have equal bytes', (ar/'other.txt').read_bytes()==b'Beta original' and (br/'original.txt').read_bytes()==b'Alpha original')
        for p,pid in [(a,pa),(b,pb)]:
            quiet=p.action('previewSync',id=pid)
            check('unchanged sync has no data actions',len([x for x in (quiet['actions'] or []) if x.get('kind') in ('send','receive','conflict')])==0)
        (ar/'original.txt').write_bytes(b'Alpha revision')
        sync_iteration(a,b,pa,pb)
        check('reviewed ordinary one-sided update published', (br/'original.txt').read_bytes()==b'Alpha revision')
        versions=b.action('listVersions',profileId=pb,path='original.txt')
        check('previous content version actually retained',bool(versions))
        vid=versions[0].get('id') or versions[0].get('versionId')
        b.action('restoreVersion',profileId=pb,path='original.txt',versionId=vid,targetPath='restored-original.txt')
        check('restored previous version does not overwrite current', (br/'restored-original.txt').read_bytes()==b'Alpha original' and (br/'original.txt').read_bytes()==b'Alpha revision')
        # Ensure both simultaneous differing edits are preserved locally after exchange.
        for p,pid in [(a,pa),(b,pb)]:p.action('previewSync',id=pid)
        (ar/'original.txt').write_bytes(b'Independent alpha edit')
        (br/'original.txt').write_bytes(b'Independent beta edit')
        plan,result=sync_iteration(a,b,pa,pb)
        check('planner explicitly identified simultaneous edit conflict',any(act.get('kind')=='conflict' and act.get('path')=='original.txt' for act in plan['actions']))
        check('both local original edits preserved', (ar/'original.txt').read_bytes()==b'Independent alpha edit' and (br/'original.txt').read_bytes()==b'Independent beta edit')
        check('both distinct incoming conflict versions separately recoverable',any(f.is_file() and not f.name.startswith('.offlinebridge') and f.read_bytes()==b'Independent beta edit' for f in ar.iterdir()) and any(f.is_file() and not f.name.startswith('.offlinebridge') and f.read_bytes()==b'Independent alpha edit' for f in br.iterdir()))
        countbefore=[len([p for p in r.iterdir() if p.is_file() and not p.name.startswith('.offlinebridge')]) for r in (ar,br)]
        sync_iteration(a,b,pa,pb)
        countafter=[len([p for p in r.iterdir() if p.is_file() and not p.name.startswith('.offlinebridge')]) for r in (ar,br)]
        # Extra files can be legitimate other-direction synchronization of distinct conflict names.
        # An identical conflict payload should never be published under new suffix on repeated review.
        sync_iteration(a,b,pa,pb)
        count3=[len([p for p in r.iterdir() if p.is_file() and not p.name.startswith('.offlinebridge')]) for r in (ar,br)]
        check('repeated exchange converges without proliferating duplicate copies',count3==countafter,{'before':countbefore,'second':countafter,'third':count3})
        # User removes a previously synchronized counterpart; no destructive automatic deletion.
        (ar/'other.txt').unlink()
        p=a.action('previewSync',id=pa)
        check('delete versus unchanged file clearly reported as review',any(x['path']=='other.txt' and 'delete' in x['kind'] for x in p['actions']),[{'path':x['path'],'kind':x['kind']} for x in p['actions']])
        a.action('applySync',id=pa,planId=p['planId'])
        check('surviving other-side file not deleted', (br/'other.txt').read_bytes()==b'Beta original')
        (ar/'late.txt').write_bytes(b'preview content')
        p=a.action('previewSync',id=pa)
        (ar/'late.txt').write_bytes(b'changed after review')
        code,_=a.request('/api/action','POST',{'action':'applySync','id':pa,'planId':p['planId']})
        check('changed local tree invalidates approved preview',code==400 and not (br/'late.txt').exists())

def swapped_grant(base,binary):
    with peers(base,binary,'scope') as (a,b):
        pairing(a,b)
        ar=base/'scope-origin';br=base/'scope-destination';ar.mkdir();br.mkdir()
        (ar/'new.txt').write_bytes(b'Scoped sync only')
        pa=a.action('addProfile',peerId=b.id,name='Limited Folder',root=str(ar))['id']
        pb=b.action('addProfile',peerId=a.id,name='Limited Folder',root=str(br))['id']
        plan=a.action('previewSync',id=pa)
        a.action('applySync',id=pa,planId=plan['planId'])
        offers=wait(lambda:current_pending(b,pb),'authorized deferred sync offer')
        for o in offers:b.action('accept',id=o['id'])
        o=offers[0]
        wait(lambda:b.offer(o['id']).get('status')=='completed','approved staging completed')
        review=b.action('reviewIncoming',id=o['id'])
        # Ordinary OS operation: user moves the explicitly authorized folder and
        # later creates another folder at the original pathname, before commit.
        previous=br.with_name(br.name+'-moved')
        br.rename(previous);br.mkdir()
        (br/'unrelated.txt').write_bytes(b'Unrelated new folder')
        code,_=b.request('/api/action','POST',{'action':'commitIncoming','profileId':pb,'planId':review['planId']})
        check('folder replaced AFTER review must not receive payload',code>=400 and not(br/'new.txt').exists() and not(previous/'new.txt').exists(),{'httpStatus':code,'publishedInReplacement':(br/'new.txt').exists(),'publishedInMovedFolder':(previous/'new.txt').exists()})
        check('unrelated replacement folder preserved', (br/'unrelated.txt').read_bytes()==b'Unrelated new folder')


def scope_and_limits(base,binary):
    with peers(base,binary,'isolated-scope') as (a,b):
        c=SyntheticClient(base/'test-scope-1')
        c2=SyntheticClient(base/'test-scope-2')
        c.trust(b); c2.trust(b)
        # Distinct paired identities may not access other peer's offer.
        original=b'Expected positive integrity'
        cid=uuid.uuid4().hex
        code,o=c.offer(b,'guarded.bin',original,clientid=cid)
        check('ordinary initial offer received',code==201)
        code,same=c.offer(b,'guarded.bin',original,clientid=cid)
        check('exact duplicate offer client ID reuses receiver offer ID',code==200 and same['id']==o['id'])
        code,_=c.offer(b,'different.bin',original,clientid=cid)
        check('same client ID with changed manifest denied',code==409)
        code,_=c2.call(b,'GET','/v1/offer/'+o['id'])
        check('another approved peer cannot inspect this offer',code==404)
        b.action('accept',id=o['id'])
        code,_=c2.chunk(b,o['id'],'guarded.bin',0,original)
        check('another approved peer cannot add bytes to this offer',code==404)
        code,_=c2.call(b,'POST','/v1/offer/'+o['id']+'/cancel',{})
        check('other paired device cannot cancel another sender offer',code==404)
        code,_=c.chunk(b,o['id'],'guarded.bin',0,original)
        check('intended keyed peer can transfer approved data',code==200)
        code,_=c.finish(b,o['id'],'guarded.bin')
        check('proper ordinary offer independent bytes committed',code==200 and (b.inbox/'guarded.bin').read_bytes()==original)
        # Manifest ambiguity and API limits: normal malformed-input rejection.
        def record(path):return {'path':path,'size':1,'sha256':hashlib.sha256(b'x').hexdigest()}
        for paths in [('name.txt','NAME.txt'),('prefix','prefix/leaf'),('same','same')]:
            code,_=c.call(b,'POST','/v1/offer',{'files':[record(x) for x in paths],'clientId':uuid.uuid4().hex})
            check('manifest rejects duplicate, case-fold or file/folder alias',code==400,list(paths))
        code,_=c.call(b,'POST','/v1/offer',{'files':[],'clientId':uuid.uuid4().hex})
        check('empty manifest is not a completed transfer',code==400)
        code,_=c.call(b,'POST','/v1/offer',{'files':[{'path':'large.fake','size':(64<<30)+1,'sha256':'0'*64}],'clientId':uuid.uuid4().hex})
        check('declared oversized file refused without allocating payload',code==400)
        code,_=c.call(b,'POST','/v1/offer',{'files':[{'path':'bad-digest.bin','size':1,'sha256':'x'*64}],'clientId':uuid.uuid4().hex})
        check('invalid digest format refused',code==400)
        # Local ordinary symlink in receive directory: sender can't escape.
        outside=base/'outside-disposable';outside.mkdir()
        (outside/'sentinel.txt').write_bytes(b'Outside sentinel')
        (b.inbox/'shortcut').symlink_to(outside,target_is_directory=True)
        code,o=c.offer(b,'shortcut/sentinel.txt',original)
        if code in (400,403,409):
            check('symlink destination offered path refused immediately',True)
        else:
            check('valid relative wire name admitted only as a pending offer',code==201 and o['status']=='pending')
            rc,_=b.request('/api/action','POST',{'action':'accept','id':o['id']})
            if rc==200:
                rc,_=c.chunk(b,o['id'],'shortcut/sentinel.txt',0,original)
                if rc==200:rc,_=c.finish(b,o['id'],'shortcut/sentinel.txt')
            check('existing destination symlink does not redirect selected folder write',rc>=400 and (outside/'sentinel.txt').read_bytes()==b'Outside sentinel',{'httpStatus':rc})
        check('outside fixture remains byte-exact and has no added file',inventory(outside)=={'sentinel.txt':{'bytes':16,'sha256':hashlib.sha256(b'Outside sentinel').hexdigest()}})
        # Receiver folder moved after approval with a new ordinary folder in its place.
        target=base/'chosen-root';target.mkdir();moved=base/'chosen-root-moved'
        code,o=c.offer(b,'guarded-root.txt',original)
        b.action('accept',id=o['id'],destination=str(target))
        target.rename(moved);target.mkdir();(target/'sentinel.txt').write_bytes(b'New place')
        rc,_=c.chunk(b,o['id'],'guarded-root.txt',0,original)
        if rc==200:rc,_=c.finish(b,o['id'],'guarded-root.txt')
        check('chosen receive folder replaced after acceptance is refused',rc>=400 and not(target/'guarded-root.txt').exists() and not(moved/'guarded-root.txt').exists(),{'httpStatus':rc})
        check('replacement folder original sentinel remains exact',(target/'sentinel.txt').read_bytes()==b'New place')
        # Ordinary manual route: explicit pairing still works with multicast disabled
        # (both earlier production peers were configured with --disable-discovery).

def revoked_grant(base,binary):
    with peers(base,binary,'grantrev') as (a,b):
        pairing(a,b)
        ar=base/'grant-source';br=base/'grant-old';ar.mkdir();br.mkdir()
        (ar/'new.txt').write_bytes(b'Require original grant')
        pa=a.action('addProfile',peerId=b.id,name='Grant Test',root=str(ar))['id']
        pb=b.action('addProfile',peerId=a.id,name='Grant Test',root=str(br))['id']
        plan=a.action('previewSync',id=pa)
        a.action('applySync',id=pa,planId=plan['planId'])
        offers=wait(lambda:current_pending(b,pb),'pending old grant transfer')
        for o in offers:b.action('accept',id=o['id'])
        o=offers[0]
        wait(lambda:b.offer(o['id']).get('status')=='completed','staged under original old grant')
        review=b.action('reviewIncoming',id=o['id'])
        b.action('removeProfile',id=pb)
        replacement=base/'grant-fresh';replacement.mkdir()
        newp=b.action('addProfile',peerId=a.id,name='Grant Test',root=str(replacement))['id']
        check('same named relink has fresh grant identity',newp!=pb)
        code,_=b.request('/api/action','POST',{'action':'commitIncoming','profileId':pb,'planId':review['planId']})
        check('removal invalidates pending approved commit even after same-name regrant',code>=400 and not(br/'new.txt').exists() and not(replacement/'new.txt').exists(),{'code':code})
        code,_=b.request('/api/action','POST',{'action':'reviewIncoming','id':o['id']})
        check('old staged offer cannot be reviewed into new same-name grant',code>=400)
        a.action('removeProfile',id=pa)
        code,_=a.request('/api/action','POST',{'action':'previewSync','id':pa})
        check('removed local grant has no future preview or file list access',code>=400)

def main():
    p=argparse.ArgumentParser()
    p.add_argument('--binary', type=Path, required=True);p.add_argument('--output',type=Path,required=True)
    p.add_argument('--scenario',choices=['all','auth','corpus','sync','swapped','scope','revoked'],default='all');p.add_argument('--large-mib',type=int,default=96)
    args=p.parse_args(); assert 16<=args.large_mib<=1024
    t=time.monotonic()
    summary={'kind':'Independent black-box test of real production CLI on Linux, no target hardware','utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'binary': fingerprint(args.binary),'checks':CHECKS,'measurements':REPORT}
    with tempfile.TemporaryDirectory(prefix='offlinebridge-independent-') as tmp:
        base=Path(tmp)
        for name,fn in [('auth',auth_and_integrity),('corpus',lambda b,x:corpus_and_resume(b,x,args.large_mib)),('sync',sync_and_grant),('swapped',swapped_grant),('scope',scope_and_limits),('revoked',revoked_grant)]:
            if args.scenario=='all' or args.scenario==name:audit(name,lambda:fn(base,args.binary.resolve()))
    summary['elapsedSeconds']=round(time.monotonic()-t,3)
    summary['counts']={s:sum(r['status']==s for r in CHECKS) for s in ['PASS','FAIL','BLOCKED']}
    args.output.parent.mkdir(parents=True,exist_ok=True);args.output.write_text(json.dumps(summary,indent=2,ensure_ascii=False))
    print('SUMMARY',summary['counts'],flush=True)
    return 1 if summary['counts']['FAIL'] else 0

if __name__=='__main__':raise SystemExit(main())
