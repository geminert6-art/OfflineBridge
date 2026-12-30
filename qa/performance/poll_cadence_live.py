#!/usr/bin/env python3
"""R11 real high-history held-pending cadence transition; synthetic loopback only."""
import argparse, contextlib, hashlib, json, pathlib, statistics, sys, tempfile, time, urllib.parse
from playwright.sync_api import sync_playwright, expect
ROOT=pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0,str(ROOT/'web'/'tests'))
from resilience_browser import Station, fresh_invite, join, sha
from live_browser import button, close, nav

class Local:
    def __init__(self,p,st):
        self.p=p; u=urllib.parse.urlsplit(st.ready['url']);self.origin=f'{u.scheme}://{u.netloc}'
    def get(self):
        r=self.p.request.get(self.origin+'/api/state?view=compact',timeout=10000)
        try: assert r.ok; return r.json()
        finally: r.dispose()
    def action(self,name,**args):
        r=self.p.request.post(self.origin+'/api/action',headers={'Origin':self.origin,'Content-Type':'application/json'},data={'action':name,**args},timeout=15000)
        try: assert r.ok, f'{name} HTTP {r.status}';return r.json()
        finally:r.dispose()
    def stage(self,name,body):
        q=urllib.parse.urlencode({'name':name,'size':len(body),'group':'r11-cadence'})
        r=self.p.request.post(self.origin+'/api/stage?'+q,headers={'Origin':self.origin,'Content-Type':'application/octet-stream'},data=body,timeout=20000)
        try:
            assert r.status==201;s=r.json();assert s['sha256']==hashlib.sha256(body).hexdigest();return s['id']
        finally:r.dispose()

