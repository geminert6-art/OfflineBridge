#!/usr/bin/env python3
"""Bounded sustained-use test of actual OfflineBridge CLI peers + Chromium.

Linux loopback, disposable files/identities only. One browser, two viewport
contexts, no emulator, no user profile, no external network operations. The
main duration measures the workload after setup/pairing, not incidental sleep.
Use --smoke for a short harness/selector check; never call a smoke run a soak.
"""
from __future__ import annotations

import argparse
import collections
import contextlib
import hashlib
import json
import math
import os
import pathlib
import random
import re
import signal
import subprocess
import sys
import tempfile
import time
import traceback
import urllib.parse

import psutil
from playwright.sync_api import Error, expect, sync_playwright

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "web" / "tests"))
from live_browser import button, close, nav
from resilience_browser import Station, fresh_invite, join, sha


def safe_error(err):
    # Do not retain one-use launch/pairing credentials or actual local URL
    # query parameters in reports, even though every test identity is fake.
    txt = str(err)
    txt = re.sub(r'https?://[^\s\'"]+', '<local URL omitted>', txt)
    txt = re.sub(r"[A-Za-z0-9_-]{32,}", "<opaque ID omitted>", txt)
    return txt[:700]


def percentile(values, q):
    if not values:
        return None
    v = sorted(values)
    return round(v[max(0, min(len(v)-1, math.ceil(q*len(v))-1))], 3)


def stats(values):
    if not values:
        return {}
    return {"count": len(values), "min": round(min(values),3),
            "median": percentile(values,.5), "p95": percentile(values,.95),
            "p99": percentile(values,.99), "max": round(max(values),3)}


def atomic_json(path, data):
    dst = path.with_suffix(".writing")
    with dst.open("w", encoding="utf-8") as f:
        json.dump(data, f, indent=2, ensure_ascii=False)
        f.write("\n")
        f.flush()
        os.fsync(f.fileno())
    os.replace(dst, path)


