#!/usr/bin/env python3
"""Exact R9 production timer: missing scheduler re-opt-in, restart, scrub evidence.

Adapts qa/stress/scheduler_fairness.py's six-link topology and ordinary local
Peer/intent fixtures; no application imports, force-check action, shortened
production interval, changed system clock, external traffic or real user files.
Only synthetic metrics and phase labels persist, with atomic checkpoints.
"""
from __future__ import annotations
import argparse, datetime as dt, hashlib, json, os, pathlib as pl, re, signal, sys, tempfile, time
P=pl.Path
sys.path.insert(0,str(P(__file__).resolve().parents[1]/'stress'))
from soak import Peer,pair
from auto_soak import writing,same

EXPECTED_SHA='fb1600ad8a0de7cbb06199062ec05f64ae9fcbbdf00901ae497657e51c19e33c'
class Failure(Exception):pass
class Stop(Exception):pass

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--exe',type=P,required=True);ap.add_argument('--out',type=P,required=True)
    ap.add_argument('--max-seconds',type=int,default=2700,help='wall-clock cap between 2100 and 3600 seconds')
    ns=ap.parse_args()
    if not 2100<=ns.max_seconds<=3600:ap.error('duration must be 2100–3600 seconds')
    exe=ns.exe.resolve();outfile=ns.out.resolve()
    if outfile.exists():ap.error('choose a new checkpoint filename')
    if hashlib.sha256(exe.read_bytes()).hexdigest()!=EXPECTED_SHA:ap.error('not the exact R9 tested Linux executable')
    begin=time.monotonic();limit=begin+ns.max_seconds;peers={};links=[];peak=0;phase='setup';lat=[]
    report={'scope':'Three genuine isolated Linux CLI peers, six bilateral links, actual production scheduler, local TLS and synthetic files only.',
            'binarySha256':EXPECTED_SHA,'utc':dt.datetime.now(dt.timezone.utc).isoformat(),'maximumWallSeconds':ns.max_seconds,
            'status':'RUNNING','phase':phase,'events':[]}
    def save():
        report.update(phase=phase,elapsedSeconds=round(time.monotonic()-begin,2),peakCombinedRSSBytes=peak)
        # Save each passed phase with atomic same-directory replace; a sudden
        # transport loss leaves the last completed evidence, never a false PASS.
        dest=outfile.with_name(outfile.name+'.tmp')
        with dest.open('w',encoding='utf8') as f:
            json.dump(report,f,indent=2);f.write('\n');f.flush();os.fsync(f.fileno())
        os.replace(dest,outfile)
    def sample():
        nonlocal peak
        rss=sum(p.rss() for p in peers.values() if p.p.poll() is None)
        peak=max(peak,rss);return rss
    def mark(label,**metrics):
        event={'name':label,'elapsedSeconds':round(time.monotonic()-begin,2),'combinedRSSBytes':sample(),**metrics}
        report['events'].append(event);save();print(json.dumps(event),flush=True)
    def ensure(ok,label):
        if not ok:raise Failure(label)
    def start(name):
        nonlocal phase
        phase=name;save()
    def deadline():
        if time.monotonic()>limit:raise Stop('global wall-clock ceiling reached')
    def shortstate(k):
        return peers[k].req('/api/state?view=compact')
    def status(l,k=None):
        if k is None:k=min(l['keys'],key=lambda x:peers[x].id)
        return shortstate(k).get('auto',{}).get(l['profiles'][k],{})
    def mode(l,k,v):
        peers[k].action('setAutoMode',profileId=l['profiles'][k],autoMode=v,confirmAuto=(v=='safe'))
        profile=next(p for p in peers[k].state()['profiles'] if p['id']==l['profiles'][k])
        ensure(profile.get('autoMode')==v and profile.get('enabled') is True,'mode action did not persist')
    def wait_for(label,fn,seconds=330,guard=None):
        end=time.monotonic()+seconds
        while time.monotonic()<end:
            deadline();sample()
            if guard:guard()
            if fn():mark(label);return
            time.sleep(3)
        raise Failure('deadline: '+label)
    def target(l,k,path,data):
        other=next(x for x in l['keys'] if x!=k)
        before=l['expected'].get(path)
        writing(l['roots'][k],path,data);l['expected'][path]=data
        return (l,other,path,data,before)
    def held(g):
        for l,k,p,data,old in g:
            f=l['roots'][k]/p
            ensure(same(f,old) if old is not None else not f.exists(),'gated/offline target changed before new consent or connectivity')
    def observe(label,targets,seconds=330,guard=None,min_seconds=0):
        seen={};st=time.monotonic();end=st+seconds;last_log=st
        while time.monotonic()<end:
            deadline();sample()
            if guard:guard()
            for i,(l,k,path,data,before) in enumerate(targets):
                if i not in seen and same(l['roots'][k]/path,data):seen[i]=round(time.monotonic()-st,2)
            if len(seen)==len(targets) and time.monotonic()-st>=min_seconds:
                ordered=sorted(seen.values());lat.extend(ordered);mark(label,copies=len(ordered),firstSeconds=ordered[0],lastSeconds=ordered[-1],holdSeconds=round(time.monotonic()-st,2))
                return
            if time.monotonic()-last_log>=60:
                # Nonterminal progress (counts only), no unsanitized HTTP data.
                mark(label+' intermediate',observed=len(seen),expected=len(targets));last_log=time.monotonic()
            time.sleep(3)
        raise Failure('deadline: '+label+' ('+str(len(seen))+'/'+str(len(targets))+')')
    def all_bytes():
        for l in links:
            for k in l['keys']:
                root=l['roots'][k];actual={}
                for f in root.rglob('*'):
                    if not f.is_file():continue
                    rel=f.relative_to(root).as_posix()
                    if rel.startswith(('private/','.offlinebridge/','.offlinebridge-','.offlinebridge.')):continue
                    # Internal paths nested inside selected roots are reserved.
                    if any(q=='.offlinebridge' or q.startswith(('.offlinebridge-','.offlinebridge.')) for q in P(rel).parts):continue
                    actual[rel]=f.read_bytes()
                ensure(actual==l['expected'],'full included inventory mismatch on link '+str(l['index']))
                other=next(x for x in l['keys'] if x!=k)
                ensure(same(root/'private/local.txt',f"private-{l['index']}-{k}".encode()),'excluded original changed')
                ensure(same(root/f'private/only-{k}.txt',b'only local') and not (root/f'private/only-{other}.txt').exists(),'excluded file forwarded or lost')
    def verified(st):return bool(st.get('lastVerified')) and not st['lastVerified'].startswith('0001')
    def ts(v):return dt.datetime.fromisoformat(v.replace('Z','+00:00'))
    def quiet():return all(status(l).get('state')=='metadata-unchanged' for l in links)
    tmp=None
    def terminate(sig,frame):raise Stop('requested stop')
    signal.signal(signal.SIGTERM,terminate);signal.signal(signal.SIGINT,terminate)
    try:
        tmp=tempfile.TemporaryDirectory(prefix='offlinebridge-independent-r9-scheduler-');base=P(tmp.name)
        for k in 'abc':peers[k]=Peer(str(exe),base/k,'QC Scheduler '+k.upper())
        pair(peers['a'],peers['b']);pair(peers['b'],peers['c']);pair(peers['a'],peers['c'])
        for i,ks in enumerate([('a','b'),('a','b'),('b','c'),('b','c'),('a','c'),('a','c')]):
            l={'index':i,'keys':ks,'roots':{},'profiles':{},'expected':{}};links.append(l)
            for k in ks:
                r=base/f'link-{i}-{k}';r.mkdir();l['roots'][k]=r
                # Six non-overlapping pairs share 720 copies, tiny payloads.
                for j in range(60):
                    path=f'common/{j:03}.txt';v=(f'shared {i}/{j}\n'*20).encode()
                    writing(r,path,v);l['expected'][path]=v
                for path,v in [('conflict.txt',b'baseline both'),('deletion.txt',b'keep on survivor')]:
                    writing(r,path,v);l['expected'][path]=v
                writing(r,'private/local.txt',f'private-{i}-{k}'.encode());writing(r,f'private/only-{k}.txt',b'only local')
                other=next(x for x in ks if x!=k)
                l['profiles'][k]=peers[k].action('addProfile',peerId=peers[other].id,name=f'Lifecycle {i}',root=str(r),exclusions=['private'])['id']
            peers[ks[0]].action('previewSync',id=l['profiles'][ks[0]])
            for k in ks:mode(l,k,'safe')
        all_bytes();mark('Six linked pairs and 720 common file copies bound; independent baseline plus private exclusions')
        wait_for('Natural first full comparison all six links',lambda:all(verified(status(l)) for l in links),seconds=270)
        wait_for('All six reach quiet metadata status, no manual check',quiet,seconds=330)
        start('fairness-gate-reopt-in')
        # Modes established BEFORE edits; independent sources remain untouched.
        gated_links={0:'review',2:'off'}
        for i,v in gated_links.items():mode(links[i],links[i]['keys'][1],v)
        changes=[]
        for l in links:
            i=l['index'];k=l['keys'][0];path=f'common/{(i+7)%60:03}.txt'
            changes.append(target(l,k,path,f'new from first side; link {i}'.encode()))
        gated=[x for x in changes if x[0]['index'] in gated_links];free=[x for x in changes if x[0]['index'] not in gated_links]
        observe('Four unaffected links converge; two gated links hold through >=135s production timer opportunity',free,seconds=360,guard=lambda:held(gated),min_seconds=135)
        for i,v in gated_links.items():
            lk=links[i];profile=next(p for p in peers[lk['keys'][1]].state()['profiles'] if p['id']==lk['profiles'][lk['keys'][1]])
            ensure(profile['autoMode']==v,'gated preference silently changed')
        mark('Review and Off prevented both gated exact replacements; no automatic preference downgrade')
        for i in gated_links:mode(links[i],links[i]['keys'][1],'safe')
        observe('Explicit bilateral re-opt-in makes both withheld edits converge automatically',gated,seconds=360)
        all_bytes();retained=0
        for l,k,path,v,old in changes:
            prior=peers[k].action('listVersions',profileId=l['profiles'][k],path=path)
            match=next((x for x in prior if x.get('captured') and x.get('committed') and x.get('previous',{}).get('sha256')==hashlib.sha256(old).hexdigest() and x['previous']['size']==len(old)),None)
            ensure(match is not None,'default replacement previous version lacks exact committed retained metadata')
            vid=match['id'];ensure(re.fullmatch(r'[0-9a-f]{16,64}',vid) is not None,'unexpected retained version identity')
            parent=(l['roots'][k]/path).parent
            old_copy=parent/('.offlinebridge-old-'+vid);raw=parent/('.offlinebridge-capture-'+vid)
            ensure(same(old_copy,old) and same(raw,old) and not os.path.samefile(old_copy,raw),'actual prior and captured original objects do not match independent original bytes')
            retained+=1
        mark('All six prior and captured objects independently verified byte-exact against original bytes',versionSamples=retained)
        start('manual-conflict-and-deletion')
        l=links[1];a,b=l['keys'];writing(l['roots'][a],'conflict.txt',b'independent left');writing(l['roots'][b],'conflict.txt',b'independent right')
        (l['roots'][a]/'deletion.txt').unlink()
        def manual_unchanged():
            ensure(same(l['roots'][a]/'conflict.txt',b'independent left') and same(l['roots'][b]/'conflict.txt',b'independent right'),'conflict silently overwritten')
            ensure(not (l['roots'][a]/'deletion.txt').exists() and same(l['roots'][b]/'deletion.txt',b'keep on survivor'),'deletion propagated or resurrected')
        wait_for('Natural comparison reports at least two changes for manual review',lambda:int(status(l).get('manual',0))>=2,seconds=360,guard=manual_unchanged)
        manual_unchanged()
        for k in (a,b):writing(l['roots'][k],'conflict.txt',b'owner reconciled outside app')
        (l['roots'][b]/'deletion.txt').unlink();l['expected']['conflict.txt']=b'owner reconciled outside app';del l['expected']['deletion.txt']
        all_bytes();mark('Both manual conflicts and deletion untouched until explicit synthetic owner reconciliation')
        start('offline-fairness-pinned-restart')
        # Stop only an isolated QA process; no unsettled job is retried.
        old=peers['c'];oldid=old.id;known_c_profiles={l['index']:l['profiles']['c'] for l in links if 'c' in l['keys']}
        old.close();ensure(old.p.poll() is not None,'third peer did not actually stop')
        changes=[]
        for l in links:
            i=l['index'];k=l['keys'][i%2];path=f'restart/new-{i}.txt'
            changes.append(target(l,k,path,b'new after third peer stopped '+str(i).encode()))
        offline=[x for x in changes if 'c' in x[0]['keys']];online=[x for x in changes if 'c' not in x[0]['keys']]
        observe('Both online pair links progress while C remains stopped and four isolated links stay unpublished',online,seconds=360,min_seconds=135,guard=lambda:held(offline))
        peers['c']=Peer(str(exe),base/'c','QC Scheduler C');current=peers['c']
        ensure(current.id==oldid,'third peer restart did not retain pinned identity');endpoint_changed=current.address!=old.address
        st=current.state()
        for i,pid in known_c_profiles.items():
            p=next((p for p in st['profiles'] if p['id']==pid),None)
            ensure(p and p['enabled'] and p['autoMode']=='safe','restarted profile lost previous explicit Safe preference')
        ensure(all(any(p['id']==peers[k].id and p['trusted'] for p in st['peers']) for k in ('a','b')),'trusted device identities lost on restart')
        for k in ('a','b'):
            peers[k].action('updateAddress',peerId=oldid,address=current.address)
            current.action('updateAddress',peerId=peers[k].id,address=peers[k].address)
        mark('Third process restarted, same identity and prior trusted Safe grants, manual endpoint refresh only',endpointChanged=endpoint_changed)
        observe('Fresh scheduled comparisons carry the four held changes after reconnect (not stale-session retry)',offline,seconds=420)
        all_bytes()
        start('quiet-real-periodic-scrub')
        wait_for('Every link returns to quiet metadata status',quiet,seconds=420)
        baseline={}
        for l in links:
            s=status(l);ensure(verified(s) and s.get('fullDue'),'quiet status lacks full verification/deadline')
            v,d=ts(s['lastVerified']),ts(s['fullDue'])
            ensure(abs((d-v).total_seconds()-900)<1,'unexpected production full-scrub deadline')
            baseline[l['index']]=(v,d)
        mark('Natural prior full hash timestamps and 900-second deadlines recorded across all links',links=6)
        reached=set()
        def scrubbed():
            for l in links:
                s=status(l);old,due=baseline[l['index']]
                if verified(s) and ts(s['lastVerified'])>old:
                    ensure(ts(s['lastVerified'])>=due-dt.timedelta(seconds=2),'unexpected full comparison before quiet deadline')
                    if l['index'] not in reached:
                        reached.add(l['index']);mark('One quiet link completed natural full scrub',link=l['index'],latenessSeconds=round((ts(s['lastVerified'])-due).total_seconds(),3))
            return len(reached)==len(links)
        wait_for('All six production periodic full rehashes completed while untouched',scrubbed,seconds=1200)
        all_bytes();start('terminal-owner-off')
        for l in links:
            for k in l['keys']:mode(l,k,'off')
        final=[]
        for k,p in peers.items():
            f=p.state();c=shortstate(k)
            for row in f['offers']+f['transfers']+f['history']:
                ensure(all(not x['path'].startswith('private/') for x in row.get('files',[])),'excluded name seen in actual transfer history')
            final.append({'peer':k,'compactStateBytes':len(json.dumps(c)),'fullStateBytes':len(json.dumps(f)),'RSSBytes':p.rss()})
        all_bytes();mark('Final exact included inventories and excluded originals preserved; all twelve local grants Off',linkedRoots=12)
        report.update(status='PASS',maxObservedConvergenceSeconds=max(lat),independentlyVerifiedRetainedVersions=retained,final=final,completedFullScrubs=len(reached))
    except Stop as e:report.update(status='INTERRUPTED',reason=str(e))
    except Failure as e:report.update(status='FAIL',reason=str(e))
    except Exception as e:
        # Avoid raw API exception, paths, invitations, certificates or identifiers.
        report.update(status='FAIL',reason='unexpected '+type(e).__name__+' during '+phase)
    finally:
        for p in reversed(list(peers.values())):
            try:p.close()
            except Exception:pass
        if tmp:tmp.cleanup()
        save();print(json.dumps({'status':report['status'],'phase':phase,'elapsedSeconds':report['elapsedSeconds'],'peakCombinedRSSBytes':peak}),flush=True)
    return 0 if report['status']=='PASS' else (130 if report['status']=='INTERRUPTED' else 1)
if __name__=='__main__':raise SystemExit(main())
