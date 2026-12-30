#!/usr/bin/env python3
"""Actual three-process loopback soak of the desktop service.
Synthetic data only; no bootstrap credentials or private paths printed.
Purpose: concurrency, bounded histories, no-clobber publication, no data loss
under repeated transfers and explicit staging cleanup.
"""
import argparse, hashlib, http.cookiejar, json, os, pathlib, random, subprocess, tempfile, time, urllib.parse, urllib.request, urllib.error

def sha(data): return hashlib.sha256(data).hexdigest()
def wait(fn, timeout=25):
    end=time.monotonic()+timeout
    while time.monotonic()<end:
        v=fn()
        if v: return v
        time.sleep(.08)
    raise AssertionError("condition timed out")
class Peer:
    def __init__(self,exe,root,name):
        self.root=root; self.inbox=root/"Inbox"; root.mkdir(mode=0o700,exist_ok=True);self.inbox.mkdir(mode=0o700,exist_ok=True)
        ready=root/f"ready-{time.time_ns()}.json"
        self.p=subprocess.Popen([exe,"--state-dir",str(root/"state"),"--inbox",str(self.inbox),"--name",name,"--listen","127.0.0.1:0","--disable-discovery","--no-open","--ready-file",str(ready)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        def get_ready():
            if self.p.poll() is not None:raise AssertionError(f"launcher exited {self.p.returncode} before readiness")
            return json.loads(ready.read_text()) if ready.is_file() else None
        try:config=wait(get_ready)
        except BaseException:
            if self.p.poll() is None:self.p.kill();self.p.wait()
            raise
        self.id=config["deviceId"];self.address=config["peerAddress"];ready.unlink(missing_ok=True);self.origin=urllib.parse.urlsplit(config["url"]).scheme+"://"+urllib.parse.urlsplit(config["url"]).netloc
        self.opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        with self.opener.open(config["url"],timeout=10) as r: assert r.status==200
    def req(self,path,body=None,ct="application/json"):
        headers={}
        if body is not None: headers={"Origin":self.origin,"Content-Type":ct}
        q=urllib.request.Request(self.origin+path,data=body,headers=headers)
        try:
            with self.opener.open(q,timeout=15) as r:return json.load(r)
        except urllib.error.HTTPError as e:
            msg=e.read(5000).decode("utf8","replace")
            raise AssertionError(f"HTTP {e.code} {path.split('?')[0]}: {msg}") from e
    def action(self,action,**values):return self.req("/api/action",json.dumps({"action":action,**values}).encode())
    def state(self):return self.req("/api/state")
    def stage(self,name,data):
        q=urllib.parse.urlencode({"name":name,"size":len(data),"group":"synthetic-soak"})
        s=self.req("/api/stage?"+q,data,"application/octet-stream");assert s["sha256"]==sha(data);return s["id"]
    def close(self):
        if self.p.poll() is None:
            try:self.action("quit")
            except Exception:pass
            try:self.p.wait(timeout=8)
            except subprocess.TimeoutExpired:self.p.kill();self.p.wait()
    def rss(self):
        try:
            for line in pathlib.Path(f"/proc/{self.p.pid}/status").read_text().splitlines():
                if line.startswith("VmRSS:"):return int(line.split()[1])*1024
        except OSError:pass
        return 0
def pair(a,b):
    inv=a.action("createInvite")["invitation"]
    b.action("pair",invitation=inv)
    wait(lambda:next((p for p in a.state()["pairRequests"] if p["id"]==b.id and p["status"]=="pending"),None))
    a.action("approvePair",id=b.id)
    wait(lambda:any(p["id"]==a.id and p["trusted"] for p in b.state()["peers"]))
def main():
    ap=argparse.ArgumentParser()
    ap.add_argument("--exe",required=True);ap.add_argument("--count",type=int,default=320);ap.add_argument("--out",required=True)
    args=ap.parse_args();exe=str(pathlib.Path(args.exe).resolve());assert 10<=args.count<=1000
    root=tempfile.TemporaryDirectory(prefix="offlinebridge-soak-");peers=[];started=time.monotonic()
    result={"binarySha256":sha(pathlib.Path(exe).read_bytes()),"scope":"three actual Linux launchers, loopback TLS, synthetic files; not Wi-Fi/hardware","countRequested":args.count}
    try:
        base=pathlib.Path(root.name)
        for key,label in [("a","Synthetic A"),("b","Synthetic B"),("c","Synthetic C")]:peers.append(Peer(exe,base/key,label))
        a,b,c=peers;pair(a,b);pair(a,c)
        rng=random.Random(62026);expected={b.id:{},c.id:{}};done=0;total_bytes=0;peak=0
        # Hold a pending transfer open throughout compaction on the other peer.
        held_data=b"this pending synthetic offer must survive history compaction"
        held=a.action("send",peerId=c.id,files=[a.stage("held.txt",held_data)])
        held_receipt=wait(lambda:next((o for o in c.state()["offers"] if o["status"]=="pending"),None))
        assert not (c.inbox/"held.txt").exists()
        known_receipts=set([held_receipt["id"]])
        while done<args.count:
            batch=[];spec={}
            for n in range(done,min(done+6,args.count)):
                target=c if n%8==0 else b
                # Same visible filename across two unrelated offers tests
                # no-clobber. Each other path is unique and Unicode/nested.
                name="collision.txt" if n in (1,2,3) else f"batch{n//32:03}/é-file-{n:04}.bin"
                if n%41==0:size=(4<<20)+17
                elif n%13==0:size=0
                else:size=rng.randrange(1,32769)
                data=rng.randbytes(size)
                st=a.stage(name,data)
                job=a.action("send",peerId=target.id,files=[st])
                batch.append(job["id"]); spec[job["id"]]=(target,name,sha(data),size)
                total_bytes+=size
            received={}
            deadline=time.monotonic()+90
            while time.monotonic()<deadline:
                for target in (b,c):
                    for o in target.state()["offers"]:
                        if o["id"] in known_receipts:continue
                        if o["status"]=="pending":
                            # Actual recipient-side approval; no file has been
                            # published without this request.
                            target.action("accept",id=o["id"])
                            known_receipts.add(o["id"])
                        if o["status"]=="completed":known_receipts.add(o["id"])
                jobs={j["id"]:j for j in a.state()["transfers"]}
                peak=max(peak,sum(p.rss() for p in peers))
                if all(j in jobs and jobs[j]["status"]=="completed" for j in batch):
                    for j in batch:
                        target,name,digest,size=spec[j];rid=jobs[j]["remoteId"]
                        receipts={x["id"]:x for x in target.state()["offers"]}
                        o=receipts.get(rid)
                        assert o and o["status"]=="completed", "receiver completion receipt missing"
                        actual=o["progress"][name]["publishedPath"];path=target.inbox/pathlib.PurePosixPath(actual)
                        assert path.is_file() and path.stat().st_size==size and sha(path.read_bytes())==digest
                        assert actual not in expected[target.id],"destination overwritten"
                        expected[target.id][actual]=digest
                    break
                time.sleep(.08)
            else:raise AssertionError("batch did not finish")
            a.action("clearFinishedStaging") # explicit test cleanup, originals never touched
            done+=len(batch)
            if done%30==0 or done==args.count:
                print(f"{done}/{args.count} verified, {total_bytes} bytes, combined RSS peak {peak/2**20:.1f} MiB",flush=True)
        assert (not (c.inbox/"held.txt").exists())
        c.action("accept",id=held_receipt["id"])
        wait(lambda:next((j for j in a.state()["transfers"] if j["id"]==held["id"] and j["status"]=="completed"),None))
        assert (c.inbox/"held.txt").read_bytes()==held_data
        expected[c.id]["held.txt"]=sha(held_data)
        # Ensure old terminal receipt pruning never deletes user files.
        for target in (b,c):
            for path,digest in expected[target.id].items():assert sha((target.inbox/pathlib.PurePosixPath(path)).read_bytes())==digest
        states={p.id:p.state() for p in peers}
        outgoing=len(states[a.id]["history"]);incoming=len(states[b.id]["offers"])
        assert outgoing<=256 and incoming<=256,"unbounded history"
        result.update({"status":"PASS","verifiedOffers":done+1,"verifiedBytes":total_bytes+len(held_data),"combinedPeakRSSBytes":peak,"elapsedSeconds":round(time.monotonic()-started,3),"senderRecentTerminalHistory":outgoing,"receiverBRetainedReceipts":incoming,"receiverBPublishedFiles":len(expected[b.id]),"receiverCPublishedFiles":len(expected[c.id]),"heldPendingSurvivedCompaction":True,"allPreviouslyReceivedHashesRetested":True})
    except Exception as e:
        result.update({"status":"FAIL","error":str(e),"elapsedSeconds":round(time.monotonic()-started,3)});raise
    finally:
        for p in reversed(peers):p.close()
        root.cleanup();pathlib.Path(args.out).write_text(json.dumps(result,indent=2)+"\n")
        print(json.dumps(result,indent=2))
if __name__=="__main__":main()
