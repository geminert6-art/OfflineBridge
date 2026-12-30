#!/usr/bin/env python3
"""Verify desktop process-restart/resume with two real loopback-only peers.

A synthetic 96 MiB file is explicitly selected, staged, offered and accepted.
This never accesses external networks or existing app state. No pins, tokens,
cookies, absolute user paths or file contents enter the resulting evidence.
"""
import argparse, hashlib, http.client, http.cookiejar, json, os, pathlib
import subprocess, tempfile, time, urllib.parse, urllib.request

def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('binary',type=pathlib.Path);p.add_argument('--mib',type=int,default=96)
    a=p.parse_args();binary=a.binary.resolve(strict=True)
    if not 32<=a.mib<=512:raise SystemExit('Choose 32..512 MiB of synthetic fixture data')
    size=a.mib*1024*1024;started=time.monotonic();checks=[]
    def ok(name,test):
        if not test:raise AssertionError(name)
        checks.append(name)
    def wait(fn,timeout=20,interval=.04):
        deadline=time.monotonic()+timeout
        while time.monotonic()<deadline:
            v=fn()
            if v:return v
            time.sleep(interval)
        raise TimeoutError('expected app state did not appear')
    children=[]
    with tempfile.TemporaryDirectory(prefix='offlinebridge-transfer-shutdown-') as td:
        root=pathlib.Path(td)
        def launch(label,seq,listen='127.0.0.1:0'):
            state=root/(label+'-state');inbox=root/(label+'-inbox');ready=root/(label+'-'+str(seq)+'.json')
            args=[str(binary),'--state-dir',str(state),'--inbox',str(inbox),'--name',label,'--listen',listen,'--disable-discovery','--no-open','--ready-file',str(ready)]
            proc=subprocess.Popen(args,stdout=subprocess.DEVNULL,stderr=subprocess.PIPE);children.append(proc)
            wait(lambda: ready.exists(),timeout=10)
            record=json.loads(ready.read_text('utf-8'));u=urllib.parse.urlsplit(record['url']);origin=u.scheme+'://'+u.netloc
            client=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
            client.open(record['url'],timeout=3).read()
            def snapshots():return json.load(client.open(origin+'/api/state',timeout=5))
            def action(name,**kwargs):
                r=urllib.request.Request(origin+'/api/action',data=json.dumps(dict(action=name,**kwargs)).encode(),headers={'Content-Type':'application/json','Origin':origin},method='POST')
                return json.load(client.open(r,timeout=20))
            return dict(proc=proc,record=record,origin=origin,client=client,state=snapshots,action=action,inbox=inbox)
        try:
            A=launch('Desk',1);B=launch('Phone-workspace',1)
            key=B['action']('createInvite')['invitation'];A['action']('pair',invitation=key)
            pending=wait(lambda:next((q for q in B['state']()['pairRequests'] if q['direction']=='incoming' and q['status']=='pending'),None))
            B['action']('approvePair',id=pending['id'])
            wait(lambda:len(A['state']()['peers'])==1 and len(B['state']()['peers'])==1)
            ok('two distinct real TLS-paired application processes',A['record']['pid']!=B['record']['pid'] and A['record']['deviceId']!=B['record']['deviceId'])
            # Generate synthetic bytes using a small, repeated deterministic block.
            block=b''.join(hashlib.sha256(f'desktop-payload-{i}'.encode()).digest() for i in range(32768))
            h=hashlib.sha256();fixture=root/'selected-fixture.bin'
            with fixture.open('wb') as f:
                for _ in range(a.mib):f.write(block);h.update(block)
            digest=h.hexdigest()
            with fixture.open('rb') as f:
                path='/api/stage?'+urllib.parse.urlencode({'name':'restart-proof.bin','size':size,'group':'desktop-restart'})
                r=urllib.request.Request(A['origin']+path,data=f,headers={'Content-Type':'application/octet-stream','Content-Length':str(size),'Origin':A['origin']},method='POST')
                staged=json.load(A['client'].open(r,timeout=40))
            ok('selected input staged with expected checksum',staged['sha256']==digest)
            job=A['action']('send',peerId=B['record']['deviceId'],files=[staged['id']])
            offer=wait(lambda:next((x for x in B['state']()['offers'] if x['status']=='pending'),None))
            # Quit a sender while its waiting-for-consent job is durable.
            A['action']('quit');A['proc'].communicate(timeout=8)
            ok('explicit desktop quit stops an owner with pending work',A['proc'].returncode==0)
            A2=launch('Desk',2,A['record']['peerAddress'])
            job2=next(x for x in A2['state']()['transfers'] if x['id']==job['id'])
            ok('restart retained trust and the same resumable job',A2['record']['deviceId']==A['record']['deviceId'] and job2['status']=='paused' and job2['remoteId']==offer['id'])
            B['action']('accept',id=offer['id']);A2['action']('retry',id=job['id'])
            # Pause/kill only this synthetic child after peer has durably
            # committed at least one full chunk. SIGKILL models sudden loss.
            def progress():
                x=next(x for x in B['state']()['offers'] if x['id']==offer['id'])
                n=x['progress']['restart-proof.bin']['offset']
                return n if n>0 else None
            at=wait(progress,timeout=45,interval=.005)
            if at>=size:raise AssertionError('fixture finished before interruption; rerun with --mib 192')
            A2['proc'].kill();A2['proc'].communicate(timeout=8)
            partial=progress()
            ok('receiver retained a nonzero incomplete offset after abrupt stop',0<partial<size)
            A3=launch('Desk',3,A['record']['peerAddress'])
            state=A3['state']();resume=next(x for x in state['transfers'] if x['id']==job['id'])
            ok('abrupt restart did not duplicate identity, offer, or job',A3['record']['deviceId']==A['record']['deviceId'] and resume['remoteId']==offer['id'] and len(state['transfers'])==1)
            A3['action']('retry',id=job['id'])
            def complete():
                x=next(x for x in B['state']()['offers'] if x['id']==offer['id'])
                return x if x['status']=='completed' else None
            receipt=wait(complete,timeout=100)
            dest=B['inbox']/receipt['progress']['restart-proof.bin']['publishedPath']
            with dest.open('rb') as f:got=hashlib.file_digest(f,'sha256').hexdigest()
            ok('resumed destination has exact original length and SHA-256',dest.stat().st_size==size and got==digest)
            ok('one visible receiver file and one approved offer',len([x for x in B['inbox'].iterdir() if not x.name.startswith('.')])==1 and len(B['state']()['offers'])==1)
            A3['action']('quit');B['action']('quit');A3['proc'].communicate(timeout=8);B['proc'].communicate(timeout=8)
            ok('both owners stop cleanly after completing transfer',A3['proc'].returncode==0 and B['proc'].returncode==0)
        finally:
            for proc in children:
                if proc.poll() is None:proc.kill()
                proc.communicate(timeout=8)
    print(json.dumps({'status':'pass','count':len(checks),'checks':checks,'payloadBytes':size,'durableOffsetAfterAbruptStop':partial,'seconds':round(time.monotonic()-started,3),'binarySHA256':hashlib.sha256(binary.read_bytes()).hexdigest()},indent=2))
if __name__=='__main__':main()
