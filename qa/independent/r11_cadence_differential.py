#!/usr/bin/env python3
"""Independent matched short natural cadence comparison, two real binaries.

Same synthetic receipt history on each isolated pair, actual held pending,
real Chromium authenticated local UI. No cold package/native claims.
"""
from __future__ import annotations
import argparse,concurrent.futures,datetime as dt,hashlib,json,pathlib,sys,tempfile,time,urllib.parse
from playwright.sync_api import sync_playwright,expect
from live_acceptance import Peer,pairing,stage_send,wait
from browser_acceptance import new_ui_link
from fixtures import fingerprint
P=pathlib.Path
R10_SHA='695b7315bbd1299466acc0f8d1e8e4d6e4d426efb3299c205208be0c3430bc5e'
class Failure(Exception):pass
def require(v,label):
    if not v:raise Failure(label)

class CompactObserver:
    def __init__(self,page):
        self.cdp=page.context.new_cdp_session(page);self.phase='warmup';self.pending={};self.rows=[];self.full=0
        self.cdp.send('Network.enable',{'maxPostDataSize':2048,'maxTotalBufferSize':2*1024*1024,'maxResourceBufferSize':256*1024})
        self.cdp.on('Network.requestWillBeSent',self.start)
        self.cdp.on('Network.dataReceived',self.data)
        self.cdp.on('Network.loadingFinished',self.finish)
        self.cdp.on('Network.loadingFailed',self.fail)
    def start(self,e):
        u=urllib.parse.urlsplit(e['request']['url'])
        if u.path!='/api/state':return
        if urllib.parse.parse_qs(u.query).get('view')!=['compact']:
            self.full+=1;return
        self.pending[e['requestId']]={'phase':self.phase,'start':e['timestamp'],'body':0}
    def data(self,e):
        q=self.pending.get(e['requestId'])
        if q is not None:q['body']+=e.get('dataLength',0)
    def finish(self,e):
        q=self.pending.pop(e['requestId'],None)
        if q is not None:self.rows.append(q)
    def fail(self,e):self.pending.pop(e['requestId'],None)
    def result(self,phase):
        rows=[r for r in self.rows if r['phase']==phase];times=[r['start'] for r in rows]
        delays=[(b-a)*1000 for a,b in zip(times,times[1:])]
        delays.sort()
        return {'compactRequests':len(rows),'decodedResponseBytes':sum(r['body'] for r in rows),
                'meanResponseBytes':round(sum(r['body'] for r in rows)/max(1,len(rows)),1),
                'medianGapMs':round(delays[len(delays)//2],1) if delays else None}

def make_pair(base,bin,records):
    a=Peer(bin,base/'peer-a','QC Cadence Sender');b=None
    try:
        b=Peer(bin,base/'peer-b','QC Cadence Receiver');pairing(a,b)
        src=base/'synthetic-input';src.mkdir()
        for i in range(records):
            name=f'prefill-{i:03}.txt';(src/name).write_bytes(f'synthetic prefill member {i}'.encode())
        jobs=[]
        # Real ordinary receipts, batch concurrent sends within existing server
        # limits; no internal state seeding, no provider/user files.
        for i in range(0,records,4):
            subset=[f'prefill-{j:03}.txt' for j in range(i,min(i+4,records))]
            for name in subset:
                s=a.stage(name,src/name);job=a.action('send',peerId=b.id,files=[s])['id'];jobs.append(job)
            for job in jobs[-len(subset):]:
                def pending():
                    rid=a.job(job).get('remoteId')
                    if rid:
                        row=b.offer(rid)
                        if row.get('status')=='pending':return rid
                    return None
                rid=wait(pending,'synthetic prefill pending')
                b.action('accept',id=rid)
            for job in jobs[-len(subset):]:
                wait(lambda:a.job(job).get('status')=='completed','synthetic completed sender')
                rid=a.job(job)['remoteId'];wait(lambda:b.offer(rid).get('status')=='completed','synthetic completed receiver')
        require(len(b.state()['offers'])==records and len(a.state()['transfers'])==records,'prefill did not retain matched ordinary history')
        require(all(fingerprint(src/n)==fingerprint(b.inbox/n) for n in [f'prefill-{j:03}.txt' for j in range(records)]),'prefill content mismatch')
        held='held-owner-review.bin';f=src/held;f.write_bytes((b'only publish this synthetic file after review\x00\xff'*60000)[:2*1024*1024+1]);job,offer=stage_send(a,b,src,[held])
        require(offer['status']=='pending' and not (b.inbox/held).exists(),'held receipt not pending')
        a.action('settings',sendLimitKiB=128)
        return a,b,src,held,job,offer
    except BaseException:
        a.close()
        if b:b.close()
        raise

def main():
    a=argparse.ArgumentParser();a.add_argument('--r10',type=P,required=True);a.add_argument('--r11',type=P,required=True);a.add_argument('--r11-sha',required=True)
    a.add_argument('--chrome',type=P,required=True);a.add_argument('--out',type=P,required=True)
    a.add_argument('--prefill',type=int,default=64)
    args=a.parse_args();require(16<=args.prefill<=96,'short test prefill outside bounds')
    report={'kind':'Paired genuine exact R10/R11 compact poll comparison, identical synthetic history and held pending receipts; actual Chromium desktop UI only',
            'utc':dt.datetime.now(dt.timezone.utc).isoformat(),'r10Sha256':fingerprint(args.r10)['sha256'],'r11Sha256':fingerprint(args.r11)['sha256'],'checks':[],
            'windows':{},'unexpectedExternalRequests':0,'runtimeErrors':0}
    require(report['r10Sha256']==R10_SHA and report['r11Sha256']==args.r11_sha,'unexpected production binary hash')
    out=args.out.resolve();require(not out.exists(),'output already exists')
    start=time.monotonic();pairs={}
    def save():
        report['elapsedSeconds']=round(time.monotonic()-start,3)
        report['counts']={k:sum(x['status']==k for x in report['checks']) for k in ('PASS','FAIL')}
        out.write_text(json.dumps(report,indent=2)+'\n')
    def ok(label,truth,detail=None):
        row={'name':label,'status':'PASS' if truth else 'FAIL'}
        if detail is not None:row['detail']=detail
        report['checks'].append(row);save();print(json.dumps(row),flush=True)
        require(truth,label)
    try:
        with tempfile.TemporaryDirectory(prefix='independent-r11-match-') as tmp,sync_playwright() as pw:
            root=P(tmp)
            with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
                pending={label:pool.submit(make_pair,root/label,bin.resolve(),args.prefill) for label,bin in (('r10',args.r10),('r11',args.r11))}
                for label,f in pending.items():pairs[label]=f.result()
            ok('matched prefill real ordinary receipts independently exact, same held pending status and names',True,{'completedPerReceiver':args.prefill,'heldPerReceiver':1})
            browser=pw.chromium.launch(executable_path=str(args.chrome.resolve()),headless=True,args=['--no-sandbox','--disable-dev-shm-usage'])
            try:
                pages={};obs={}
                for label,(sender,rec,src,held,job,offer) in pairs.items():
                    p=browser.new_context(viewport={'width':1280,'height':800},reduced_motion='reduce').new_page()
                    p.set_default_timeout(10000)
                    def outside(req):
                        if not req.url.startswith(('http://127.0.0.1:','data:','blob:')):report['unexpectedExternalRequests']+=1
                    p.on('request',outside);p.on('pageerror',lambda _:report.__setitem__('runtimeErrors',report['runtimeErrors']+1))
                    observer=CompactObserver(p);obs[label]=observer;pages[label]=p
                    p.goto(new_ui_link(rec));p.get_by_role('heading',name='Transfer desk',exact=True).wait_for()
                pages['r11'].wait_for_timeout(4000)
                for x in obs.values():x.phase='idle-pending'
                pages['r11'].wait_for_timeout(42000)
                for x in obs.values():x.phase='between'
                pages['r11'].wait_for_timeout(900)
                m={label:x.result('idle-pending') for label,x in obs.items()};report['windows']['idle-pending']=m;save()
                old,new=m['r10'],m['r11']
                reduction=1-new['compactRequests']/max(1,old['compactRequests'])
                byte_reduction=1-new['decodedResponseBytes']/max(1,old['decodedResponseBytes'])
                ok('actual matched idle-held cadence changes while independent historical state remains present, reducing requests and decoded bytes by >=30%',old['compactRequests']>=28 and 15<=new['compactRequests']<=22 and reduction>=.30 and byte_reduction>=.30 and 900<=old['medianGapMs']<=1550 and 1950<=new['medianGapMs']<=2700,
                   {'old':old,'new':new,'requestReductionPercent':round(reduction*100,1),'byteReductionPercent':round(byte_reduction*100,1)})
                for label,(a0,b0,src0,held0,j0,o0) in pairs.items():
                    ok(label+' held owner approval still pending and no file published',b0.offer(o0['id'])['status']=='pending' and not (b0.inbox/held0).exists())
                sender,rec,src,held,job,offer=pairs['r11'];p=pages['r11'];w=obs['r11']
                p.get_by_role('button',name='Review',exact=True).first.click();p.get_by_role('heading',name='Review incoming files',exact=True).wait_for()
                p.locator('.manifest-file summary').click();expect(p.locator('.manifest-file .hash')).to_have_text(fingerprint(src/held)['sha256'])
                w.phase='review-open';p.wait_for_timeout(10000);w.phase='between';p.wait_for_timeout(500)
                v=w.result('review-open');report['windows']['review-open']=v
                ok('real open complete incoming review returns fast polling; exact hash visible, no premature copy',v['compactRequests']>=6 and 900<=v['medianGapMs']<=1650 and not (rec.inbox/held).exists(),v)
                p.get_by_role('button',name='Accept files',exact=True).click();expect(p.locator('dialog')).not_to_be_visible()
                wait(lambda:rec.offer(offer['id']).get('status')=='approved','explicit receive approval')
                p.wait_for_timeout(250)
                w.phase='transfer-active';p.wait_for_timeout(9000);w.phase='between'
                v=w.result('transfer-active');report['windows']['transfer-active']=v
                ok('actual approved rate-capped transfer returns fast cadence and remains under explicit owner approval',v['compactRequests']>=5 and 700<=v['medianGapMs']<=1650,v)
                wait(lambda:rec.offer(offer['id']).get('status')=='completed','actual received file',timeout=45)
                wait(lambda:sender.job(job).get('status')=='completed','actual sender receipt',timeout=45)
                p.wait_for_timeout(4300)
                ok('actual accepted transfer completes on both peers with exact independently verified bytes',fingerprint(src/held)==fingerprint(rec.inbox/held))
                w.phase='post-completion-idle';p.wait_for_timeout(10500);w.phase='between'
                v=w.result('post-completion-idle');report['windows']['post-completion-idle']=v
                ok('after real transfer completed, cadence returns to ordinary idle',3<=v['compactRequests']<=6 and 1950<=v['medianGapMs']<=2750,v)
                # Immediate explicit refresh works from lower cadence; it may
                # coalesce one active read but cannot wait for the idle timer.
                p.get_by_role('navigation',name='Workspace').get_by_role('button',name='Activity',exact=True).click()
                p.get_by_role('heading',name='Activity',exact=True).wait_for()
                w.phase='explicit-refresh';before=len(w.rows);p.get_by_role('button',name='Refresh',exact=True).click()
                p.wait_for_timeout(550);w.phase='between'
                ok('explicit manual refresh still produces compact request promptly, never full-state polling',len(w.rows)>before and w.result('explicit-refresh')['compactRequests']>=1 and sum(x.full for x in obs.values())==0)
                ok('no unexpected external browser request or script error, both views compact only',report['unexpectedExternalRequests']==0 and report['runtimeErrors']==0 and sum(x.full for x in obs.values())==0)
            finally:browser.close()
    except Exception as e:
        if not any(x['status']=='FAIL' for x in report['checks']):
            report['checks'].append({'name':'harness or application exception','status':'FAIL','detail':type(e).__name__})
        print(type(e).__name__,flush=True)
    finally:
        for a0,b0,*_ in pairs.values():a0.close();b0.close()
        save();print('TOTAL',report['counts'],flush=True)
    return int(bool(report['counts']['FAIL']))
if __name__=='__main__':sys.exit(main())