def contains(record,name):return any(f.get('path')==name for f in record.get('files') or [])
def fact(body):return (len(body),hashlib.sha256(body).hexdigest())
def main(args):
    out=pathlib.Path(args.output);out.mkdir(parents=True,exist_ok=True);binary=pathlib.Path(args.peer).resolve();chrome=pathlib.Path(args.chrome).resolve();report={'kind':'R11 actual CLI peers, natural Chromium compact polling, synthetic high-history','binarySHA256':sha(binary),'status':'FAIL','checks':[],'intervals':{},'errors':[]}
    calls={'desktop':[],'mobile':[]};outside=[];http=[];expected={};held='held-poll.bin';holdbody=b'poll-context-fixture'*110400
    def ok(name,passed=True):
        assert passed,name;report['checks'].append(name);print('PASS',name,flush=True)
    def snap():
        path=out/'poll-cadence-results.json';temp=path.with_suffix('.tmp');temp.write_text(json.dumps(report,indent=2));temp.replace(path)
    try:
        with tempfile.TemporaryDirectory(prefix='ob-r11-cadence-') as td,sync_playwright() as pw,contextlib.ExitStack() as stack:
            st={};pages={};apis={}
            for n in calls:
                st[n]=Station(binary,pathlib.Path(td)/n,'Cadence fixture '+n);st[n].launch();stack.callback(st[n].stop)
            browser=pw.chromium.launch(executable_path=str(chrome),headless=True,args=['--no-sandbox','--disable-dev-shm-usage','--disable-background-networking','--disable-gpu','--renderer-process-limit=2']);stack.callback(browser.close)
            for n in calls:
                ctx=browser.new_context(viewport={'width':1440,'height':900} if n=='desktop' else {'width':393,'height':852},has_touch=n=='mobile',is_mobile=n=='mobile',device_scale_factor=1,reduced_motion='reduce')
                p=ctx.new_page();pages[n]=p;p.set_default_timeout(18000);apis[n]=Local(p,st[n])
                def request(r,n=n):
                    u=urllib.parse.urlsplit(r.url)
                    if u.scheme in ('http','https') and f'{u.scheme}://{u.netloc}'!=apis[n].origin:outside.append(n)
                    if u.path=='/api/state':
                        if urllib.parse.parse_qs(u.query).get('view')==['compact']:calls[n].append(time.monotonic())
                        else:report['errors'].append('unexpected full state request '+n)
                p.on('request',request);p.on('pageerror',lambda _,n=n:report['errors'].append('pageerror '+n));p.on('response',lambda r,n=n:http.append((n,r.status)) if r.status>=400 else None)
                st[n].open(p)
            a,b=pages['desktop'],pages['mobile'];la,lb=apis['desktop'],apis['mobile'];join(a,fresh_invite(b));button(b,'Review request').click();b.locator('#confirm-fingerprint').check();button(b,'Trust device').tap();a.get_by_text('Pairing complete. This device is now trusted.',exact=True).wait_for(timeout=25000);close(a);close(b)
            pid=lb.get()['self']['id']
            def wait(fn,label,seconds=50):
                until=time.monotonic()+seconds
                while time.monotonic()<until:
                    v=fn()
                    if v:return v
                    a.wait_for_timeout(250)
                raise AssertionError('timed out '+label)
            def send(name,body):return la.action('send',peerId=pid,files=[la.stage(name,body)])['id']
            htx=send(held,holdbody)
            h=wait(lambda:next((o for o in lb.get()['offers'] if contains(o,held) and o['status']=='pending'),None),'held pending');hid=h['id'];inbox=st['mobile'].inbox
            def intact():
                assert {p.name for p in inbox.iterdir()}==set(expected)
                assert all((inbox/n).stat().st_size==sz and sha(inbox/n)==digest for n,(sz,digest) in expected.items())
            for base in range(0,args.prefill,4):
                wave={};accepted=set()
                for i in range(base,min(base+4,args.prefill)):
                    name=f'pre-{i:04d}.txt';body=f'R11 synthetic real prefill {i}\n'.encode();wave[name]=(send(name,body),fact(body))
                def drain():
                    rs=lb.get()['offers']
                    for name,(tx,f) in wave.items():
                        if name in accepted:continue
                        rows=[o for o in rs if contains(o,name)]
                        if not rows:continue
                        assert len(rows)==1 and rows[0]['status']=='pending' and not (inbox/name).exists();assert rows[0]['files'][0]['sha256']==f[1]
                        lb.action('accept',id=rows[0]['id']);accepted.add(name)
                    if len(accepted)!=len(wave):return False
                    jobs=la.get()['transfers'];rs=lb.get()['offers'];return all(any(j['id']==tx and j['status']=='completed' for j in jobs) and any(contains(o,n) and o['status']=='completed' for o in rs) for n,(tx,_) in wave.items())
                wait(drain,'actual wave completion');expected.update({n:f for n,(_,f) in wave.items()});intact()
            state=lb.get();retained=sum(o['status']=='completed' for o in state['offers']);ok('Real high history pruned to finite receipts and every prior file still exact',args.prefill>192 and retained<=192 and retained<args.prefill and any(o['id']==hid and o['status']=='pending' for o in state['offers']) and not (inbox/held).exists());report['prefill']={'published':len(expected),'retained':retained};snap()
            la.action('settings',sendLimitKiB=64)
            for p in (a,b):nav(p,'Transfer desk');assert p.evaluate('document.visibilityState')=='visible'
            def window(label,seconds,wants,settle=3):
                a.wait_for_timeout(settle*1000);start=time.monotonic();a.wait_for_timeout(seconds*1000);end=time.monotonic();summary={}
                for n,mode in wants.items():
                    t=[v for v in calls[n] if start<=v<=end];g=[y-x for x,y in zip(t,t[1:])];assert len(g)>=(4 if mode=='quiet' else 6),(label,n,len(g));med=statistics.median(g);bounds=(1.85,3.6) if mode=='quiet' else (.95,1.85);summary[n]={'polls':len(t),'medianGapSeconds':round(med,3),'min':round(min(g),3),'max':round(max(g),3),'expected':mode};assert bounds[0]<=med<=bounds[1],(label,n,summary[n])
                report['intervals'][label]=summary;ok(label+' natural observed cadence');snap()
            window('Pending receiver / waiting sender both quiet',16,{'desktop':'quiet','mobile':'quiet'})
            rb=b.locator(f'[data-action="review-offer"][data-id="{hid}"]');rb.click();b.get_by_role('heading',name='Review incoming files',exact=True).wait_for();row=b.locator('.manifest-file').filter(has=b.get_by_text(held,exact=True));row.locator('summary').click();expect(row.locator('.hash')).to_have_text(fact(holdbody)[1]);assert not (inbox/held).exists()
            window('Open explicit receiver review fast; sender still waiting quiet',13,{'desktop':'quiet','mobile':'fast'})
            close(b);assert any(o['id']==hid and o['status']=='pending' for o in lb.get()['offers']);ok('Dismissed review did not accept or publish the held file')
            rb.click();b.get_by_role('heading',name='Review incoming files',exact=True).wait_for();button(b,'Accept files').click();expect(b.locator('dialog')).not_to_be_visible()
            window('Explicit acceptance resumes fast transfer polling on both sides',14,{'desktop':'fast','mobile':'fast'},settle=4)
            wait(lambda:any(j['id']==htx and j['status']=='completed' for j in la.get()['transfers']) and any(o['id']==hid and o['status']=='completed' for o in lb.get()['offers']),'paced transfer completion',90)
            expected[held]=fact(holdbody);intact();ok('Explicitly accepted held bytes and all prior files exact; no duplicate filename');report['verifiedPublishedFiles']={n:{'bytes':sz,'sha256':digest} for n,(sz,digest) in expected.items()}
            window('Completed history returns to quiet cadence',14,{'desktop':'quiet','mobile':'quiet'})
            ok('Exactly one held send plus all prefill jobs; no extra admission',len(la.get()['transfers'])==args.prefill+1)
            report['observedCompactBrowserPolls']={n:len(v) for n,v in calls.items()};ok('No ordinary full-state polling, runtime errors, unexpected HTTP or external requests',not report['errors'] and not outside and not http);report['status']='PASS'
    finally:snap()
    return 0 if report['status']=='PASS' else 1
if __name__=='__main__':
    ap=argparse.ArgumentParser();ap.add_argument('--peer',required=True);ap.add_argument('--chrome',required=True);ap.add_argument('--output',required=True);ap.add_argument('--prefill',type=int,default=200);raise SystemExit(main(ap.parse_args()))
