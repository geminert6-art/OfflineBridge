#!/usr/bin/env python3
"""Wall-clock automatic reconciliation endurance on two genuine CLI services.
No external network, no real files. Sleeps between actual scheduled scans;
no forced ticks except explicit setup and manual recovery. Intended duration
45–75 minutes, depending on the real full-scrub and verification schedule.
"""
import argparse, datetime, hashlib, json, os, pathlib, tempfile, time
from soak import Peer, pair, sha, wait

def writing(root,name,data):
    p=root/pathlib.PurePosixPath(name);p.parent.mkdir(exist_ok=True,parents=True);p.write_bytes(data);return p

def same(path,data):
    try:return path.read_bytes()==data
    except FileNotFoundError:return False

def main():
    ap=argparse.ArgumentParser();ap.add_argument("--exe",required=True);ap.add_argument("--out",required=True);args=ap.parse_args()
    exe=str(pathlib.Path(args.exe).resolve());session=tempfile.TemporaryDirectory(prefix="offlinebridge-auto-endurance-");peers=[]
    report={"scope":"actual Linux desktop services, real production scheduler, local TLS only, synthetic files","binarySha256":sha(pathlib.Path(exe).read_bytes()),"events":[]}
    start=time.monotonic();peak=0
    def mark(name,info=None): 
        event={"name":name,"elapsedSeconds":round(time.monotonic()-start,2)}
        if info is not None:event["info"]=info
        report["events"].append(event);print(json.dumps(event),flush=True)
    def await_(name,fn,timeout=360):
        nonlocal peak
        end=time.monotonic()+timeout
        while time.monotonic()<end:
            peak=max(peak,sum(p.rss() for p in peers))
            if fn():mark(name);return
            time.sleep(2)
        raise AssertionError("timed out: "+name)
    try:
        base=pathlib.Path(session.name)
        peers.append(Peer(exe,base/"a","Endurance A"));peers.append(Peer(exe,base/"b","Endurance B"))
        a,b=peers;pair(a,b)
        ar=base/"folder-a";br=base/"folder-b";ar.mkdir();br.mkdir()
        for root in (ar,br):
            writing(root,"shared.txt",b"original version")
            writing(root,"conflict.txt",b"common version")
            writing(root,"delete.txt",b"retain this survivor")
            writing(root,"stealth.txt",b"alpha-0000")
        pa=a.action("addProfile",peerId=b.id,name="Endurance",root=str(ar))
        pb=b.action("addProfile",peerId=a.id,name="Endurance",root=str(br))
        a.action("previewSync",id=pa["id"]) # explicit setup only
        a.action("setAutoMode",profileId=pa["id"],autoMode="safe",confirmAuto=True)
        b.action("setAutoMode",profileId=pb["id"],autoMode="safe",confirmAuto=True)
        leader,lp=(a,pa) if a.id<b.id else (b,pb)
        def state():
            return leader.req("/api/state?view=compact").get("auto",{}).get(lp["id"],{})
        def verified():
            t=state().get("lastVerified","")
            return t and not t.startswith("0001")
        await_("first actual scheduled full comparison",verified,timeout=180)
        # No requestAutoCheck: follow actual production timer.
        await_("quiet metadata-only scheduled comparison",lambda:state().get("state")=="metadata-unchanged",timeout=360)
        writing(ar,"both/new-a.bin",b"A"*8192);writing(br,"both/new-b.bin",b"B"*12289)
        await_("two directions propagated",lambda:same(br/"both/new-a.bin",b"A"*8192) and same(ar/"both/new-b.bin",b"B"*12289))
        writing(ar,"shared.txt",b"new checked version")
        await_("one-sided change applied",lambda:same(br/"shared.txt",b"new checked version"))
        versions=b.action("listVersions",profileId=pb["id"],path="shared.txt")
        assert versions,"old version not retained"
        mark("prior version recoverable",len(versions))
        # Different local edits and one-sided deletion must never become auto writes.
        writing(ar,"conflict.txt",b"left independent edit")
        writing(br,"conflict.txt",b"right independent edit")
        (ar/"delete.txt").unlink()
        await_("manual conflict/delete noted",lambda:int(state().get("manual",0))>=2,timeout=420)
        assert same(ar/"conflict.txt",b"left independent edit") and same(br/"conflict.txt",b"right independent edit")
        assert not (ar/"delete.txt").exists() and same(br/"delete.txt",b"retain this survivor")
        mark("no silent conflict overwrite or resurrection")
        # Resolve both originals outside the app in this synthetic fixture.
        writing(ar,"conflict.txt",b"explicitly reconciled");writing(br,"conflict.txt",b"explicitly reconciled")
        (br/"delete.txt").unlink()
        await_("returned to quiet linked state",lambda:state().get("state")=="metadata-unchanged",timeout=480)
        # Same-stat content edit (same inode, length, restored mtime). Idle
        # hints may skip it, but actual periodic SHA-256 scrub must catch it.
        victim=ar/"stealth.txt";st=victim.stat();victim.write_bytes(b"omega-0000");os.utime(victim,ns=(st.st_atime_ns,st.st_mtime_ns))
        mark("same-length restored-mtime edit planted")
        await_("required periodic full scrub found exact hidden edit",lambda:same(br/"stealth.txt",b"omega-0000"),timeout=1250)
        # Off withdraws all background file/metadata use; let a full timer
        # opportunity pass without any Check now. Then explicit re-opt-in.
        b.action("setAutoMode",profileId=pb["id"],autoMode="off",confirmAuto=True)
        writing(ar,"off-check.txt",b"must not transfer while peer off")
        cutoff=time.monotonic()+155
        while time.monotonic()<cutoff:
            assert not (br/"off-check.txt").exists(),"background sent while Off"
            peak=max(peak,sum(p.rss() for p in peers));time.sleep(3)
        mark("Off held through a real polling interval")
        b.action("setAutoMode",profileId=pb["id"],autoMode="safe",confirmAuto=True)
        await_("explicit bilateral re-opt-in applied fresh change",lambda:same(br/"off-check.txt",b"must not transfer while peer off"),timeout=420)
        # Another quiet interval confirms no duplicate publications or hidden rewrites.
        await_("quiet after convergence",lambda:state().get("state")=="metadata-unchanged",timeout=480)
        for root in (ar,br):
            assert same(root/"both/new-a.bin",b"A"*8192) and same(root/"both/new-b.bin",b"B"*12289)
            assert same(root/"shared.txt",b"new checked version") and same(root/"stealth.txt",b"omega-0000")
            assert same(root/"conflict.txt",b"explicitly reconciled") and not (root/"delete.txt").exists()
        report.update({"status":"PASS","elapsedSeconds":round(time.monotonic()-start,2),"combinedPeakRSSBytes":peak,"allOriginalsAndExpectedHashesRechecked":True})
    except Exception as e:
        report.update({"status":"FAIL","error":str(e),"elapsedSeconds":round(time.monotonic()-start,2),"combinedPeakRSSBytes":peak});raise
    finally:
        for p in reversed(peers):p.close()
        session.cleanup();pathlib.Path(args.out).write_text(json.dumps(report,indent=2)+"\n");print(json.dumps(report,indent=2),flush=True)
if __name__=="__main__":main()
