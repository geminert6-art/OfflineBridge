#!/usr/bin/env python3
"""Independent R4: production app API, actual processes + synthetic TLS peer.

Uses only private disposable loopback profiles/files; no application source
imports, no internal state modification, no real user files or secrets.
"""
from __future__ import annotations
import argparse
import datetime
import hashlib
import http.client
import json
import pathlib
import ssl
import tempfile
import time
import uuid
from live_acceptance import (Peer, SyntheticClient, check, wait, audit, CHECKS, REPORT, peers, pairing,
    stage_send, approve, current_pending, fingerprint, inventory)


def obj(path,data):
    return {'path':path,'size':len(data),'sha256':hashlib.sha256(data).hexdigest()}

def profile(p,pid):
    return next(x for x in p.state()['profiles'] if x['id']==pid)

def background(p,pid,mode):
    p.action('setAutoMode',profileId=pid,autoMode=mode,confirmAuto=(mode=='safe'))

def request_auto(p,pid):
    code,body=p.request('/api/action','POST',{'action':'checkAuto','profileId':pid})
    # Five-second timer may have already started this same local action.
    if code==200:return
    check('auto check admitted or already checking same profile',code==400 and 'already running' in (body or {}).get('error',''))

def autostate(p,pid):
    return p.state().get('auto',{}).get(pid,{})

def accepted_sync(p,pid):
    return [x for x in p.state()['offers'] if x.get('profileId')==pid and x.get('syncReview')]

def get_batches(p,pid):
    return current_pending(p,pid)

def finish_manual(p,pid,apply=False):
    offers=wait(lambda:get_batches(p,pid),'explicit sync offer waiting')
    done=[]
    for o in offers:
        p.action('accept',id=o['id'])
        wait(lambda:p.offer(o['id']).get('status')=='completed','sync staging completed')
        review=p.action('reviewIncoming',id=o['id'])
        if apply:p.action('commitIncoming',profileId=pid,planId=review['planId'])
        done.append((o,review))
    return done

