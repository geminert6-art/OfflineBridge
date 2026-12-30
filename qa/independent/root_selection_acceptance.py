#!/usr/bin/env python3
"""Ordinary owner input and transfer checks against a shipped CLI, disposable loopback only."""
from __future__ import annotations
import argparse, datetime as dt, json, os, sys, tempfile, time
from pathlib import Path as P
from fixtures import fingerprint, inventory
from live_acceptance import peers, pairing, stage_send, wait

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--binary', type=P, required=True)
    ap.add_argument('--expected-sha',required=True)
    ap.add_argument('--output',type=P,required=True)
    ns = ap.parse_args()
    binary, out = ns.binary.resolve(), ns.output.resolve()
    report = {'kind':'Independent, disposable two-peer loopback root selection and receipt','binary':fingerprint(binary),'utc':dt.datetime.now(dt.timezone.utc).isoformat(),'checks':[]}
    assert report['binary']['sha256'] == ns.expected_sha
    start = time.monotonic()
    def save():
        report['counts']={s:sum(r['status']==s for r in report['checks']) for s in ('PASS','FAIL')}
        report['elapsedSeconds']=round(time.monotonic()-start,3)
        out.write_text(json.dumps(report,indent=2)+'\n')
    def check(label,ok,detail=None):
        rec={'name':label,'status':('PASS' if ok else 'FAIL')}
        if detail:rec['detail']=detail
        report['checks'].append(rec);save();print(rec['status'],label,flush=True)
        if not ok:raise AssertionError(label)
    try:
        with tempfile.TemporaryDirectory(prefix='offlinebridge-independent-roots-') as tmp:
            t=P(tmp); launch=t/'working-directory';launch.mkdir()
            existing=launch/'relative-selected';existing.mkdir();(existing/'untouched.txt').write_bytes(b'not selected')
            im=inventory(existing);cwd=os.getcwd();os.chdir(launch)
            try:
                with peers(t,binary,'independent') as (a,b):
                    pairing(a,b)
                    old=b.state()['settings']['receiveRoot']
                    for op,args in [('Local recovery',{'action':'startLocalRecovery','root':'relative-selected'}),
                                    ('Default Inbox',{'action':'settings','receiveRoot':'relative-selected'}),
                                    ('Adding folder link',{'action':'addProfile','root':'relative-selected','peerId':a.id,'name':'Literal folder'}),
                                    ('Explicit current directory',{'action':'startLocalRecovery','root':'.'})]:
                        code,data=b.request('/api/action','POST',args)
                        check(op+' rejects a relative path rather than using its real launcher folder',code==400 and 'absolute' in data.get('error','') and 'id' not in data)
                    check('no profile or default destination changed; relative fixture unchanged',not b.state()['profiles'] and b.state()['settings']['receiveRoot']==old and inventory(existing)==im)
                    exact=t/' Inbox ';ordinary=t/'Inbox';exact.mkdir();ordinary.mkdir()
                    (ordinary/'keep.txt').write_bytes(b'ordinary sibling');before=inventory(ordinary)
                    b.action('settings',receiveRoot=str(exact))
                    check('Inbox selection preserves leading/trailing basename spaces and not ordinary sibling',b.state()['settings']['receiveRoot']==str(exact))
                    g=b.action('startLocalRecovery',root=str(exact))
                    check('independently selected literal folder gets only a local, non-Safe recovery grant',g['folder']==str(exact) and not g['linkedFolder'] and not g['autoMayShare'])
                    b.action('closeLocalRecovery',recoveryId=g['id'])
                    linkdir=t/' Project ';linkdir.mkdir()
                    profile=b.action('addProfile',peerId=a.id,name='Literal folder',root=str(linkdir))
                    check('separate absolute root for a folder link is preserved and starts preview-only',profile['root']==str(linkdir) and profile['enabled'] and profile['autoMode']=='off')
                    source=t/'source';source.mkdir();f='receipt.txt'
                    (source/f).write_bytes(b'new owner-approved byte stream\x00\xff')
                    (exact/f).write_bytes(b'original must remain untouched')
                    local=inventory(exact);job,offer=stage_send(a,b,source,[f])
                    code,msg=b.request('/api/action','POST',{'action':'accept','id':offer['id'],'destination':'relative-selected'})
                    check('real incoming offer with a relative manual destination remains pending, no write',code==400 and 'absolute' in msg.get('error','') and b.offer(offer['id'])['status']=='pending' and inventory(exact)==local and inventory(existing)==im)
                    b.action('accept',id=offer['id'])
                    wait(lambda:b.offer(offer['id']).get('status')=='completed','receiver verified')
                    wait(lambda:a.job(job).get('status')=='completed','sender completed')
                    received=inventory(exact);others=[v for k,v in received.items() if k!=f]
                    check('normal approved collision preserves original and separately delivers exact new bytes',received.get(f)==local[f] and fingerprint(source/f) in others and len(others)==1)
                    check('transfer reports completed on both peers and neither the relative nor lookalike folder changed',a.job(job)['status']=='completed' and b.offer(offer['id'])['status']=='completed' and inventory(existing)==im and inventory(ordinary)==before)
                    b.restart()
                    check('restart keeps selected absolute Inbox and link spelling exactly; no file mutation',b.state()['settings']['receiveRoot']==str(exact) and any(p['root']==str(linkdir) and p['id']==profile['id'] for p in b.state()['profiles']) and inventory(exact)==received)
            finally:os.chdir(cwd)
    except Exception as e:
        if not any(x['status']=='FAIL' for x in report['checks']):
            report['checks'].append({'name':'Harness or runtime exception','status':'FAIL','detail':type(e).__name__});save()
        print('FAILED: '+type(e).__name__,file=sys.stderr)
    save();print('TOTAL',report['counts'])
    return int(bool(report['counts']['FAIL']))
if __name__=='__main__':sys.exit(main())
