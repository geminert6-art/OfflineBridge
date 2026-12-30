#!/usr/bin/env python3
"""Exercise a real desktop executable on disposable loopback-only state.

This test never prints launch links, device pins, session cookies or filenames
from any user workspace. Pass a freshly-built executable as the only argument.
"""
import argparse, hashlib, http.cookiejar, json, os, pathlib, subprocess, tempfile, time
import urllib.parse, urllib.request

def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("binary",type=pathlib.Path)
    binary=p.parse_args().binary.resolve(strict=True)
    ticks=time.monotonic()
    checks=[]
    def check(name,condition):
        if not condition:raise AssertionError(name)
        checks.append(name)
    with tempfile.TemporaryDirectory(prefix="offlinebridge-desktop-smoke-") as temp:
        base=pathlib.Path(temp);state=base/"private-state";inbox=base/"chosen-inbox"
        ready_dir=base/"signals";ready_dir.mkdir(mode=0o700)
        args=[str(binary),"--state-dir",str(state),"--inbox",str(inbox),"--name","Desktop smoke","--listen","127.0.0.1:0","--no-open","--disable-discovery"]
        processes=[]
        def launch(label):
            ready=ready_dir/(label+".json")
            proc=subprocess.Popen(args+["--ready-file",str(ready)],stdout=subprocess.PIPE,stderr=subprocess.PIPE)
            processes.append(proc)
            end=time.monotonic()+8
            while time.monotonic()<end:
                if ready.is_file():
                    data=json.loads(ready.read_text("utf-8"))
                    if "url" in data:return proc,data
                if proc.poll() is not None:raise RuntimeError(f"launcher exited early: {proc.returncode}")
                time.sleep(.015)
            raise RuntimeError("timeout waiting for private launcher readiness")
        try:
            owner,first=launch("first")
            check("first process owns LAN app",not first["reopened"] and first["pid"]==owner.pid)
            second=subprocess.run(args+["--ready-json"],capture_output=True,timeout=6,check=True)
            info=json.loads(second.stdout)
            check("second process securely reopens first",info["reopened"] and info["pid"]==owner.pid and info["deviceId"]==first["deviceId"])
            check("fresh one-use bootstrap",info["url"]!=first["url"])
            def authenticated(data):
                jar=http.cookiejar.CookieJar()
                # Never route local authenticated endpoints through environment proxies.
                browser=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(jar))
                u=urllib.parse.urlsplit(data["url"]);origin=u.scheme+"://"+u.netloc
                with browser.open(data["url"],timeout=5) as r: html=r.read()
                with browser.open(origin+"/api/state",timeout=5) as r: stateinfo=json.load(r)
                check("actual UI payload and authenticated state",b"OfflineBridge" in html and stateinfo["self"]["id"]==data["deviceId"])
                return browser,origin
            browser,origin=authenticated(info)
            req=urllib.request.Request(origin+"/api/action",data=b'{"action":"quit"}',headers={"Origin":origin,"Content-Type":"application/json"},method="POST")
            with browser.open(req,timeout=5) as r: check("explicit local quit accepted",json.load(r)["ok"])
            stdout,stderr=owner.communicate(timeout=8)
            check("owner exits with no session URL in normal output",owner.returncode==0 and first["url"].encode() not in stdout+stderr and info["url"].encode() not in stdout+stderr)
            marker=state/".offlinebridge-desktop-session-v1"
            check("graceful exit removes control marker",not marker.exists())
            crashed,crashinfo=launch("crash")
            check("identity survives orderly restart",crashinfo["deviceId"]==first["deviceId"])
            crashed.kill();crashed.communicate(timeout=5)
            check("abrupt stop leaves only untrusted old session marker",marker.is_file())
            fresh,freshinfo=launch("recovered")
            check("new owner replaces stale session without trusting old listener",not freshinfo["reopened"] and freshinfo["pid"]==fresh.pid and freshinfo["deviceId"]==first["deviceId"] and freshinfo["url"]!=crashinfo["url"])
            authenticated(freshinfo)
            fresh.terminate();fresh.communicate(timeout=8)
            if os.name!="nt":check("SIGTERM orderly cleanup",not marker.exists())
        finally:
            for proc in processes:
                if proc.poll() is None:proc.kill()
                proc.communicate(timeout=6)
    print(json.dumps({"status":"pass","binarySHA256":hashlib.sha256(binary.read_bytes()).hexdigest(),"seconds":round(time.monotonic()-ticks,3),"checks":checks,"count":len(checks)},indent=2))

if __name__=="__main__":main()