def auto_real(base,binary):
    with peers(base,binary,'auto-real') as (p1,p2):
        # Real app elects one initiator deterministically.
        a,b=sorted((p1,p2),key=lambda p:p.id)
        pairing(a,b)
        ar=base/'automatic-a';br=base/'automatic-b';ar.mkdir();br.mkdir()
        initial={'story.txt':b'Original shared story','delete.txt':b'Shared deleted later','conflict.txt':b'Shared conflict base'}
        for fn,data in initial.items():
            (ar/fn).write_bytes(data);(br/fn).write_bytes(data)
        pa=a.action('addProfile',peerId=b.id,name='Background QC',root=str(ar))['id']
        pb=b.action('addProfile',peerId=a.id,name='Background QC',root=str(br))['id']
        check('fresh folder links never opt into background transfers',profile(a,pa).get('autoMode','off')=='off' and profile(b,pb).get('autoMode','off')=='off')
        code,_=a.request('/api/action','POST',{'action':'setAutoMode','profileId':pa,'autoMode':'safe','confirmAuto':False})
        check('locally enabling Safe requires explicit confirmation',code==400 and profile(a,pa).get('autoMode','off')=='off')
        code,_=a.request('/api/action','POST',{'action':'setAutoMode','profileId':pa,'autoMode':'safe','confirmAuto':True})
        check('Safe cannot be enabled before manual matching grant comparison',code==400)
        for p,pid in [(a,pa),(b,pb)]:p.action('previewSync',id=pid)
        code,_=a.request('/api/action','POST',{'action':'checkAuto','profileId':pa})
        check('Check now rejects Off mode',code==400)
        (ar/'addition-a.txt').write_bytes(b'New from A')
        (br/'addition-b.txt').write_bytes(b'New from B')
        (ar/'story.txt').write_bytes(b'Story revised in one authorized folder')
        (ar/'delete.txt').unlink()
        (ar/'conflict.txt').write_bytes(b'A divergence')
        (br/'conflict.txt').write_bytes(b'B divergence')
        bgA=inventory(ar);bgB=inventory(br)
        background(a,pa,'review')
        request_auto(a,pa)
        st=wait(lambda:(x if (x:=autostate(a,pa)).get('state')=='waiting' else None),'review mode against remote Off',timeout=20)
        check('remote Off yields explicit metadata-not-shared message', 'No file lists shared' in st.get('message',''), st.get('state'))
        check('Off/Review cannot cause any selected-folder change or pending job',inventory(ar)==bgA and inventory(br)==bgB and not a.state()['transfers'] and not b.state()['transfers'])
        background(b,pb,'review')
        request_auto(a,pa)
        st=wait(lambda:(x if (x:=autostate(a,pa)).get('state')=='review' and x.get('changes',0)>=5 else None),'bilateral Review report',timeout=20)
        check('Review on both computes inspected change count with zero payload jobs',st['manual']==st['changes'] and not a.state()['transfers'] and not b.state()['transfers'],{'changes':st['changes'],'manual':st['manual']})
        check('Review mode leaves all user bytes alone',inventory(ar)==bgA and inventory(br)==bgB)
        background(a,pa,'safe')
        request_auto(a,pa)
        st=wait(lambda:(x if (x:=autostate(a,pa)).get('state')=='waiting' and 'not enabled safe' in x.get('message','') else None),'bilateral Safe required',timeout=20)
        check('Safe/Review mismatch queues no data', not a.state()['transfers'] and not b.state()['transfers'] and inventory(ar)==bgA and inventory(br)==bgB)
        background(b,pb,'safe')
        request_auto(a,pa)
        wait(lambda:(ar/'addition-b.txt').is_file() and (br/'addition-a.txt').is_file() and (br/'story.txt').read_bytes()==(ar/'story.txt').read_bytes(),'safe bilateral added and revised files applied',timeout=45)
        check('real Safe automatic add and reverse add, unchanged baseline replace exact bytes',(ar/'addition-b.txt').read_bytes()==b'New from B' and (br/'addition-a.txt').read_bytes()==b'New from A' and (br/'story.txt').read_bytes()==b'Story revised in one authorized folder')
        check('Safe mode never propagated conflict or deletion', not (ar/'delete.txt').exists() and (br/'delete.txt').read_bytes()==initial['delete.txt'] and (ar/'conflict.txt').read_bytes()==b'A divergence' and (br/'conflict.txt').read_bytes()==b'B divergence')
        # Replaced baseline remains mechanically restorable by local action.
        versions=b.action('listVersions',profileId=pb,path='story.txt')
        vid=versions[0].get('id') or versions[0].get('versionId')
        b.action('restoreVersion',profileId=pb,path='story.txt',versionId=vid,targetPath='restored-story.txt')
        check('automatic replacement retains exact old content as recoverable version',(br/'restored-story.txt').read_bytes()==initial['story.txt'] and (br/'story.txt').read_bytes()!=initial['story.txt'])
        for p,pid in [(a,pa),(b,pb)]:background(p,pid,'off')
        wait(lambda:all(j['status']=='completed' for j in a.state()['transfers']+b.state()['transfers']),'actual completed auto job receipts',timeout=20)
        check('completed automatic jobs are visibly distinguished from manual',all(j.get('auto') is True for j in a.state()['transfers']+b.state()['transfers']))
        states=a.state()['transfers']+b.state()['transfers']
        check('local state does not expose transient permit or ancestry as transfer UI metadata',all('ancestors' not in j and not isinstance(j.get('auto'),dict) for j in states))
        REPORT['autoReal']={'localOffers':len(a.state()['offers']),'otherOffers':len(b.state()['offers']),'completedJobs':len(states)}