class Wire:
    """CDP observation only: never intercept or synthesize app responses."""

    def __init__(self, label, page, context, local_origin, phase, errors):
        self.label = label
        self.page = page
        self.origin = local_origin
        self.phase = phase
        self.errors = errors
        self.pending = {}
        self.routes = collections.defaultdict(list)
        self.phase_counts = collections.Counter()
        self.http_errors = []
        self.external = []
        self.failures = []
        self.aborted = 0
        self.cdp = context.new_cdp_session(page)
        self.cdp.send("Network.enable", {"maxPostDataSize":2048, "maxTotalBufferSize":2*1024*1024, "maxResourceBufferSize":256*1024})
        with contextlib.suppress(Error):
            self.cdp.send("Performance.enable")
        self.cdp.on("Network.requestWillBeSent", self.on_request)
        self.cdp.on("Network.responseReceived", self.on_response)
        self.cdp.on("Network.dataReceived", self.on_data)
        self.cdp.on("Network.loadingFinished", self.on_finish)
        self.cdp.on("Network.loadingFailed", self.on_fail)
        page.on("pageerror", lambda err: errors.append({"page":label,"type":"pageerror","message":safe_error(err)}))
        page.on("console", lambda msg: errors.append({"page":label,"type":"console-error","message":safe_error(msg.text)}) if msg.type=="error" else None)

    def on_request(self, e):
        req = e["request"]
        url = urllib.parse.urlsplit(req["url"])
        route = url.path
        origin = f"{url.scheme}://{url.netloc}"
        if url.scheme in ("http","https") and origin != self.origin:
            self.external.append({"page":self.label,"origin":origin,"path":route[:200]})
        elif url.scheme not in ("http","https","data","blob","about"):
            self.external.append({"page":self.label,"scheme":url.scheme,"path":"omitted"})
        if not route.startswith("/api/"):
            return
        if route == "/api/state":
            route += ":compact" if urllib.parse.parse_qs(url.query).get("view")==["compact"] else ":full-or-unknown"
        elif route == "/api/action":
            try:
                action = json.loads(req.get("postData") or "{}").get("action", "unknown")
                route += ":" + (action if isinstance(action,str) and re.fullmatch("[a-zA-Z]+",action) else "unknown")
            except (ValueError, TypeError):
                route += ":unknown"
        rid=e["requestId"]
        self.pending[rid]={"route":route,"start":e["timestamp"],"phase":self.phase[0],"body":0,"status":None}

    def on_response(self, e):
        item=self.pending.get(e["requestId"])
        if item is not None:
            item["status"]=e["response"].get("status")

    def on_data(self,e):
        item=self.pending.get(e["requestId"])
        if item is not None:
            item["body"]+=e.get("dataLength",0)

    def on_finish(self,e):
        item=self.pending.pop(e["requestId"],None)
        if item is None:return
        route=item["route"]
        row={"ms":max(0,(e["timestamp"]-item["start"])*1000),
             "decodedBodyBytes":item["body"],
             "encodedReceivedBytes":e.get("encodedDataLength",0),
             "status":item["status"]}
        self.routes[route].append(row)
        self.phase_counts[(item["phase"],route)]+=1
        if item["status"] is not None and item["status"]>=400:
            self.http_errors.append({"route":route,"status":item["status"],"phase":item["phase"]})

    def on_fail(self,e):
        item=self.pending.pop(e["requestId"],None)
        if item is None:return
        if e.get("canceled") or e.get("errorText")=="net::ERR_ABORTED":
            # Modal details/search and navigation deliberately abort obsolete
            # requests. Count separately from actual failed network operations.
            self.aborted+=1
        else:
            self.failures.append({"route":item["route"],"phase":item["phase"],"message":safe_error(e.get("errorText","unknown"))})

    def count(self,route):
        return len(self.routes.get(route,()))

    def summary(self):
        return {"requests":{k:{"count":len(v),
                                 "durationMilliseconds":stats([r["ms"] for r in v]),
                                 "decodedBodyBytes":stats([r["decodedBodyBytes"] for r in v]),
                                 "encodedReceivedBytes":stats([r["encodedReceivedBytes"] for r in v]),
                                 "totalDecodedBodyBytes":sum(r["decodedBodyBytes"] for r in v),
                                 "totalEncodedReceivedBytes":sum(r["encodedReceivedBytes"] for r in v)}
                            for k,v in sorted(self.routes.items())},
                "phaseCounts":[{"phase":p,"route":r,"count":n} for (p,r),n in sorted(self.phase_counts.items())],
                "abortedAPIRequests":self.aborted,"unfinishedAPIRequests":len(self.pending),
                "httpErrors":self.http_errors,"unexpectedNetworkFailures":self.failures,
                "externalRequests":self.external}

    def memory(self, collect=False):
        result={}
        try:
            if collect:self.cdp.send("HeapProfiler.collectGarbage")
            result["heap"]=self.cdp.send("Runtime.getHeapUsage")
        except Error as err:
            result["heapUnavailable"]=safe_error(err)
        try:
            result["dom"]=self.cdp.send("Memory.getDOMCounters")
        except Error as err:
            result["domUnavailable"]=safe_error(err)
        try:
            allowed={"JSHeapUsedSize","JSHeapTotalSize","Documents","Nodes","JSEventListeners","LayoutCount","RecalcStyleCount","TaskDuration","ScriptDuration","LayoutDuration","RecalcStyleDuration"}
            result["performance"]={m["name"]:m["value"] for m in self.cdp.send("Performance.getMetrics")["metrics"] if m["name"] in allowed}
        except Error as err:
            result["performanceUnavailable"]=safe_error(err)
        result["visibleDOM"]=self.page.evaluate("({elements:document.querySelectorAll('*').length,dialogs:document.querySelectorAll('dialog[open]').length,visibility:document.visibilityState,viewport:[innerWidth,innerHeight],overflow:document.documentElement.scrollWidth-innerWidth})")
        return result


