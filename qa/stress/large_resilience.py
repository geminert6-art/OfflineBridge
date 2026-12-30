#!/usr/bin/env python3
"""Actual three CLI peers, paired local TLS only, synthetic files. Ring transfer
88MiB+17 each, rate changes, graceful and abrupt restart, exact SHA receipt
checks. Default wall time ~15–18 minutes. No physical Wi-Fi claim."""
import argparse, hashlib, json, os, pathlib, random, signal, tempfile, time
import urllib.error, urllib.parse, urllib.request
from soak import Peer, pair, wait
MIB=1<<20;KIB=1<<10
def digest_file(path):
 h=hashlib.sha256()
 with path.open('rb') as f:
  while block:=f.read(MIB):h.update(block)
 return h.hexdigest()
def generate(path,size,seed):
 path.parent.mkdir(parents=True,exist_ok=True);rng=random.Random(seed);h=hashlib.sha256()
 with path.open('wb') as f:
  remaining=size
  while remaining:
   block=rng.randbytes(min(MIB,remaining));f.write(block);h.update(block);remaining-=len(block)
 return h.hexdigest()
class Device(Peer):
 def stage_file(self,relative,source,size,expected):
  q=urllib.parse.urlencode({'name':relative,'size':size,'group':'large-synthetic-batch'})
  with source.open('rb') as body:
   req=urllib.request.Request(self.origin+'/api/stage?'+q,data=body,headers={'Origin':self.origin,'Content-Type':'application/octet-stream','Content-Length':str(size)})
   try:
    with self.opener.open(req,timeout=120) as r:st=json.load(r)
   except urllib.error.HTTPError as e:
    raise AssertionError(f'staging failed HTTP {e.code}: '+e.read(300).decode('utf8','replace')) from e
  assert st['size']==size and st['sha256']==expected and st['path']==relative
  return st['id']
 def metrics(self):
  result={}
  try:
   for line in pathlib.Path(f'/proc/{self.p.pid}/status').read_text().splitlines():
    key,_,val=line.partition(':')
    if key in ('VmRSS','VmHWM'):result[key]=int(val.split()[0])*KIB
    elif key=='Threads':result[key]=int(val.strip())
   result['FDs']=len(list(pathlib.Path(f'/proc/{self.p.pid}/fd').iterdir()))
  except OSError:pass
  return result
 def stop_for_restart(self,abrupt):
  assert self.p.poll() is None
  if abrupt:
   self.p.kill();code=self.p.wait(timeout=15);assert code==-signal.SIGKILL
  else:
   self.action('quit');code=self.p.wait(timeout=15);assert code==0
def find(items,key):return next((x for x in items if x['id']==key),None)
def done_bytes(o):
 if not o:return 0
 if 'doneBytes' in o:return o['doneBytes']
 return sum(x['offset'] for x in o['progress'].values())
def publish_path(inbox,relative):
 path=pathlib.PurePosixPath(relative);assert not path.is_absolute() and '..' not in path.parts
 full=inbox.joinpath(*path.parts);assert full.resolve().is_relative_to(inbox.resolve());return full