# Verify consent-header behavior and exact operation permit at the real wire
# boundary, not by copying product private internals. TLS pin independently
# checked before the test sends any request.
def wire(c,p,path,data=None,headers=None,method='POST'):
    host,port=p.addr.split(':');assert host=='127.0.0.1'
    ctx=ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT);ctx.minimum_version=ssl.TLSVersion.TLSv1_3
    ctx.check_hostname=False;ctx.verify_mode=ssl.CERT_NONE;ctx.load_cert_chain(c.cert,c.key)
    conn=http.client.HTTPSConnection(host,int(port),context=ctx,timeout=12)
    try:
        conn.connect()
        if hashlib.sha256(conn.sock.getpeercert(binary_form=True)).hexdigest()!=p.id:raise AssertionError('pin mismatch')
        raw=data if isinstance(data,bytes) else json.dumps(data).encode() if data is not None else None
        h={'Content-Type':'application/json'}
        if headers:h.update(headers)
        conn.request(method,path,body=raw,headers=h)
        r=conn.getresponse();body=r.read(12<<20)
        try:v=json.loads(body)
        except Exception:v=None
        return r.status,v
    finally:conn.close()

def grant():
    return uuid.uuid4().hex

class AutoSynthetic:
    def __init__(self,base,binary):
        self.peers=__import__('live_acceptance').fresh(base,binary,'auto-wire')
        self.b=max(self.peers,key=lambda p:p.id)
        # Generate only synthetic local certificates. Lower identity is designated initiator.
        self.c=None
        for i in range(64):
            c=SyntheticClient(base/f'wire-identity-{i}')
            if c.id<self.b.id:self.c=c;break
        if self.c is None:raise RuntimeError('unable to select synthetic coordinator')
        self.c.trust(self.b)
        self.root=base/'wire-root';self.root.mkdir()
        self.orig={'story.txt':b'Common original text','other.txt':b'Shared baseline file'}
        for fn,value in self.orig.items():(self.root/fn).write_bytes(value)
        self.name='Wire folder grant'
        self.profile=self.b.action('addProfile',peerId=self.c.id,name=self.name,root=str(self.root))['id']
        self.source=grant();self.sepoch=grant()
        self.probe={'name':self.name,'grantId':self.profile,'sourceGrantId':self.source}
        code,val=wire(self.c,self.b,'/v1/sync/compare',{'name':self.name,'sourceGrantId':self.source,'files':{k:obj(k,v) for k,v in self.orig.items()}})
        check('manual comparison binds exact source/destination grants',code==200 and val['grantId']==self.profile)
    def close(self):
        for p in self.peers:p.close()
    def mode(self,mode):
        background(self.b,self.profile,mode)
    def current(self):
        return profile(self.b,self.profile)
    def probe_epoch(self):
        code,val=wire(self.c,self.b,'/v1/sync/background',self.probe)
        check('consent probe yields mode + epoch only, not manifest',code==200 and set(val)=={'grantId','mode','epoch'})
        return val
    def hdr(self,epoch):
        return {'X-OfflineBridge-Background':'1','X-OfflineBridge-Grant-ID':self.profile,'X-OfflineBridge-Source-Grant':self.source,'X-OfflineBridge-Consent-Epoch':epoch}
    def compare(self,remote,auto=True,epoch=None):
        epoch=epoch or self.probe_epoch()['epoch']
        data={**self.probe,'background':True,'targetEpoch':epoch,'files':{k:obj(k,v) for k,v in remote.items()}}
        if auto:data['auto']={'sourceGrantId':self.source,'sourceEpoch':self.sepoch}
        return wire(self.c,self.b,'/v1/sync/compare',data,self.hdr(epoch))
    def offer(self,permit,fn,payload,ancestor,**overrides):
        data={'profile':self.name,'grantId':self.profile,'sourceGrantId':self.source,'clientId':grant(),'files':[obj(fn,payload)],'ancestors':{fn:obj(fn,ancestor) if ancestor is not None else None},'auto':{'sessionId':permit['sessionId'],'sourceEpoch':self.sepoch,'targetEpoch':permit['epoch']}}
        data.update(overrides)
        return wire(self.c,self.b,'/v1/offer',data)
    def await_approved(self,o):
        wait(lambda:self.b.offer(o['id']).get('status')=='approved','automatic receipt locally authorized',timeout=16)
    def chunk(self,o,fn,offset,data):
        return self.c.chunk(self.b,o['id'],fn,offset,data)
    def complete(self,o,fn,data):
        self.await_approved(o)
        code,_=self.chunk(o,fn,0,data)
        check('exact auto-authorized bytes accepted into private stage',code==200)
        code,_=self.c.finish(self.b,o['id'],fn)
        check('staging digest valid, complete payload receipt',code==200)
    def discard(self,o):
        info=self.b.offer(o['id'])
        if info.get('status') in ('pending','approved'):self.b.action('cancel',id=o['id'])
        elif info.get('status')=='completed':self.b.action('discardSyncReceipt',id=o['id'])