def process_sample(stations):
    def get(pid):
        p=psutil.Process(pid)
        cpu=p.cpu_times()
        return {"pid":pid,"rssBytes":p.memory_info().rss,"cpuSeconds":cpu.user+cpu.system}
    peers={name:get(st.proc.pid) for name,st in stations.items()}
    browser=[]
    for p in psutil.Process().children(recursive=True):
        try:
            cmd=p.cmdline()
            binary=pathlib.Path(cmd[0]).name.lower() if cmd else ""
            if "chromium" not in binary and not binary.startswith("chrome"):
                continue
            x=get(p.pid)
            x["kind"]=next((a[7:] for a in cmd if a.startswith("--type=")),"browser")
            browser.append(x)
        except (psutil.NoSuchProcess,psutil.AccessDenied,IndexError):
            pass
    cgroup={}
    for key in ("memory.current","memory.max"):
        path=pathlib.Path("/sys/fs/cgroup")/key
        try:
            v=path.read_text().strip()
            if v!="max":cgroup[key]=int(v)
        except (OSError,ValueError):pass
    return {"peers":peers,
            "chromium":{"processCount":len(browser),"rssSumBytes":sum(p["rssBytes"] for p in browser),
                        "cpuSumSeconds":sum(p["cpuSeconds"] for p in browser),
                        "rendererCount":sum(p["kind"]=="renderer" for p in browser),
                        "rendererRSSSumBytes":sum(p["rssBytes"] for p in browser if p["kind"]=="renderer"),
                        "processes":browser},
            "cgroup":cgroup,"availableSystemBytes":psutil.virtual_memory().available}


def settings(page, **fields):
    return page.evaluate(
        """async fields=>{
          const response=await fetch('/api/action',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action:'settings',...fields})});
          return {ok:response.ok,status:response.status};
        }""",fields)


def test_inputs(base, number, bytes_n):
    base.mkdir(mode=0o700,parents=True,exist_ok=False)
    # The final path cannot appear in a normal two-entry compact sample.
    paths=[]
    for i in range(16):
        p=base/f"sample-{number:02d}-{i:02d}.txt"
        p.write_text(f"OfflineBridge soak fixture batch={number} leaf={i}\n",encoding="utf-8")
        paths.append(p)
    heavy=base/f"zz-hidden-batch-{number:02d}.bin"
    rng=random.Random(573612+number)
    with heavy.open("wb") as f:
        remaining=bytes_n
        while remaining:
            n=min(remaining,64*1024)
            f.write(rng.randbytes(n));remaining-=n
    paths.append(heavy)
    return paths,heavy.name


def find_activity(page, hidden):
    nav(page,"Activity")
    button(page,"All").click()
    search=page.get_by_role("searchbox",name="Find a transfer")
    search.fill(hidden)
    expect(page.locator(".log-row")).to_have_count(1,timeout=12000)
    return search


def open_hidden_detail(page, hidden):
    page.get_by_role("button",name=re.compile(r"^View details for ")).first.click()
    page.get_by_role("heading",name="Transfer details",exact=True).wait_for()
    page.get_by_role("searchbox",name="Find a file").fill(hidden)
    row=page.locator(".manifest-file").filter(has_text=hidden)
    expect(row).to_have_count(1)
    summary=row.locator("summary")
    if row.get_attribute("open") is None:summary.click()
    summary.focus()
    expect(row).to_have_attribute("open","")
    return row,summary


