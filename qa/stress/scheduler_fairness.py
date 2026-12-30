#!/usr/bin/env python3
"""Actual three CLI peers, six linked folder pairs, production timer only.
Synthetic trees, no outside network. Multiple consent modes, restart, quiet scrub.
Run after stable candidate with enough time; default 8 actual mutation rounds."""
import argparse,json,pathlib,tempfile,time
from soak import Peer,pair,sha
from auto_soak import writing,same

def main():
 ap=argparse.ArgumentParser();ap.add_argument("--exe",required=True);ap.add_argument("--out",required=True);ap.add_argument("--rounds",type=int,default=8);ap.add_argument("--start-round",type=int,default=0,help="new fixture; start later scenario for independent targeted continuation");args=ap.parse_args()
 assert 6<=args.rounds<=24 and 0<=args.start_round<args.rounds and args.rounds-args.start_round>=2
 exe=str(pathlib.Path(args.exe).resolve());tmp=tempfile.TemporaryDirectory(prefix="offlinebridge-fairness-");base=pathlib.Path(tmp.name)
 peers={};links=[];events=[];peak=0;start=time.monotonic();lat=[]
 report={"scope":"three actual Linux CLI processes, six bilateral production-timer folder links; synthetic loopback only","binarySha256":sha(pathlib.Path(exe).read_bytes()),"events":events,"startRound":args.start_round,"endRoundExclusive":args.rounds}
 def sample():
  nonlocal peak
  r=sum(p.rss() for p in peers.values() if p.p.poll() is None);peak=max(peak,r);return r
 def mark(name,**info):
  row={"name":name,"elapsedSeconds":round(time.monotonic()-start,2),"combinedRSSBytes":sample(),**info};events.append(row);print(json.dumps(row),flush=True)
 def state(k):return peers[k].req("/api/state?view=compact")
 def status(link):
  a,b=link["keys"];k=a if peers[a].id<peers[b].id else b
  return state(k).get("auto",{}).get(link["profiles"][k],{})
 def wait_for(label,check,timeout=480):
  until=time.monotonic()+timeout
  while time.monotonic()<until:
   sample()
   if check():mark(label);return
   time.sleep(2)
  raise AssertionError("timed out "+label)
 def mode(link,k,m):peers[k].action("setAutoMode",profileId=link["profiles"][k],autoMode=m,confirmAuto=True)
 def target(link,k,path,data):
  other=next(x for x in link["keys"] if x!=k)
  writing(link["roots"][k],path,data)
  link["expected"][path]=data
  return link,other,path,data
 def observe(targets,label,timeout=480):
  started=time.monotonic();seen={};end=started+timeout
  while time.monotonic()<end:
   sample()
   for i,(l,k,p,d) in enumerate(targets):
    if i not in seen and same(l["roots"][k]/p,d):seen[i]=round(time.monotonic()-started,2)
   if len(seen)==len(targets):
    ordered=sorted(seen.values());lat.extend(ordered);mark(label,copies=len(ordered),firstSeconds=ordered[0],lastSeconds=ordered[-1]);return
   time.sleep(2)
  raise AssertionError(f"{label}: {len(seen)}/{len(targets)} copies")
 def check_all():
  for l in links:
   for path,data in l["expected"].items():
    for k in l["keys"]:assert same(l["roots"][k]/path,data),f"link {l['index']} wrong bytes"
   for k in l["keys"]:
    other=next(x for x in l["keys"] if x!=k)
    assert same(l["roots"][k]/"private/local.txt",f"private-{l['index']}-{k}".encode())
    assert not (l["roots"][k]/f"private/only-{other}.txt").exists()
 try:
  for k in "abc":peers[k]=Peer(exe,base/k,"Fairness "+k.upper())
  pair(peers["a"],peers["b"]);pair(peers["b"],peers["c"]);pair(peers["a"],peers["c"])
  for i,(a,b) in enumerate([("a","b"),("a","b"),("b","c"),("b","c"),("a","c"),("a","c")]):
   l={"index":i,"keys":(a,b),"roots":{},"profiles":{},"expected":{}};links.append(l)
   for k in (a,b):
    root=base/f"link-{i}-{k}";root.mkdir();l["roots"][k]=root
    for n in range(60):
     path=f"common/{n:03d}.txt";data=(f"common-{i}-{n}\n"*80).encode();writing(root,path,data);l["expected"][path]=data
    writing(root,"conflict.txt",b"common prior");writing(root,"deletion.txt",b"retain unchanged")
    writing(root,"private/local.txt",f"private-{i}-{k}".encode());writing(root,f"private/only-{k}.txt",b"private")
    other=b if k==a else a
    l["profiles"][k]=peers[k].action("addProfile",peerId=peers[other].id,name=f"Scheduler {i}",root=str(root),exclusions=["private"])["id"]
   peers[a].action("previewSync",id=l["profiles"][a])
   for k in (a,b):mode(l,k,"safe")
  mark("six matched links and 720 common copies bound")
  wait_for("actual scheduled full comparison every link",lambda:all((s:=status(l)).get("lastVerified","") and not s["lastVerified"].startswith("0001") for l in links))
  wait_for("all six links reached quiet metadata state",lambda:all(status(l).get("state")=="metadata-unchanged" for l in links))
  for r in range(args.start_round,args.rounds):
   # Establish mode or stopped peer before writing test data, so no race in fixture.
   gated=[]
   if r==2:
    for i,m in ((0,"review"),(2,"off")):
     l=links[i];dest=l["keys"][1-r%2];mode(l,dest,m);gated.append((l,dest))
   if r==5:
    old=peers["c"];oldid=old.id;old.close()
   changes=[]
   for l in links:
    i=l["index"];k=l["keys"][r%2]
    p=f"common/{(r*7+i)%60:03d}.txt" if r%2==0 else f"rounds/{r:02d}-{i}.bin"
    changes.append(target(l,k,p,(f"round-{r}-link-{i}-source-{k}|".encode()*260)))
   if r==2:
    delayed=[x for x in changes if (x[0],x[1]) in gated]
    observe([x for x in changes if x not in delayed],"unaffected links converge while Review/Off gated")
    end=time.monotonic()+135
    while time.monotonic()<end:
     for l,k,p,d in delayed:assert not same(l["roots"][k]/p,d)
     sample();time.sleep(4)
    mark("both gates held through actual timer interval")
    for l,k in gated:mode(l,k,"safe")
    observe(delayed,"explicit re-opt-in completes gated links")
   elif r==5:
    delayed=[x for x in changes if "c" in x[0]["keys"]]
    observe([x for x in changes if x not in delayed],"online pair progresses while third peer stopped")
    assert all(not same(l["roots"][k]/p,d) for l,k,p,d in delayed)
    peers["c"]=Peer(exe,base/"c","Fairness C");assert peers["c"].id==oldid
    for k in ("a","b"):
     peers[k].action("updateAddress",peerId=oldid,address=peers["c"].address);peers["c"].action("updateAddress",peerId=peers[k].id,address=peers[k].address)
    observe(delayed,"same pinned identity restart resumes all remaining links")
   else:observe(changes,f"round {r}: every link converges")
   check_all()
   if r==3:
    l=links[1];a,b=l["keys"];writing(l["roots"][a],"conflict.txt",b"left");writing(l["roots"][b],"conflict.txt",b"right");(l["roots"][a]/"deletion.txt").unlink()
    wait_for("conflict/deletion indicated manual without overwrite",lambda:int(status(l).get("manual",0))>=2)
    assert same(l["roots"][a]/"conflict.txt",b"left") and same(l["roots"][b]/"conflict.txt",b"right")
    assert not (l["roots"][a]/"deletion.txt").exists() and same(l["roots"][b]/"deletion.txt",b"retain unchanged")
    for k in (a,b):writing(l["roots"][k],"conflict.txt",b"explicit local owner reconciliation")
    (l["roots"][b]/"deletion.txt").unlink()
  wait_for("all links return to quiet metadata status",lambda:all(status(l).get("state")=="metadata-unchanged" for l in links))
  last={l["index"]:status(l).get("lastVerified") for l in links}
  wait_for("natural periodic full hash scrub every link",lambda:all(status(l).get("lastVerified","")>last[l["index"]] for l in links),timeout=1200)
  check_all();versions=0
  for l in links:
   a,b=l["keys"];even=next(x for x in range(args.start_round,args.rounds) if x%2==0);path=f"common/{(even*7+l['index'])%60:03d}.txt";v=peers[b].action("listVersions",profileId=l["profiles"][b],path=path);assert v;versions+=len(v)
   for k in (a,b):mode(l,k,"off")
  final=[]
  for k,p in peers.items():
   c=state(k);f=p.state()
   for row in f["offers"]+f["transfers"]+f["history"]:assert all(not f["path"].startswith("private/") for f in row.get("files",[]))
   final.append({"peer":k,"compactJsonBytes":len(json.dumps(c)),"fullJsonBytes":len(json.dumps(f)),"RSSBytes":p.rss()})
  report.update(status="PASS",rounds=args.rounds-args.start_round,peakCombinedRSSBytes=peak,elapsedSeconds=round(time.monotonic()-start,2),MaxObservedConvergenceSeconds=max(lat),MedianConvergenceSeconds=sorted(lat)[len(lat)//2],RetainedVersionSamples=versions,final=final)
 except Exception as e:
  report.update(status="FAIL",error=str(e),elapsedSeconds=round(time.monotonic()-start,2),peakCombinedRSSBytes=peak);raise
 finally:
  for p in reversed(list(peers.values())):p.close()
  tmp.cleanup();pathlib.Path(args.out).write_text(json.dumps(report,indent=2)+"\n");print(json.dumps(report,indent=2),flush=True)
if __name__=="__main__":main()