def auto_wire(base,binary):
    f=AutoSynthetic(base,binary)
    try:
        b=f.b;c=f.c
        code,ans=wire(c,b,'/v1/sync/background',f.probe)
        check('Off background probe denied, no filenames returned',code==403 and 'files' not in ans)
        # A guarded background request with malformed body receives a consent
        # denial rather than JSON processing, demonstrating check-before-decode.
        code,ans=wire(c,b,'/v1/sync/compare',b'not-json',f.hdr(f.current()['autoEpoch']))
        check('Off rejects background permission headers before parsing manifest body',code==403)
        f.mode('review')
        epoch=f.probe_epoch()['epoch']
        code,ans=wire(c,b,'/v1/sync/compare',b'not-json',f.hdr(grant()))
        check('stale or invented background consent epoch denied before manifest parse',code==403)
        remote={'story.txt':b'New remote story','other.txt':f.orig['other.txt'],'added.txt':b'New data'}
        code,res=f.compare(remote,auto=False,epoch=epoch)
        check('Review grants metadata only, no automatic session',code==200 and res['auto']['mode']=='review' and not res['auto'].get('sessionId') and not b.state()['offers'])
        f.mode('safe')
        epoch2=f.probe_epoch()['epoch']
        check('mode transition rotates consent epoch',epoch2!=epoch)
        code,res=f.compare(remote,auto=True,epoch=epoch)
        check('old epoch remains invalid after Safe opt-in',code==403)
        code,res=f.compare(remote,auto=True,epoch=epoch2)
        check('Safe independently grants session only exact computed paths',code==200 and {'added.txt','story.txt'}=={x['path'] for x in res['auto']['allowReceive']})
        permit=res['auto']
        # Independent permit negative tests; none should admit an offer.
        validAuto={'sessionId':permit['sessionId'],'sourceEpoch':f.sepoch,'targetEpoch':permit['epoch']}
        for invalid,label in [({**validAuto,'sessionId':grant()},'fabricated session'),({**validAuto,'sourceEpoch':grant()},'different source epoch'),({**validAuto,'targetEpoch':grant()},'different target epoch')]:
            code,_=f.offer(permit,'story.txt',remote['story.txt'],f.orig['story.txt'],auto=invalid)
            check(label+' rejected',code==403)
        code,_=f.offer(permit,'unlisted.txt',b'Not in comparison',None)
        check('unreviewed path cannot use genuine permit',code==403)
        code,_=f.offer(permit,'story.txt',b'Hash not in comparison',f.orig['story.txt'])
        check('unreviewed content cannot use genuine permit',code==403)
        code,_=f.offer(permit,'story.txt',remote['story.txt'],f.orig['story.txt'],sourceGrantId=grant())
        check('forged source grant not authorized',code==403)
        code,_=f.offer(permit,'story.txt',remote['story.txt'],f.orig['story.txt'],ancestors={})
        check('missing per-file ancestor proof denied',code==400)
        # A forged but syntactically legal ancestor can at most leave private
        # staging for manual review. No auto primary write is ever allowed.
        code,o=f.offer(permit,'story.txt',remote['story.txt'],b'Nonmatching alleged ancestor')
        if code==201:
            f.complete(o,'story.txt',remote['story.txt'])
            wait(lambda:b.offer(o['id']).get('autoReviewReason') or b.offer(o['id']).get('applied'),'forged ancestry auto decision',timeout=16)
            status=b.offer(o['id'])
            check('mismatched ancestry cannot auto-replace existing primary',not status.get('applied') and (f.root/'story.txt').read_bytes()==f.orig['story.txt'],{'requiresManual':bool(status.get('autoReviewReason'))})
            f.discard(o)
        else:check('mismatched ancestor denied at admission',code>=400)
        # New comparison + exact permitted one-sided replace.
        code,res=f.compare(remote)
        check('fresh comparison produces new session',code==200 and res['auto']['sessionId']!=permit['sessionId'])
        permit2=res['auto']
        code,o=f.offer(permit2,'story.txt',remote['story.txt'],f.orig['story.txt'])
        check('matching exact permitted offer admitted',code==201)
        f.complete(o,'story.txt',remote['story.txt'])
        wait(lambda:b.offer(o['id']).get('applied'),'matching auto offer applied',timeout=17)
        check('only correct matching prior version changed',(f.root/'story.txt').read_bytes()==remote['story.txt'])
        # Existing permit claims cannot be reused by a fresh client ID.
        code,_=f.offer(permit2,'story.txt',remote['story.txt'],f.orig['story.txt'])
        check('already claimed exact path cannot be re-offered under new ID',code>=400)
        # Build a new session with 'added' still missing; acknowledge partial
        # then kill receiver. Its session must not persist or mutate live root.
        code,res=f.compare(remote)
        check('second independent Safe session can authorize still-missing new path',code==200)
        p3=res['auto']
        code,o=f.offer(p3,'added.txt',remote['added.txt'],None)
        check('authorized new path offer pending or accepted',code==201)
        f.await_approved(o)
        code,ans=f.chunk(o,'added.txt',0,remote['added.txt'][:2])
        check('actual nonzero private offset committed before abrupt process kill',code==200 and ans['offset']==2)
        b.restart(force=True)
        code,_=f.chunk(o,'added.txt',2,remote['added.txt'][2:])
        check('stale automatic session cannot resume writes after process restart',code==403 and not (f.root/'added.txt').exists())
        code,_=c.finish(b,o['id'],'added.txt')
        check('stale automatic offer cannot finalize after restart',code>=400 and not (f.root/'added.txt').exists())
        wait(lambda:b.offer(o['id']).get('autoReviewReason'),'interrupted auto receives manual-review status',timeout=16)
        check('interrupted auto offer surfaced with review reason, no false apply',not b.offer(o['id']).get('applied'))
        f.discard(o)
        f.mode('off')
        code,_=wire(c,b,'/v1/sync/background',f.probe)
        check('local Off revokes subsequent metadata consent',code==403)
    finally:f.close()