def main():
 ap=argparse.ArgumentParser();ap.add_argument('--exe',required=True);ap.add_argument('--out',required=True);ap.add_argument('--mib',type=int,default=88);ap.add_argument('--fast-complete',action='store_true',help='higher initial/live rate windows, then 2048 KiB/s after both restart cases for a bounded exact bulk completion');args=ap.parse_args()
 assert 64<=args.mib<=128;exe=str(pathlib.Path(args.exe).resolve())
 labels=('A','B','C');edges={'A':'B','B':'C','C':'A'};initial_rate=512 if args.fast_complete else 128;changed_rates={'A':768,'B':512,'C':384} if args.fast_complete else {'A':256,'B':128,'C':96};total_bytes=args.mib*MIB+17
 initial_user={label:f'local collision original {label}; never replace'.encode() for label in labels}
 held_payload=b'separate pending receipt; only publish after explicit consent\n'*1024
 specs=[('collision.bin',(args.mib-16)*MIB),('folder/海/part-02.bin',12*MIB),('folder/nested/tail.bin',4*MIB+17),('empty.txt',0)]
 fixtures=tempfile.TemporaryDirectory(prefix='offlinebridge-large-resilience-');base=pathlib.Path(fixtures.name)
 peers={};generations={x:0 for x in labels};peaks={};combined_peak=0;disk_peak=0;started=time.monotonic();last_disk_sample=0.0
 report={'scope':'three actual Linux CLI services, paired loopback TLS, synthetic files; no physical device/Wi-Fi claim','binarySha256':digest_file(pathlib.Path(exe)),'bytesPerMainOffer':total_bytes,'configuredRatesKiBPerSecond':{'initial':initial_rate,'afterLiveChange':changed_rates,'afterRestartBoost':2048 if args.fast_complete else None},'events':[],'paceSamples':[],'transfers':{},'restartCases':[]}
 def mark(event,**info):
  item={'event':event,'elapsedSeconds':round(time.monotonic()-started,3),**info};report['events'].append(item);print(json.dumps(item,ensure_ascii=False),flush=True)
 def sample_resources(force_disk=False):
  nonlocal combined_peak,disk_peak,last_disk_sample
  combined=0
  for label,peer in peers.items():
   if peer.p.poll() is not None:continue
   met=peer.metrics();p=peaks.setdefault(f'{label}-generation-{generations[label]}',{})
   for item,val in met.items():p[item]=max(p.get(item,0),val)
   combined+=met.get('VmRSS',0)
  combined_peak=max(combined_peak,combined);now=time.monotonic()
  if force_disk or now-last_disk_sample>15:
   size=0
   for root,_,files in os.walk(base):
    for name in files:
     try:
      p=pathlib.Path(root)/name
      if not p.is_symlink():size+=p.stat().st_size
     except FileNotFoundError:pass
   disk_peak=max(disk_peak,size);last_disk_sample=now
 def read_states(full=False):
  sample_resources();return {label:p.req('/api/state' if full else '/api/state?view=compact') for label,p in peers.items()}
 def expect_processes():
  for label,p in peers.items():assert p.p.poll() is None,f'device {label} exited unexpectedly'
 case_files={};ids={};rid={};expected_visible={label:{'collision.bin':hashlib.sha256(initial_user[label]).hexdigest()} for label in labels}
 source_originals=[];timelines={label:[] for label in labels};completed=set();accepted_at={};held_job=held_rid=None;held_approved=held_done=False
 def stage_source(label,rel,size,seed):
  source=base/('sources-'+label)/pathlib.PurePosixPath(rel);digest=generate(source,size,seed);sid=peers[label].stage_file(rel,source,size,digest)
  source_originals.append((source,size,digest));sample_resources(True);return {'path':rel,'size':size,'sha256':digest},sid
 def verify_receipt(source,dest,job,offer_id,files,expected_size):
  tx=find(peers[source].state()['transfers'],job);rx=find(peers[dest].state()['offers'],offer_id)
  assert tx and tx['status']=='completed' and tx['remoteId']==offer_id
  assert rx and rx['status']=='completed';assert tx['files']==files==rx['files']
  assert done_bytes(rx)==expected_size==done_bytes(tx);receipt=[]
  for f in files:
   p=rx['progress'][f['path']];assert p['done'] and p['offset']==f['size'];actual=p['publishedPath'];path=publish_path(peers[dest].inbox,actual)
   assert actual not in expected_visible[dest],'receiver overwrote existing file'
   assert path.is_file() and path.stat().st_size==f['size'] and digest_file(path)==f['sha256']
   expected_visible[dest][actual]=f['sha256'];receipt.append({'requested':f['path'],'published':actual,'bytes':f['size'],'sha256':f['sha256']})
  assert (peers[dest].inbox/'collision.bin').read_bytes()==initial_user[dest]
  return receipt
 def record_pacing(label,begin,end,configured,kind):
  series=[(t,n) for t,n in timelines[label] if begin<=t<=end];assert len(series)>=3
  t0,n0=series[0];t1,n1=series[-1];assert t1-t0>=15
  measured=(n1-n0)/(t1-t0)/KIB;sample={'source':label,'window':kind,'seconds':round(t1-t0,3),'committedBytes':n1-n0,'configuredKiBPerSecond':configured,'measuredKiBPerSecond':round(measured,2)}
  report['paceSamples'].append(sample);assert .70*configured<=measured<=1.25*configured,f'unexpected pacing {sample}';mark('pace-verified',**sample)
 def restart(label,abrupt):
  expect_processes();sample_resources(True);old=peers[label];full=old.state();old_peer_id=old.id;old_address=old.address
  relevant={o['id']:o for o in full['offers']};before_trust={p['id'] for p in full['peers'] if p['trusted']};before_settings=full['settings']['sendLimitKiB']
  own_job=find(full['transfers'],ids[label]);assert own_job and own_job['status'] not in ('completed','cancelled','rejected')
  main_in=next(src for src,dst in edges.items() if dst==label);initial_receipt=relevant[rid[main_in]]
  assert initial_receipt['status']=='approved' and 0<done_bytes(initial_receipt)<total_bytes
  if label=='B':assert relevant[held_rid]['status']=='pending' and not (old.inbox/'held.txt').exists()
  began=time.monotonic();old.stop_for_restart(abrupt);new=Device(exe,old.root,'Synthetic '+label);peers[label]=new;generations[label]+=1;check=new.state()
  assert new.id==old_peer_id;assert {p['id'] for p in check['peers'] if p['trusted']}==before_trust;assert check['settings']['sendLimitKiB']==before_settings
  restarted_job=find(check['transfers'],ids[label]);assert restarted_job and restarted_job['status']=='paused','interrupted outgoing was not safely paused'
  for old_id,prior in relevant.items():
   retained=find(check['offers'],old_id);assert retained and retained['peerId']==prior['peerId'] and retained['files']==prior['files']
   for path,p in prior['progress'].items():
    q=retained['progress'][path];assert q['offset']>=p['offset'],'receiver committed offset regressed'
    if p['done']:assert q['done'] and q['publishedPath']==p['publishedPath']
   if prior['status']=='pending':assert retained['status']=='pending','pending review silently approved'
  for other,peer in peers.items():
   if other!=label:peer.action('updateAddress',peerId=new.id,address=new.address)
  new.action('retry',id=ids[label]);after=find(check['offers'],rid[main_in])
  event={'device':label,'mode':'abrupt-SIGKILL' if abrupt else 'graceful-user-quit','downtimeAndManualEndpointRefreshSeconds':round(time.monotonic()-began,3),'identityAndTrustRetained':True,'endpointChanged':old_address!=new.address,'outgoingJobIdRetainedAndExplicitlyRetried':True,'incomingBytesBefore':done_bytes(initial_receipt),'incomingBytesAfterReopen':done_bytes(after),'incomingReceiptIdRetained':True,'pendingApprovalRetained':True if label=='B' else None,'pendingStillNotPublished':True if label=='B' else None}
  report['restartCases'].append(event);mark('process-restart-verified',**event);sample_resources(True)
 try:
  for label in labels:
   peers[label]=Device(exe,base/label,'Synthetic '+label);(peers[label].inbox/'collision.bin').write_bytes(initial_user[label])
  pair(peers['A'],peers['B']);pair(peers['B'],peers['C']);pair(peers['C'],peers['A'])
  for label in labels:peers[label].action('settings',sendLimitKiB=initial_rate)
  mark('three-cli-devices-paired',allPairs=True)
  held_file=base/'sources-C'/'held.txt';held_file.parent.mkdir(exist_ok=True);held_file.write_bytes(held_payload);held_hash=digest_file(held_file)
  source_originals.append((held_file,len(held_payload),held_hash));held_stage=peers['C'].stage_file('held.txt',held_file,len(held_payload),held_hash)
  held_job=peers['C'].action('send',peerId=peers['B'].id,files=[held_stage])['id']
  held_offer=wait(lambda:next((o for o in peers['B'].state()['offers'] if o['files'] and o['files'][0]['path']=='held.txt'),None));held_rid=held_offer['id']
  assert held_offer['status']=='pending' and not (peers['B'].inbox/'held.txt').exists();mark('separate-pending-offer-held',bytes=len(held_payload))
  for li,label in enumerate(labels):
   entries=[];stage_ids=[]
   for i,(relative,size) in enumerate(specs):
    f,sid=stage_source(label,relative,size,6202600+li*100+i);entries.append(f);stage_ids.append(sid)
   case_files[label]=entries;ids[label]=peers[label].action('send',peerId=peers[edges[label]].id,files=stage_ids)['id']
   mark('large-offer-created',source=label,destination=edges[label],bytes=sum(f['size'] for f in entries),files=len(entries))
  for label,dest in edges.items():
   incoming=wait(lambda label=label,dest=dest:next((o for o in peers[dest].state()['offers'] if o['peerId']==peers[label].id and len(o['files'])==len(specs)),None))
   assert incoming['status']=='pending' and done_bytes(incoming)==0 and incoming['files']==case_files[label];rid[label]=incoming['id']
   assert list(peers[dest].inbox.iterdir())==[peers[dest].inbox/'collision.bin']
  for label,dest in edges.items():peers[dest].action('accept',id=rid[label]);accepted_at[label]=time.monotonic()
  transfer_started=time.monotonic();mark('three-large-transfers-approved',concurrent=3)
  changed_at=None;post_measured=False;restart_A=restart_B=False;last_progress_mark=0;prior={label:0 for label in labels};deadline=transfer_started+20*60
  while time.monotonic()<deadline:
   expect_processes();state=read_states();now=time.monotonic()
   for label,dest in edges.items():
    offer=find(state[dest]['offers'],rid[label]);job=find(state[label]['transfers'],ids[label]);assert offer and job,'receipt disappeared'
    assert offer['status'] in ('approved','completed');assert job.get('remoteId','') in ('',rid[label]),'receipt ID changed'
    n=done_bytes(offer);assert prior[label]<=n<=total_bytes,f'receipt offset regressed {label}';prior[label]=n;timelines[label].append((now,n))
    if label not in completed and job['status']==offer['status']=='completed':
     verified=verify_receipt(label,dest,ids[label],rid[label],case_files[label],total_bytes);elapsed=time.monotonic()-accepted_at[label]
     assert elapsed>=.70*total_bytes/(max(changed_rates[label],initial_rate,2048 if args.fast_complete else 0)*KIB)
     report['transfers'][label]={'source':label,'destination':dest,'elapsedSecondsFromAcceptance':round(elapsed,3),'bytes':total_bytes,'verifiedFiles':verified,'meanCommittedKiBPerSecondIncludingRestarts':round(total_bytes/elapsed/KIB,2)}
     completed.add(label);mark('large-transfer-sha256-verified',source=label,destination=dest,seconds=round(elapsed,3),bytes=total_bytes)
    assert job['status']!='paused',f"unrecovered sender {label}: {job.get('error','')}"
   if changed_at is None and min(prior.values())>=max(8*MIB,24*initial_rate*KIB):
    for label in labels:record_pacing(label,now-24,now,initial_rate,'before')
    for label,rate in changed_rates.items():peers[label].action('settings',sendLimitKiB=rate)
    changed_at=time.monotonic();mark('live-transfer-rates-updated',rates=changed_rates)
   if changed_at is not None and not post_measured and now-changed_at>=30:
    for label in labels:record_pacing(label,changed_at+4,now,changed_rates[label],'after')
    post_measured=True
   if post_measured and not restart_A and prior['A']>=18*MIB and prior['C']>=12*MIB:
    restart('A',abrupt=False);restart_A=True;continue
   if restart_A and not restart_B and prior['A']>=42*MIB and prior['B']>=20*MIB:
    restart('B',abrupt=True);restart_B=True;assert not (peers['B'].inbox/'held.txt').exists();peers['B'].action('accept',id=held_rid);held_approved=True;mark('held-offer-locally-accepted-after-crash-restart');continue
   if held_approved and not held_done:
    held_tx=find(state['C']['transfers'],held_job);held_rx=find(state['B']['offers'],held_rid)
    if held_tx and held_rx and held_tx['status']==held_rx['status']=='completed':
     report['heldReceipt']=verify_receipt('C','B',held_job,held_rid,[{'path':'held.txt','size':len(held_payload),'sha256':held_hash}],len(held_payload));held_done=True;mark('held-pending-receipt-verified-after-explicit-consent')
     if args.fast_complete:
      for peer in peers.values():peer.action('settings',sendLimitKiB=2048)
      mark('completion-rate-boost',rateKiBPerSecond=2048)
   if now-last_progress_mark>=30:
    last_progress_mark=now;mark('concurrent-progress',receivedMiB={k:round(v/MIB,2) for k,v in prior.items()},combinedPeakRSSMiB=round(combined_peak/MIB,2))
   if len(completed)==3 and held_done:break
   time.sleep(.8)
  else:raise AssertionError(f'20-minute active-transfer deadline exceeded: {prior}')
  assert restart_A and restart_B and post_measured and held_done
  expected_counts={'A':1,'B':2,'C':1}
  for label,peer in peers.items():
   s=peer.state();assert len(s['offers'])==expected_counts[label],'duplicate receipt after restart'
   peer.action('clearFinishedStaging');compact=peer.req('/api/state?view=compact');assert compact['stagedCount']==0,'finished stage not cleaned'
   actual={}
   for path in peer.inbox.rglob('*'):
    if path.is_file():actual[path.relative_to(peer.inbox).as_posix()]=digest_file(path)
   assert actual==expected_visible[label],f'unexpected/lost/changed inbox files {label}'
   assert not any(p.name.startswith('.offlinebridge-partials-') for p in peer.inbox.iterdir())
  for source,size,expected in source_originals:assert source.is_file() and source.stat().st_size==size and digest_file(source)==expected
  sample_resources(True);largest_hwm=max((x.get('VmHWM',0) for x in peaks.values()),default=0)
  assert combined_peak<512*MIB,'combined sampled RSS exceeded QA ceiling';assert largest_hwm<256*MIB,'per-process RSS exceeded QA ceiling'
  expected_payload=3*total_bytes+len(held_payload);disk_ceiling=int(expected_payload*3*1.25)+64*MIB
  assert disk_peak<disk_ceiling,'temporary fixture storage unexpectedly grew'
  report.update({'status':'PASS','elapsedSeconds':round(time.monotonic()-started,3),'activeTransferSeconds':round(time.monotonic()-transfer_started,3),'mainVerifiedBytes':3*total_bytes,'totalVerifiedBytesIncludingHeld':expected_payload,'verifiedPayloadFiles':len(specs)*3+1,'allSourceOriginalsAndInboxFilesRehashed':True,'duplicateReceipts':0,'privateFinishedSenderStagesClearedWithConsent':True,'resourceCeilings':{'combinedSampledRSSBytes':512*MIB,'perProcessKernelHighWaterRSSBytes':256*MIB,'fixtureLogicalDiskBytes':disk_ceiling}})
  mark('all-bulk-and-held-files-verified',totalBytes=expected_payload)
 except BaseException as error:
  report.update({'status':'FAIL','error':str(error),'elapsedSeconds':round(time.monotonic()-started,3)});raise
 finally:
  sample_resources(True);report['combinedSampledPeakRSSBytes']=combined_peak;report['processGenerationPeaks']=peaks;report['sampledFixturePeakLogicalDiskBytes']=disk_peak
  for peer in reversed(list(peers.values())):peer.close()
  fixtures.cleanup();pathlib.Path(args.out).write_text(json.dumps(report,indent=2,ensure_ascii=False)+'\n')
  print(json.dumps({k:report[k] for k in ('status','elapsedSeconds','binarySha256','combinedSampledPeakRSSBytes') if k in report}),flush=True)

if __name__=='__main__':main()
