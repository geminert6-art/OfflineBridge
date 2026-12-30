#!/usr/bin/env python3
"""Exact rebuilt production binary, actual local pairs, 832 synthetic-file
initial sync + sparse churn and verified prior-version recovery; no real files."""
import argparse,collections,hashlib,json,os,pathlib,statistics,sys,tempfile,time
P=pathlib.Path
sys.path.insert(0,str(P(__file__).resolve().parents[1]/"independent"))
from live_acceptance import Peer,pairing
def digest(b):return (len(b),hashlib.sha256(b).hexdigest())
def put(root,n,b):
 p=root/n;p.parent.mkdir(exist_ok=True,parents=True);p.write_bytes(b);return p
def data(i,tag="base"):
 n=0 if i%127==0 and tag=="base" else (262144 if i%99==0 else 350+(i*913)%6017)
 return (hashlib.sha256(f"{i}:{tag}".encode()).digest()*((n+31)//32))[:n]
def excluded(n):return n.casefold().split("/")[0] in (".git","node_modules") or n.casefold()=="private/credentials.env"
def internal(n):return any(x.casefold()==".offlinebridge" or x.casefold().startswith((".offlinebridge-",".offlinebridge.")) for x in n.split("/"))
def inv(root,private=False):
 out={}
 for p in root.rglob("*"):
  if not p.is_file() and not p.is_symlink():continue
  n=p.relative_to(root).as_posix()
  if internal(n) or excluded(n)!=private:continue
  out[n]=(0,"symlink:"+os.readlink(p)) if p.is_symlink() else digest(p.read_bytes())
 return out
def compact(p):
 code,d=p.request("/api/state?view=compact");assert code==200;return d
def kinds(v):return collections.Counter(i["kind"] for i in v.get("actions",[]))
def plan(p,id):
 t=time.monotonic();v=p.action("previewSync",id=id);return v,round((time.monotonic()-t)*1000,3)
def flow(a,b,pa,pb,v,roots,expected_count,expected_receipts,choice=()):
 before=[inv(r) for r in roots];old={p.id:{o["id"] for o in compact(p)["offers"]} for p in (a,b)}
 t=time.monotonic();a.action("applySync",id=pa,planId=v["planId"]);queue=round(time.monotonic()-t,3);t=time.monotonic()
 seen={};manifests={};peak=0
 while time.monotonic()-t<240:
  peak=max(peak,a.rss()+b.rss())
  for label,p,pid in (("A",a,pa),("B",b,pb)):
   for o in compact(p)["offers"]:
    if o["id"] in old[p.id] or o.get("profileId")!=pid:continue
    key=(label,o["id"]);seen[key]=o
    if o["status"]=="pending" and key not in manifests:
     f=p.action("transferDetails",id=o["id"],direction="incoming")["files"]
     assert 0<len(f)<=512 and all(not excluded(x["path"]) for x in f)
     manifests[key]=f;p.action("accept",id=o["id"])
  if len(seen)==expected_receipts and all(o["status"]=="completed" for o in seen.values()):break
  time.sleep(.12)
 else:raise AssertionError("private receipt deadline")
 private=round(time.monotonic()-t,3);batches=[len(x) for x in manifests.values()]
 assert sum(batches)==expected_count and len(batches)==expected_receipts
 assert before==[inv(r) for r in roots],"live contents changed before review"
 commits=[]
 for label,p,pid in (("A",a,pa),("B",b,pb)):
  for key,o in sorted(seen.items()):
   if key[0]!=label:continue
   r=p.action("reviewIncoming",id=o["id"])
   assert all(not excluded(x["target"]) for x in r["incoming"])
   selected={x["original"]:"use-peer" for x in r["incoming"] if label=="B" and x["original"] in choice and "use-peer" in x.get("choices",[])}
   s=time.monotonic();out=p.action("commitIncoming",profileId=pid,planId=r["planId"],choices=selected,confirmConflict=bool(selected))
   commits.append({"side":label,"files":len(r["incoming"]),"seconds":round(time.monotonic()-s,3),"versions":len(out.get("versions") or [])})
 return {"queueSeconds":queue,"privateTransferSeconds":private,"batches":batches,"bytes":sum(f["size"] for x in manifests.values() for f in x),"commits":commits,"peakCombinedRSSBytes":peak}
def main():
 ap=argparse.ArgumentParser();ap.add_argument("--binary",type=P,required=True);ap.add_argument("--output",type=P,required=True);args=ap.parse_args()
 bin=args.binary.resolve();report={"binarySha256":digest(bin.read_bytes())[1],"scope":"actual paired Linux CLI services, synthetic files only","phases":[]}
 start=time.monotonic();a=b=None
 def record(name,**kw):
  result={"name":name,**kw};report["phases"].append(result);print(json.dumps(result),flush=True)
 try:
  with tempfile.TemporaryDirectory(prefix="offlinebridge-scale-fresh-") as d:
   base=P(d);left=base/"left";right=base/"right";left.mkdir();right.mkdir();names={}
   for i in range(832):
    p=f"src/group-{i//16:02}/file-{i:04}.txt";body=data(i);names[p]=body
    if i<768:put(left,p,body)
    if i<128 or i>=768:put(right,p,body)
   for root,tag in ((left,"A"),(right,"B")):
    for j in range(2048):
     put(root,f".git/objects/{j//64:02}/f-{j:04}",data(j+10000,tag)[:200]);put(root,f"node_modules/pkg-{j//32:03}/deep/{j:04}.bin",data(j+20000,tag)[:200])
    put(root,"Private/credentials.env",("synthetic fixture "+tag).encode());os.symlink(root/"Private/credentials.env",root/".git"/"excluded-link")
   private=[inv(r,True) for r in (left,right)];initial={p:digest(b) for p,b in names.items()}
   a=Peer(bin,base/"a","Scale A");b=Peer(bin,base/"b","Scale B");pairing(a,b)
   pa=a.action("addProfile",peerId=b.id,name="Scale test",root=str(left),exclusions=[".git","node_modules","Private/credentials.env"])["id"]
   pb=b.action("addProfile",peerId=a.id,name="Scale test",root=str(right),exclusions=[".GIT","Node_Modules","private/CREDENTIALS.ENV"])["id"]
   v,x=plan(a,pa);assert kinds(v)=={"send":640,"receive":64}
   f=flow(a,b,pa,pb,v,(left,right),704,3)
   assert inv(left)==inv(right)==initial and [inv(r,True) for r in (left,right)]==private
   record("832 exact included files, 4098 excluded per root, 3 batches",previewMs=x,**f)
   assert not kinds(plan(a,pa)[0])
   keys=sorted(names);ea=keys[20:44];eb=keys[60:77];equal=keys[90:96];conf=keys[110:118];dl,dr=keys[130],keys[145]
   for i,n in enumerate(ea):put(left,n,data(i+40000,"edit-a"))
   for i,n in enumerate(eb):put(right,n,data(i+41000,"edit-b"))
   for i,n in enumerate(equal):
    body=data(i+42000,"equal");put(left,n,body);put(right,n,body)
   for i,n in enumerate(conf):put(left,n,data(i+43000,"conflict-a"));put(right,n,data(i+43000,"conflict-b"))
   (left/dl).unlink();(right/dr).unlink()
   for i in range(10):put(left,f"new/a-{i:02}.md",data(i+44000,"a"))
   for i in range(9):put(right,f"new/b-{i:02}.md",data(i+45000,"b"))
   stale,_=plan(a,pa);put(left,ea[0],b"fresh edit after review");a.action("applySync",status=400,id=pa,planId=stale["planId"])
   v,x=plan(a,pa);assert kinds(v)=={"send":34,"receive":26,"conflict":8,"review-delete":2}
   f=flow(a,b,pa,pb,v,(left,right),76,2,conf);retained=0
   for p,pid,root,paths in ((a,pa,left,eb),(b,pb,right,ea+conf)):
    for n in paths:
     ver=p.action("listVersions",profileId=pid,path=n)[0];parent=(root/n).parent
     old=parent/(".offlinebridge-old-"+ver["id"]);raw=parent/(".offlinebridge-capture-"+ver["id"])
     assert digest(old.read_bytes())==digest(raw.read_bytes()) and not os.path.samefile(old,raw)
     assert digest(old.read_bytes())[1]==ver["previous"]["sha256"];retained+=1
   assert retained==49 and [inv(r,True) for r in (left,right)]==private
   assert not (left/dl).exists() and (right/dl).exists() and not (right/dr).exists() and (left/dr).exists()
   record("sparse churn and 49 exact retained objects, deletes manual",previewMs=x,retained=retained,**f)
   ver=b.action("listVersions",profileId=pb,path=ea[1])[0]
   b.action("restoreVersion",status=400,profileId=pb,path=ea[1],versionId=ver["id"],targetPath=ea[1])
   b.action("restoreVersion",profileId=pb,path=ea[1],versionId=ver["id"],targetPath="recovered/prior.txt")
   assert digest((right/"recovered/prior.txt").read_bytes())==initial[ea[1]]
   for p,pid,root,n in ((b,pb,right,dl),(a,pa,left,dr)):
    v,_=plan(p,pid);row=next(i for i in v["actions"] if i["path"]==n);assert row["kind"]=="review-delete"
    p.action("archiveLocal",profileId=pid,planId=v["planId"],path=n,confirmArchive=True);assert not (root/n).exists()
    ver=p.action("listVersions",profileId=pid,path=n)[0];dest="recovered/"+P(n).name
    p.action("restoreVersion",profileId=pid,path=n,versionId=ver["id"],targetPath=dest);assert digest((root/dest).read_bytes())==initial[n]
   v,x=plan(a,pa);assert len(v["actions"])==11
   f=flow(a,b,pa,pb,v,(left,right),11,2);final=inv(left);assert final==inv(right) and len(final)==860 and [inv(r,True) for r in (left,right)]==private
   record("final exact 860 files, 51 prior versions",previewMs=x,**f)
   times=[]
   for _ in range(12):
    v,x=plan(a,pa);assert not kinds(v);times.append(x)
   a.restart();b.restart();v,x=plan(a,pa);assert not kinds(v) and inv(left)==inv(right)==final
   report.update(status="PASS",cleanPreviewMs=times,medianCleanPreviewMs=statistics.median(times),restartPreviewMs=x,finalFiles=len(final),finalBytes=sum(v[0] for v in final.values()),fullStateJsonBytes=[len(json.dumps(p.state())) for p in (a,b)],compactStateJsonBytes=[len(json.dumps(compact(p))) for p in (a,b)])
   a.close();b.close();a=b=None
 except Exception as e:
  report.update(status="FAIL",error=str(e));raise
 finally:
  for p in (a,b):
   if p:p.close()
  report["elapsedSeconds"]=round(time.monotonic()-start,3)
  args.output.write_text(json.dumps(report,indent=2)+"\n");print(json.dumps(report,indent=2),flush=True)
if __name__=="__main__":main()