def explicit_conflict(base,binary):
    with peers(base,binary,'choices') as (a,b):
        pairing(a,b)
        ar=base/'choice-a';br=base/'choice-b';ar.mkdir();br.mkdir()
        original=b'Shared initial'
        (ar/'story.txt').write_bytes(original);(br/'story.txt').write_bytes(original)
        pa=a.action('addProfile',peerId=b.id,name='Choice QC',root=str(ar))['id'];pb=b.action('addProfile',peerId=a.id,name='Choice QC',root=str(br))['id']
        a.action('previewSync',id=pa);b.action('previewSync',id=pb)
        alpha=b'Edited independently on desk';beta=b'Edited independently on phone'
        (ar/'story.txt').write_bytes(alpha);(br/'story.txt').write_bytes(beta)
        plan=a.action('previewSync',id=pa)
        a.action('applySync',id=pa,planId=plan['planId'])
        oA,reviewA=finish_manual(a,pa)[0];oB,reviewB=finish_manual(b,pb)[0]
        ra=next(x for x in reviewA['incoming'] if x.get('original')=='story.txt');rb=next(x for x in reviewB['incoming'] if x.get('original')=='story.txt')
        check('actual conflict review exposes deliberate peer-choice alternate and backup default',ra['kind']=='conflict' and rb['kind']=='conflict' and 'use-peer' in rb['choices'])
        code,_=b.request('/api/action','POST',{'action':'commitIncoming','profileId':pb,'planId':reviewB['planId'],'choices':{'story.txt':'use-peer'},'confirmConflict':False})
        check('off-default choice requires explicit local confirmation and has no effects',code==400 and (br/'story.txt').read_bytes()==beta)
        b.action('commitIncoming',profileId=pb,planId=reviewB['planId'],choices={'story.txt':'use-peer'},confirmConflict=True)
        check('explicit Use peer writes agreed primary, selected old local bytes recoverable',(br/'story.txt').read_bytes()==alpha)
        versions=b.action('listVersions',profileId=pb,path='story.txt')
        vid=versions[0].get('id') or versions[0].get('versionId')
        b.action('restoreVersion',profileId=pb,path='story.txt',versionId=vid,targetPath='restored-beta.txt')
        check('explicit resolution version actually contains former primary',(br/'restored-beta.txt').read_bytes()==beta and (br/'story.txt').read_bytes()==alpha)
        # Primary versions converge at alpha; beta is an old reverse offer
        # with an older captured common baseline. It must not now become a
        # "replace unchanged baseline" action for alpha.
        a.action('previewSync',id=pa);b.action('previewSync',id=pb)
        stale=a.action('reviewIncoming',id=oA['id'])
        old=next(x for x in stale['incoming'] if x.get('original')=='story.txt')
        check('old reverse offer after primary convergence not relabeled safe replacement',old['kind'] not in ('replace','add','resolve-primary') and old['target']!='story.txt',{'kind':old['kind']})
        a.action('commitIncoming',profileId=pa,planId=stale['planId'])
        check('stale reverse default preserves converged primary and separately retains beta', (ar/'story.txt').read_bytes()==alpha and any(p.is_file() and not p.name.startswith('.offlinebridge') and p.name!='story.txt' and p.read_bytes()==beta for p in ar.iterdir()))
        # Re-review and stale choice plus partial status with independent simple fixture.
        (ar/'story.txt').write_bytes(b'Fresh alpha edit')
        (br/'story.txt').write_bytes(b'Fresh beta edit')
        plan=a.action('previewSync',id=pa);a.action('applySync',id=pa,planId=plan['planId'])
        pendingB=get_batches(b,pb)
        # Only receive chosen offer for story, other reverse direction remains awaiting explicit decision.
        wait(lambda:get_batches(b,pb),'new explicit conflict receipt')
        offer=next(o for o in get_batches(b,pb) if any(x['path']=='story.txt' for x in o['files']))
        b.action('accept',id=offer['id'])
        wait(lambda:b.offer(offer['id']).get('status')=='completed','new conflict staged')
        r=b.action('reviewIncoming',id=offer['id'])
        (br/'story.txt').write_bytes(b'Third edit after review')
        code,ans=b.request('/api/action','POST',{'action':'commitIncoming','profileId':pb,'planId':r['planId'],'choices':{'story.txt':'use-peer'},'confirmConflict':True})
        check('stale explicit choice after later local edit does not overwrite',code==400 and (br/'story.txt').read_bytes()==b'Third edit after review')
        check('failure returns honest partial result or no effect, not success',isinstance(ans,dict) and bool(ans.get('error')))