def main(args):
    binary=pathlib.Path(args.peer).resolve()
    chrome=pathlib.Path(args.chrome).resolve()
    output=pathlib.Path(args.output).resolve()
    output.mkdir(parents=True,exist_ok=True)
    if args.smoke:
        duration=95
        active_every=[5]
        big=1<<20
    else:
        duration=args.duration_seconds
        if not 1200<=duration<=1800:
            raise SystemExit("sustained measurement requires 1200..1800 seconds; use --smoke for a selector check")
        active_every=[int(duration*f) for f in (.04,.20,.36,.52,.68,.84)]
        big=4<<20
    report={"status":"RUNNING","measurement":"SMOKE ONLY" if args.smoke else "SUSTAINED",
            "kind":"actual two production CLI peers, one headless Chromium, desktop/mobile contexts, disposable synthetic data; Linux TCP loopback only",
            "binarySHA256":sha(binary),"harnessSHA256":sha(pathlib.Path(__file__)),
            "chrome":subprocess.check_output([str(chrome),"--version"],text=True,timeout=8).strip(),
            "plannedDurationSeconds":duration,"plannedBatches":len(active_every),
            "window":{"desktop":[1440,900],"mobile":[393,852]},"checks":[],"batches":[],"samples":[]}
    errors=[]
    wires={}
    phase=["warmup"]
    soak_start=None
    elapsed_origin=time.monotonic()
    latest_sample=0.0
    last_hidden={}
    last_screenshot=""
    samples_path=output/"samples.jsonl"
    if samples_path.exists():raise SystemExit("choose a fresh output directory")
    stations={}
    pages={}
    baseline={}
    gc_after={}
    report["limitations"]=["Linux cloud loopback; no physical Android/Windows, Wi-Fi, radio, battery, camera or native wrapper claims.",
                           "CDP encodedReceivedBytes include protocol overhead as reported by Chromium; decoded body counts are observed separately.",
                           "Summed process RSS may double-count shared pages. Sampled peak, not a guaranteed bound. CPU sums may undercount exited children.",
                           "Heap/DOM counters are sampled; ordinary samples are not forced GC. Separate start/end GC probes are diagnostic only.",
                           "Normal UI compact polling; settings use the same authenticated local action to configure 64 KiB/s. No instrumentation fetches full state."]
    def check(label,ok=True,detail=None):
        item={"name":label,"pass":bool(ok)}
        if detail is not None:item["detail"]=detail
        report["checks"].append(item)
        print("PASS" if ok else "FAIL",label,flush=True)
        if not ok:raise AssertionError(label)
    def snapshot_report():
        report["elapsedWallSeconds"]=round(time.monotonic()-elapsed_origin,3)
        report["measurementSeconds"]=round(time.monotonic()-soak_start,3) if soak_start is not None else 0
        report["wire"]={name:w.summary() for name,w in wires.items()}
        report["runtimeErrors"]=errors
        atomic_json(output/"report.json",report)
    def sample(force=False,garbage=False):
        nonlocal latest_sample
        now=time.monotonic()
        if not force and now-latest_sample<30:return None
        process=process_sample(stations)
        row={"tSeconds":round(now-(soak_start or elapsed_origin),3),"phase":phase[0],"forcedGC":garbage,
             "process":process,"views":{name:w.memory(collect=garbage) for name,w in wires.items()}}
        report["samples"].append(row);latest_sample=now
        with samples_path.open("a",encoding="utf-8") as f:
            json.dump(row,f,separators=(",",":"));f.write("\n");f.flush()
        snapshot_report()
        if process["availableSystemBytes"]<256*(1<<20):raise RuntimeError("resource guard: available memory below 256 MiB")
        if process["chromium"]["rssSumBytes"]>args.browser_rss_cap_mib*(1<<20):raise RuntimeError("resource guard: Chromium sampled summed RSS exceeded limit")
        if any(x["rssBytes"]>256*(1<<20) for x in process["peers"].values()):raise RuntimeError("resource guard: one CLI peer exceeded 256 MiB RSS")
        for view in row["views"].values():
            if view["visibleDOM"]["overflow"]>1:raise AssertionError(f"document overflow during {phase[0]}")
        if errors or any(w.external or w.http_errors or w.failures for w in wires.values()):
            raise RuntimeError("unexpected UI/network error; see report")
        return row
    def screenshot(page,name):
        nonlocal last_screenshot
        page.screenshot(path=str(output/name),full_page=False,animations="disabled")
        last_screenshot=name
    def drive_idle_until(until):
        while time.monotonic()<until:
            pages["desktop"].wait_for_timeout(max(1,min(1000,int((until-time.monotonic())*1000))))
            sample()
    def settle_activity():
        for name,p in pages.items():
            close(p);nav(p,"Activity");button(p,"All").click()
            q=p.get_by_role("searchbox",name="Find a transfer")
            if q.count():q.fill("")
    def visit_history():
        phase[0]="navigation"
        for label,p in pages.items():
            close(p)
            nav(p,"Transfer desk")
            p.get_by_role("heading",name="Devices",exact=True).wait_for()
            nav(p,"Folder links")
            p.get_by_role("heading",name="Folder links",exact=True).wait_for()
            nav(p,"Transfer desk")
            p.get_by_role("heading",name="Transfer desk",exact=True).wait_for()
            if last_hidden.get(label):
                q=find_activity(p,last_hidden[label])
                row,summary=open_hidden_detail(p,last_hidden[label])
                expect(row).to_contain_text("Verified and published",timeout=10000)
                expect(summary).to_be_focused()
                p.keyboard.press("Escape")
                expect(p.locator("dialog")).not_to_be_visible()
                q.fill("")
            button(p,"Refresh").click() if button(p,"Refresh").count()==1 and button(p,"Refresh").is_visible() else None
        phase[0]="idle"
        sample()
    def transfer(num,src,dst,root):
        phase[0]=f"batch-{num:02d}"
        sender,receiver=pages[src],pages[dst]
        paths,hidden=test_inputs(root/f"inputs-{num:02d}",num,big)
        want={p.name:sha(p) for p in paths}
        total=sum(p.stat().st_size for p in paths)
        last_hidden[src]=hidden;last_hidden[dst]=hidden
        for p in pages.values():close(p);nav(p,"Transfer desk")
        # Actual uploader and rendered send/accept routes, not seeded JSON.
        sender.locator("#file-input").set_input_files([str(p) for p in paths])
        expect(button(sender,"Send offer")).to_be_enabled(timeout=30000)
        button(sender,"Send offer").click()
        button(receiver,"Review").first.wait_for(timeout=30000)
        check(f"batch {num} no receiver publication before approval",not any((stations[dst].inbox/p.name).exists() for p in paths))
        button(receiver,"Review").first.click()
        receiver.get_by_role("heading",name="Review incoming files",exact=True).wait_for()
        receiver.get_by_role("searchbox",name="Find a file").fill(hidden)
        entry=receiver.locator(".manifest-file").filter(has_text=hidden)
        expect(entry).to_have_count(1)
        entry.locator("summary").click()
        expect(entry.locator(".hash")).to_have_text(want[hidden])
        if num==1:screenshot(receiver,f"{dst}-approval.png")
        begin=time.monotonic()
        button(receiver,"Accept files").click()
        expect(receiver.locator("dialog")).not_to_be_visible()
        sender_search=find_activity(sender,hidden)
        receiver_search=find_activity(receiver,hidden)
        row,summary=open_hidden_detail(receiver,hidden)
        detail_start=wires[dst].count("/api/action:transferDetails")
        if num==1:screenshot(receiver,f"{dst}-active.png")
        # Exact bytes are published only after receiver hash verification.
        # Keep live details open with its selected path and focused summary;
        # compact polls and actual full-detail revision updates continue.
        until=time.monotonic()+200
        out=stations[dst].inbox
        while not all((out/p.name).is_file() for p in paths):
            if time.monotonic()>until:raise AssertionError(f"batch {num} timed out waiting for verified publication")
            receiver.wait_for_timeout(1000);sample()
        for p in paths:
            q=out/p.name
            if sha(q)!=want[p.name] or q.stat().st_size!=p.stat().st_size:raise AssertionError("independent verification mismatch")
        expect(row).to_contain_text("Verified and published",timeout=20000)
        expect(row).to_have_attribute("open","")
        expect(summary).to_be_focused()
        expect(receiver.get_by_role("searchbox",name="Find a file")).to_have_value(hidden)
        detail_updates=wires[dst].count("/api/action:transferDetails")-detail_start
        check(f"batch {num} hidden full-detail progress refresh preserved expanded path, focus and exact bytes",detail_updates>0)
        receiver.keyboard.press("Escape")
        expect(receiver.locator("dialog")).not_to_be_visible()
        # The search still selects this exact hidden path, so an unrelated
        # previously completed activity cannot satisfy the confirmation.
        for p in (sender,receiver):
            expect(p.locator(".log-row")).to_have_count(1)
            p.locator(".log-row").get_by_text("Completed",exact=True).first.wait_for(timeout=16000)
        receiver_search.fill("")
        sender_search.fill("")
        completed=time.monotonic()
        report["batches"].append({"number":num,"from":src,"to":dst,"fileCount":len(paths),"verifiedBytes":total,
                                  "elapsedAcceptToFinishedSeconds":round(completed-begin,3),
                                  "verifiedSHA256":want,"detailUpdates":detail_updates,
                                  "hiddenSearchRequests":{k:wires[k].count("/api/action:activitySearch") for k in (src,dst)}})
        phase[0]="idle"
        settle_activity();sample(force=True)
        remembered=wires[dst].count("/api/action:transferDetails")
        prev_poll=wires[dst].count("/api/state:compact")
        drive_idle_until(time.monotonic()+4)
        check(f"batch {num} closing details stopped complete transfers fetches; compact polls continued",
              wires[dst].count("/api/action:transferDetails")==remembered and wires[dst].count("/api/state:compact")>prev_poll)
    def report_metrics():
        ordinary=[s for s in report["samples"] if not s["forcedGC"]]
        if not ordinary:return
        out={}
        for name in wires:
            h=[s["views"][name].get("heap",{}).get("usedSize") for s in ordinary]
            d=[s["views"][name].get("dom",{}).get("nodes") for s in ordinary]
            listeners=[s["views"][name].get("dom",{}).get("jsEventListeners") for s in ordinary]
            out[name]={"sampledUsedJSHeapBytes":stats([v for v in h if isinstance(v,(int,float))]),
                       "sampledDOMNodes":stats([v for v in d if isinstance(v,(int,float))]),
                       "sampledJSEventListeners":stats([v for v in listeners if isinstance(v,(int,float))])}
        process={"ChromiumRSSSumBytes":stats([s["process"]["chromium"]["rssSumBytes"] for s in ordinary]),
                 "rendererRSSSumBytes":stats([s["process"]["chromium"]["rendererRSSSumBytes"] for s in ordinary]),
                 "peerRSSBytes":{n:stats([s["process"]["peers"][n]["rssBytes"] for s in ordinary]) for n in stations}}
        if len(ordinary)>1:
            a,b=ordinary[0],ordinary[-1];dt=b["tSeconds"]-a["tSeconds"]
            if dt>0:
                process["sampleWindowSeconds"]=round(dt,3)
                process["averageChromiumCPUCoresApprox"]=round(max(0,b["process"]["chromium"]["cpuSumSeconds"]-a["process"]["chromium"]["cpuSumSeconds"])/dt,4)
                process["averagePeerCPUCoresApprox"]={n:round(max(0,b["process"]["peers"][n]["cpuSeconds"]-a["process"]["peers"][n]["cpuSeconds"])/dt,4) for n in stations}
        report["sampleSummary"]={"views":out,"process":process}
        report["diagnosticGC"]={"atStart":baseline,"atEnd":gc_after}
    try:
        with tempfile.TemporaryDirectory(prefix="ob-sustained-") as temp, sync_playwright() as pw, contextlib.ExitStack() as stack:
            tmp=pathlib.Path(temp)
            for name in ("desktop","mobile"):
                st=Station(binary,tmp/name,"Laptop fixture" if name=="desktop" else "Phone fixture")
                st.launch();stations[name]=st;stack.callback(st.stop)
            browser=pw.chromium.launch(executable_path=str(chrome),headless=True,args=["--no-sandbox","--disable-dev-shm-usage","--disable-background-networking","--disable-gpu","--renderer-process-limit=2"])
            stack.callback(browser.close)
            for name,st in stations.items():
                ctx=browser.new_context(viewport={"width":1440,"height":900} if name=="desktop" else {"width":393,"height":852},
                                        is_mobile=name=="mobile",has_touch=name=="mobile",device_scale_factor=1,
                                        reduced_motion="reduce",color_scheme="light" if name=="desktop" else "dark")
                p=ctx.new_page();p.set_default_timeout(18000);pages[name]=p
                u=urllib.parse.urlsplit(st.ready["url"])
                wires[name]=Wire(name,p,ctx,f"{u.scheme}://{u.netloc}",phase,errors)
                st.open(p)
            a,b=pages["desktop"],pages["mobile"]
            join(a,fresh_invite(b))
            button(b,"Review request").click()
            b.locator("#confirm-fingerprint").check()
            button(b,"Trust device").tap()
            a.get_by_text("Pairing complete. This device is now trusted.",exact=True).wait_for(timeout=25000)
            close(a)
            check("actual two local CLI peers paired with explicit trust")
            for p in pages.values():
                answer=settings(p,sendLimitKiB=64)
                check("real rate limit configured",answer["ok"],answer["status"])
            settle_activity()
            a.wait_for_timeout(2200)
            check("ordinary compact UI polling observed",all(w.count("/api/state:compact")>0 for w in wires.values()))
            screenshot(a,"desktop-start.png");screenshot(b,"mobile-start.png")
            soak_start=time.monotonic();phase[0]="idle"
            baseline_sample=sample(force=True,garbage=True)
            baseline=baseline_sample["views"]
            sample(force=True)
            end=soak_start+duration
            next_round=0;next_nav=soak_start+26 if args.smoke else soak_start+95
            while time.monotonic()<end:
                now=time.monotonic()
                if next_round<len(active_every) and now>=soak_start+active_every[next_round]:
                    num=next_round+1
                    src,dst=("desktop","mobile") if num%2 else ("mobile","desktop")
                    transfer(num,src,dst,tmp)
                    next_round+=1
                elif now>=next_nav:
                    visit_history()
                    next_nav=now+(22 if args.smoke else 77)
                else:
                    drive_idle_until(min(end,now+2))
            check("planned complete transfer batches",len(report["batches"])==len(active_every),len(report["batches"]))
            check("measurement ran for requested sustained wall duration",args.smoke or time.monotonic()-soak_start>=duration)
            phase[0]="settled";settle_activity();a.wait_for_timeout(4000)
            screenshot(a,"desktop-steady.png");screenshot(b,"mobile-steady.png")
            sample(force=True)
            gc_after=sample(force=True,garbage=True)["views"]
            for name,w in wires.items():
                check(f"{name} used compact state, never ordinary full-state polling",w.count("/api/state:compact")>=max(3,duration//12) and w.count("/api/state:full-or-unknown")==0,
                      {"compactRequests":w.count("/api/state:compact"),"fullRequests":w.count("/api/state:full-or-unknown")})
                check(f"{name} exposed CDP heap and DOM counters","heap" in baseline[name] and "dom" in baseline[name] and "heap" in gc_after[name] and "dom" in gc_after[name])
            check("no JavaScript exceptions, console errors, outside requests or unanticipated API failures",not errors and all(not w.external and not w.http_errors and not w.failures for w in wires.values()))
            report["status"]="PASS"
    except BaseException as err:
        report["status"]="CANCELLED" if isinstance(err,KeyboardInterrupt) else "FAIL"
        report["error"]={"type":type(err).__name__,"message":safe_error(err),
                         "trace":[{"file":pathlib.Path(x.filename).name,"line":x.lineno,"function":x.name} for x in traceback.extract_tb(err.__traceback__)]}
        print(report["status"],report["error"],flush=True)
        for name,p in pages.items():
            with contextlib.suppress(Exception): screenshot(p,f"{name}-failure.png")
    finally:
        report["lastScreenshot"]=last_screenshot
        report_metrics()
        snapshot_report()
    return 0 if report["status"]=="PASS" else 1


if __name__=="__main__":
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--peer",required=True)
    ap.add_argument("--chrome",required=True)
    ap.add_argument("--output",required=True)
    ap.add_argument("--duration-seconds",type=int,default=1440)
    ap.add_argument("--browser-rss-cap-mib",type=int,default=1000)
    ap.add_argument("--smoke",action="store_true")
    signal.signal(signal.SIGTERM,lambda *_: (_ for _ in ()).throw(KeyboardInterrupt("soak interrupted")))
    raise SystemExit(main(ap.parse_args()))