def partial_and_cleanup(base,binary):
    with peers(base,binary,'partial') as (a,b):
        pairing(a,b)
        ar=base/'partial-root-a';br=base/'partial-root-b';ar.mkdir();br.mkdir()
        (ar/'a-new.txt').write_bytes(b'First file')
        (ar/'z-new.txt').write_bytes(b'Second file')
        pa=a.action('addProfile',peerId=b.id,name='Partial QC',root=str(ar))['id'];pb=b.action('addProfile',peerId=a.id,name='Partial QC',root=str(br))['id']
        plan=a.action('previewSync',id=pa);a.action('applySync',id=pa,planId=plan['planId'])
        o,r=finish_manual(b,pb)[0]
        # Already-transferred copy protected from clearing history; pending review stays.
        b.action('clearHistory')
        check('clear history cannot discard unapplied verified receipt',b.offer(o['id']).get('syncReview') is True)
        actions=r['incoming']
        first,second=actions[0]['target'],actions[1]['target']
        (br/second).write_bytes(b'Concurrent unrelated destination')
        code,v=b.request('/api/action','POST',{'action':'commitIncoming','profileId':pb,'planId':r['planId']})
        check('partial application truthfully reports failed second item',code==400 and first in v.get('partial',{}).get('applied',[]) and second not in v.get('partial',{}).get('applied',[]))
        check('verified first file preserved and later unrelated edit untouched',(br/first).read_bytes()==(ar/first).read_bytes() and (br/second).read_bytes()==b'Concurrent unrelated destination')
        r2=b.action('reviewIncoming',id=o['id'])
        check('retry review recognizes terminal first-file receipt rather than overwriting it',any(x.get('alreadyApplied') or x['kind']=='already-applied' for x in r2['incoming']))
        b.action('commitIncoming',profileId=pb,planId=r2['planId'])
        check('review retry safely retains both competing bytes', (br/second).read_bytes()==b'Concurrent unrelated destination' and any(x.is_file() and not x.name.startswith('.offlinebridge') and x.name!=second and x.read_bytes()==(ar/second).read_bytes() for x in br.iterdir()))
        # Manual transfer pacing measured only on loopback. Speed limit controls
        # one outbound job, not all traffic or physical Wi-Fi capacity.
        a.action('settings',sendLimitKiB=512)
        check('speed setting persisted in actual service state',a.state()['settings']['sendLimitKiB']==512)
        src=base/'paced';src.mkdir();file=src/'payload.bin'
        file.write_bytes(bytes(range(256))*8192)
        j,offer=stage_send(a,b,src)
        stageid=next(s['id'] for s in a.state()['staged'] if s['path']=='payload.bin')
        code,_=a.request('/api/action','POST',{'action':'discardStage','id':stageid})
        check('active queued stage cannot be discarded',code>=400)
        before=time.monotonic()
        approve(a,b,j,offer)
        wall=time.monotonic()-before
        check('configured per-job 512 KiB/s controls 2 MiB transfer wall time',wall>=3.7 and (b.inbox/'payload.bin').read_bytes()==file.read_bytes(),{'seconds':round(wall,3),'rateMiBps':round(2/wall,3)})
        REPORT['paced']={'configuredKiBps':512,'bytes':file.stat().st_size,'approvalToCompleteSeconds':round(wall,3)}
        a.action('clearFinishedStaging')
        check('terminal staging removable while receiver published bytes remain exact',not any(s['id']==stageid for s in a.state()['staged']) and (b.inbox/'payload.bin').read_bytes()==file.read_bytes())

def main():
    p=argparse.ArgumentParser();p.add_argument('--binary',required=True,type=pathlib.Path);p.add_argument('--output',required=True,type=pathlib.Path);p.add_argument('--scenario',choices=['all','real','wire','choices','partial'],default='all')
    args=p.parse_args();start=time.monotonic()
    info={'utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'kind':'Independent advanced black-box QC real production CLI via loopback','binary':fingerprint(args.binary),'checks':CHECKS,'measurements':REPORT}
    with tempfile.TemporaryDirectory(prefix='offlinebridge-advanced-qc-') as tmp:
        root=pathlib.Path(tmp)
        for key,fn in [('real',auto_real),('wire',auto_wire),('choices',explicit_conflict),('partial',partial_and_cleanup)]:
            if args.scenario in ('all',key):audit(key,lambda:fn(root,args.binary.resolve()))
    info['elapsedSeconds']=round(time.monotonic()-start,3)
    info['counts']={s:sum(x['status']==s for x in CHECKS) for s in ('PASS','FAIL','BLOCKED')}
    args.output.parent.mkdir(parents=True,exist_ok=True)
    args.output.write_text(json.dumps(info,indent=2))
    print('SUMMARY',info['counts'],flush=True)
    return int(bool(info['counts']['FAIL']))

if __name__=='__main__':raise SystemExit(main())
