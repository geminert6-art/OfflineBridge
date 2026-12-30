#!/usr/bin/env python3
"""High-history production-browser endurance after actual receipt pruning.

Use only new disposable loopback CLI profiles and synthetic content.
Prefill through the authenticated local API, genuine paired TLS transfers,
explicit test receiver approval and independent file hashes. Then run a
long naturally timed two-viewport browser session against retained history.
No state seeding, fake API, shortened app timers or real personal files.
"""
from __future__ import annotations

import argparse
import collections
import contextlib
import hashlib
import json
import pathlib
import re
import signal
import tempfile
import time
import traceback
import urllib.parse

from playwright.sync_api import expect, sync_playwright

from sustained_browser_bounded_observer import (
    Station, Wire, atomic_json, button, close, fresh_invite, join, nav,
    process_sample, safe_error, sha, stats,
)

RECEIPT_CAP = 192
HELD_NAME = "held-never-approved.txt"


class ReceiptWire(Wire):
    # Same bounded CDP observer as R11, with only one safe response boolean
    # added. Never save actual private state or digests from response headers.
    def on_response(self, e):
        super().on_response(e)
        item = self.pending.get(e["requestId"])
        if item is not None:
            headers = {str(k).lower(): str(v) for k,v in e["response"].get("headers", {}).items()}
            item["receiptsUnchanged"] = headers.get("x-offlinebridge-receipts-unchanged") == "1"
    def on_finish(self, e):
        item = self.pending.get(e["requestId"])
        super().on_finish(e)
        if item is not None:
            self.routes[item["route"]][-1]["receiptsUnchanged"] = item.get("receiptsUnchanged",False)

def path_fact(data: bytes):
    return {"size": len(data), "sha256": hashlib.sha256(data).hexdigest()}


def one(rows, pred, message):
    matches = [r for r in rows if pred(r)]
    assert len(matches) == 1, message
    return matches[0]


def has_path(rec, name):
    return any(f.get("path") == name for f in rec.get("files") or [])


class Local:
    """Separate authenticated Playwright request client; never fetch full state.

    These setup/observation requests share cookies with the actual rendered UI
    but are counted separately from naturally occurring browser CDP requests.
    """
    def __init__(self, page, origin):
        self.page, self.origin = page, origin
        self.calls = collections.Counter()
    def get_state(self):
        self.calls["compactObservation"] += 1
        r = self.page.request.get(self.origin + "/api/state?view=compact", timeout=10000)
        try:
            assert r.ok, "compact observation failed: HTTP " + str(r.status)
            return r.json()
        finally:
            r.dispose()
    def post(self, event, args):
        self.calls[event] += 1
        r = self.page.request.post(
            self.origin + "/api/action",
            headers={"Origin": self.origin, "Content-Type": "application/json"},
            data={"action": event, **args}, timeout=15000,
        )
        try:
            assert r.ok, event + " failed: HTTP " + str(r.status)
            return r.json()
        finally:
            r.dispose()
    def stage(self, name, data):
        self.calls["stage"] += 1
        q = urllib.parse.urlencode({"name": name, "size": len(data), "group": "history-fixture"})
        r = self.page.request.post(
            self.origin + "/api/stage?" + q,
            headers={"Origin": self.origin, "Content-Type": "application/octet-stream"},
            data=data, timeout=20000,
        )
        try:
            assert r.status == 201, "stage failed: HTTP " + str(r.status)
            result = r.json()
            assert result["sha256"] == path_fact(data)["sha256"] and result["size"] == len(data)
            return result["id"]
        finally:
            r.dispose()


def main(args):
    duration = 35 if args.smoke else args.duration_seconds
    prefill_count = 8 if args.smoke else args.prefill
    slots = [3] if args.smoke else [round(duration * (0.02 + i * 0.094)) for i in range(10)]
    if not args.smoke and (not 3000 <= duration <= 3600 or not 200 <= prefill_count <= 250):
        raise SystemExit("Use 3000..3600 seconds and 200..250 prefilled receipts; --smoke for selector check")
    binary = pathlib.Path(args.peer).resolve()
    chrome = pathlib.Path(args.chrome).resolve()
    axe_code = pathlib.Path(args.axe).read_text()
    if sha(binary) != args.expected_sha.lower():
        raise SystemExit("Frozen production candidate SHA does not match")
    output = pathlib.Path(args.output).resolve()
    output.mkdir(parents=True, exist_ok=True)
    if (output / "report.json").exists() or (output / "samples.jsonl").exists():
        raise SystemExit("Use a fresh evidence directory")
    report = {
        "kind": "actual production two-CLI TLS loopback peers, paired browser contexts, synthetic isolated folders",
        "measurement": "SMOKE ONLY" if args.smoke else "R12 CONDITIONAL HIGH-HISTORY BOUNDED-OBSERVER ENDURANCE",
        "status": "RUNNING",
        "binarySHA256": sha(binary),
        "harnessSHA256": sha(pathlib.Path(__file__)),
        "supportHarnessSHA256": sha(pathlib.Path(__file__).with_name("sustained_browser_bounded_observer.py")),
        "durationRequestedSeconds": duration,
        "prefillRequested": prefill_count,
        "ordinaryCompletedReceiptCap": RECEIPT_CAP,
        "cdpNetworkObserver": {"maxPostDataSize": 2048, "maxTotalBufferSize": 2*1024*1024,
                               "maxResourceBufferSize": 256*1024},
        "comparisonScope": "Exact R12 conditional compact-state response product, same R11 cadence, 224 real prefill/held, original input and 55min event spacing, strict same1000MiB guard and same bounded CDP response observer. Both R10 and R11 original guard rejections preserved. Not a direct cause-isolation control or physical-device claim.",
        "referenceR10FailureSeconds": 1372.391, "referenceR11FailureSeconds": 2554.499, "matchedMilestones": [],
        "plannedBrowserBatches": len(slots),
        "checks": [], "prefill": [], "browserBatches": [], "samples": [], "axeAudits": [], "screenshots": [],
        "limits": [
            "Synthetic data only; Linux cloud TCP loopback, no physical device/network/battery/native UI claims.",
            "Prefill uses the real authenticated local API and explicit synthetic approvals, not the browser clicks; sustained batches use full rendered Send/Review/Accept.",
            "Direct API instrumentation is counted separately from CDP-observed natural browser requests. No complete-state polling, seeded receipt metadata, altered app timers or forced garbage collection.",
            "Sampled summed RSS double-counts shared mappings, not continuous peak nor a leak proof. CPU sum deltas can undercount exited children.",
            "Automated axe is not accessibility certification; direct path SHA-256/length and exact filename verification are independent."
        ],
    }
    t0 = time.monotonic()
    started = None
    stations = {}
    pages = {}
    wires = {}
    local = {}
    expected = {"desktop": {}, "mobile": {}}
    errors = []
    phase = ["setup"]
    last_sample = -1e6
    held_id = None
    held_job = None
    peer_ids = {}
    actors = ("desktop", "mobile")
    prior_route_idx = {x: 0 for x in actors}
    measurement_route_idx = {}

    def ok(name, condition=True, detail=None):
        r = {"name": name, "pass": bool(condition)}
        if detail is not None:
            r["detail"] = detail
        report["checks"].append(r)
        print("PASS" if condition else "FAIL", name, flush=True)
        if not condition:
            raise AssertionError(name)

    def snapshot():
        report["wallSeconds"] = round(time.monotonic() - t0, 3)
        report["measurementSeconds"] = 0 if started is None else round(time.monotonic() - started, 3)
        report["wire"] = {n: w.summary() for n, w in wires.items()}
        report["compactResponseStatus"] = {}
        for n,w in wires.items():
            rows = w.routes.get("/api/state:compact", [])
            measured = rows[measurement_route_idx.get(n,len(rows)):]
            report["compactResponseStatus"][n] = {
                "allStatuses": dict(collections.Counter(str(x["status"]) for x in rows)),
                "measuredStatuses": dict(collections.Counter(str(x["status"]) for x in measured)),
                "measured204Bytes": sum(x["decodedBodyBytes"] for x in measured if x["status"] == 204),
                "measuredFull200": sum(x["status"] == 200 and not x["receiptsUnchanged"] for x in measured),
                "measuredPartial200": sum(x["status"] == 200 and x["receiptsUnchanged"] for x in measured),
                "measuredPartialBytes": sum(x["decodedBodyBytes"] for x in measured if x["receiptsUnchanged"]),
                "measuredFullBytes": sum(x["decodedBodyBytes"] for x in measured if x["status"] == 200 and not x["receiptsUnchanged"]),
                "measuredTotalDecodedBytes": sum(x["decodedBodyBytes"] for x in measured),
            }

        report["separateLocalAPICalls"] = {n: dict(l.calls) for n, l in local.items()}
        report["runtimeErrors"] = errors
        atomic_json(output / "report.json", report)

    def sample(force=False):
        nonlocal last_sample
        now = time.monotonic()
        elapsed = now - started if started is not None else -1
        due = [t for t in (502.451, 1372.391, 1650, 2554.499, 2700) if not args.smoke and elapsed >= t
               and not any(m["targetSeconds"] == t for m in report["matchedMilestones"])]
        if not force and not due and now - last_sample < 30:
            return
        p = process_sample(stations)
        views = {n: w.memory(collect=False) for n, w in wires.items()}
        intervals = {}
        for n, w in wires.items():
            route = w.routes.get("/api/state:compact", [])
            new = route[prior_route_idx[n]:]
            prior_route_idx[n] = len(route)
            intervals[n] = {
                "durationMs": stats([x["ms"] for x in new]),
                "bodyBytes": stats([x["decodedBodyBytes"] for x in new]),
                "responseStatuses": dict(collections.Counter(str(x["status"]) for x in new)),
                "partial200Count": sum(x["status"]==200 and x["receiptsUnchanged"] for x in new),
            }
        row = {"tSeconds": round(now - (started or t0), 3), "phase": phase[0],
               "measurement": started is not None, "process": p, "views": views,
               "intervalCompactObservations": intervals}
        report["samples"].append(row)
        last_sample = now
        for target in due:
            report["matchedMilestones"].append({"targetSeconds":target,"observedSeconds":row["tSeconds"],
                "sampleIndex":len(report["samples"])-1,"completedBrowserBatches":len(report["browserBatches"])})
        snapshot()
        for target in due:
            atomic_json(output / ("milestone-" + str(round(target)) + ".json"), report)
            print("R12 ENDURANCE MILESTONE",target,"actual",row["tSeconds"],flush=True)
        with (output / "samples.jsonl").open("a", encoding="utf-8") as stream:
            stream.write(json.dumps(row, separators=(",", ":")) + "\n")
            stream.flush()
        assert p["availableSystemBytes"] >= 256 * (1 << 20), "Resource guard: <256 MiB free"
        assert p["chromium"]["rssSumBytes"] <= args.browser_rss_cap_mib * (1 << 20), "Chromium sampled summed RSS cap"
        assert all(v["rssBytes"] <= 256 * (1 << 20) for v in p["peers"].values()), "CLI sampled RSS cap"
        assert all(v["visibleDOM"]["overflow"] <= 1 for v in views.values()), "Document horizontal overflow"
        assert not errors and all(not w.external and not w.http_errors and not w.failures for w in wires.values()), "Unexpected runtime/network result"
        assert all(x["status"] in (200,204) and (x["status"] != 204 or x["decodedBodyBytes"] == 0)
                   for w in wires.values() for x in w.routes.get("/api/state:compact", [])), "Unexpected compact response status/body"

    def wait_until(fn, label, timeout=60):
        end = time.monotonic() + timeout
        while time.monotonic() < end:
            result = fn()
            if result:
                return result
            sample()
            pages["desktop"].wait_for_timeout(250)
        raise AssertionError("Timed out: " + label)

    def verify_files():
        for n in actors:
            root = stations[n].inbox
            actual = {p.name for p in root.iterdir()}
            assert actual == set(expected[n]), "Unexpected filename, duplicate copy or missing published file"
            for name, fact in expected[n].items():
                p = root / name
                assert p.is_file() and p.stat().st_size == fact["size"] and sha(p) == fact["sha256"], "Exact earlier published bytes diverged"
        assert not (stations["mobile"].inbox / HELD_NAME).exists(), "Held unapproved bytes published"

    def held_state():
        s = local["mobile"].get_state()
        h = one(s["offers"], lambda o: o["id"] == held_id, "Held receipt was evicted or duplicated")
        assert h["status"] == "pending" and has_path(h, HELD_NAME), "Held approval changed"
        assert not (stations["mobile"].inbox / HELD_NAME).exists(), "Held file published without approval"
        return s

    def prefill_submit(name, data):
        stage = local["desktop"].stage(name, data)
        tx = local["desktop"].post("send", {"peerId": peer_ids["mobile"], "files": [stage]})
        assert tx["id"], "Real ordinary job not admitted"
        return tx["id"]

    def prefill():
        nonlocal held_id, held_job
        prefill_start = time.monotonic()
        phase[0] = "prefill"
        held_data = b"Synthetic pending fixture. Intentionally never approved.\n"
        report["held"] = {"path": HELD_NAME, **path_fact(held_data)}
        held_job = prefill_submit(HELD_NAME, held_data)
        held = wait_until(lambda: next((x for x in local["mobile"].get_state()["offers"]
                  if has_path(x, HELD_NAME) and x["status"] == "pending"), None), "held pending receipt")
        held_id = held["id"]
        ok("Separate pending transfer admitted, intentionally never approved", not (stations["mobile"].inbox / HELD_NAME).exists())
        # A held sender takes one of two per-peer live-send slots. Queue
        # modest waves; approve each test item when it actually arrives,
        # rather than incorrectly waiting for all queued offers simultaneously.
        for base in range(0, prefill_count, 4):
            wave = {}
            approved = set()
            for i in range(base, min(base + 4, prefill_count)):
                name = f"pre-{i:04d}.txt"
                data = ("OfflineBridge independent real history sample " + str(i) + "\n" + ("x" * (i % 113))).encode()
                tx = prefill_submit(name, data)
                wave[name] = (tx, path_fact(data))
            def drain():
                receiver = held_state()
                for name, (tx, fact) in wave.items():
                    if name in approved:
                        continue
                    rows = [o for o in receiver["offers"] if has_path(o, name)]
                    if not rows:
                        continue  # Not yet dispatched from bounded sender queue.
                    assert len(rows) == 1 and rows[0]["status"] == "pending", "Unexpected duplicate or previously approved prefill offer"
                    o = rows[0]
                    assert o["files"][0]["sha256"] == fact["sha256"] and o["files"][0]["size"] == fact["size"], "Prefill wire manifest changed"
                    assert not (stations["mobile"].inbox / name).exists(), "Prefill published before test approval"
                    local["mobile"].post("accept", {"id": o["id"]})
                    approved.add(name)
                if len(approved) != len(wave):
                    return False
                sender = local["desktop"].get_state()
                jobs = {r["id"]: r for r in sender["transfers"]}
                rx = local["mobile"].get_state()["offers"]
                return all(jobs.get(tx, {}).get("status") == "completed" and
                           any(has_path(o, name) and o["status"] == "completed" for o in rx)
                           for name, (tx, _) in wave.items())
            wait_until(drain, "prefill explicit approvals and completion", timeout=50)
            for name, (_, fact) in wave.items():
                expected["mobile"][name] = fact
            verify_files()
            for name, (_, fact) in wave.items():
                report["prefill"].append({"path": name, **fact, "approved": True, "verified": True})
            if len(report["prefill"]) % 16 == 0 or len(report["prefill"]) == prefill_count:
                print("PREFILL verified", len(report["prefill"]), "/", prefill_count, flush=True)
                sample(force=True)
        receiver = held_state()
        complete = [o for o in receiver["offers"] if o["status"] == "completed"]
        sender = local["desktop"].get_state()
        outgoing_complete = [t for t in sender["transfers"] if t["status"] == "completed"]
        report["prefillRetention"] = {
            "verifiedFilesOnDisk": len(expected["mobile"]),
            "retainedReceiverCompletedReceipts": len(complete),
            "retainedSenderCompletedJobs": len(outgoing_complete),
            "pendingHeld": True,
            "oldestReceiptPruned": not any(has_path(o, "pre-0000.txt") for o in complete),
        }
        ok("All actual prefilled transfers completed and every exact file remains", len(outgoing_complete) == prefill_count and len(expected["mobile"]) == prefill_count)
        if not args.smoke:
            ok("Ordinary receiver pruned old completed receipt metadata at cap without removing original bytes or pending approval",
               0 < len(complete) <= RECEIPT_CAP and len(complete) < prefill_count and report["prefillRetention"]["oldestReceiptPruned"],
               report["prefillRetention"])
        verify_files()
        report["prefillElapsedSeconds"] = round(time.monotonic() - prefill_start, 3)
        snapshot()

    def settle_activity():
        for n in actors:
            p = pages[n]
            close(p)
            nav(p, "Activity")
            button(p, "All").click()
            p.get_by_role("searchbox", name="Find a transfer").fill("")

    def screenshot(n, name):
        # Only synthetic fixture views, never invitation or launch credentials.
        pages[n].screenshot(path=str(output / name), full_page=False, animations="disabled")
        report["screenshots"].append(name)

    def audit(n, label):
        p = pages[n]
        if not p.evaluate("!!window.axe"):
            p.evaluate(axe_code)
        result = p.evaluate("""async()=> {const a=await axe.run(document,{runOnly:{type:'tag',
          values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}});return {
            passes:a.passes.length,violations:a.violations.map(v=>({id:v.id,impact:v.impact,targets:v.nodes.map(x=>x.target)}))};}""")
        report["axeAudits"].append({"phase": label, "view": n, **result})
        ok(f"{label} {n}: no automated WCAG A/AA violations", not result["violations"])

    def find_transfer(n, name, count=1):
        p = pages[n]
        nav(p, "Activity")
        button(p, "All").click()
        q = p.get_by_role("searchbox", name="Find a transfer")
        q.fill(name)
        expect(p.locator(".log-row")).to_have_count(count, timeout=15000)
        return q

    def show_detail(n, name, fact):
        p = pages[n]
        q = find_transfer(n, name)
        p.get_by_role("button", name=re.compile(r"^View details for ")).first.click()
        p.get_by_role("heading", name="Transfer details", exact=True).wait_for()
        search = p.get_by_role("searchbox", name="Find a file")
        if search.count():
            search.fill(name)
        row = p.locator(".manifest-file").filter(has=p.get_by_text(name, exact=True))
        expect(row).to_have_count(1, timeout=10000)
        if row.get_attribute("open") is None:
            row.locator("summary").click()
        expect(row.locator(".hash")).to_have_text(fact["sha256"])
        close(p)
        expect(p.locator("dialog")).not_to_be_visible()
        q.fill("")

    def review_selector(p, rid):
        assert re.fullmatch(r"[A-Za-z0-9_-]{20,80}", rid), "Unsafe unexpected receipt ID"
        return p.locator(f'[data-action="review-offer"][data-id="{rid}"]')

    def visit(label, audits=False):
        phase[0] = "navigation"
        # Hold remains visible; review the file hash but never accept this
        # specific pending fixture. Other test offers below are accepted.
        m = pages["mobile"]
        close(m); nav(m, "Transfer desk")
        review_selector(m, held_id).click()
        m.get_by_role("heading", name="Review incoming files", exact=True).wait_for()
        entry = m.locator(".manifest-file").filter(has=m.get_by_text(HELD_NAME, exact=True))
        expect(entry).to_have_count(1)
        if entry.get_attribute("open") is None: entry.locator("summary").click()
        expect(entry.locator(".hash")).to_have_text(report["held"]["sha256"])
        if audits: audit("mobile", label + " pending review")
        close(m)
        held_state()
        # Newest prefill record should remain on both stations even after
        # old receiver metadata was compacted. Inspect real retained detail.
        retained = f"pre-{prefill_count-1:04d}.txt"
        fact = expected["mobile"][retained]
        for n in actors:
            p = pages[n]
            close(p); nav(p, "Folder links")
            p.get_by_role("heading", name="Folder links", exact=True).wait_for()
            show_detail(n, retained, fact)
        old = "pre-0000.txt"
        find_transfer("desktop", old)
        if not args.smoke:
            find_transfer("mobile", old, count=0)
        verify_files()
        settle_activity()
        if audits:
            for n in actors:
                audit(n, label + " high-history activity")
                if label in ("start","end"):
                    screenshot(n, f"{label}-{n}-history.png")
        phase[0] = "idle"

    def browser_batch(num, src, dst, tmp):
        phase[0] = "browser-batch-" + str(num)
        sender, receiver = pages[src], pages[dst]
        root = tmp / ("browser-input-" + str(num))
        root.mkdir(mode=0o700)
        paths, facts = [], {}
        for i in range(12):
            name = f"vis-{num:02d}-{i:02d}.txt" if i < 11 else f"zz-hidden-{num:02d}.txt"
            data = ("Real browser batch " + str(num) + ", member " + str(i) + "\n").encode() + bytes([i]) * (128 + i)
            p = root / name
            p.write_bytes(data)
            paths.append(p)
            facts[name] = path_fact(data)
        first, hidden = paths[0].name, paths[-1].name
        for p in pages.values():
            close(p); nav(p, "Transfer desk")
        sender.locator("#file-input").set_input_files([str(p) for p in paths])
        expect(button(sender, "Send offer")).to_be_enabled(timeout=30000)
        button(sender, "Send offer").click()
        def offer():
            rows = [o for o in local[dst].get_state()["offers"] if has_path(o, first)]
            if rows:
                assert len(rows) == 1 and rows[0]["status"] == "pending", "Duplicate or unexpected browser receipt"
                return rows[0]
        rec = wait_until(offer, "real browser pending receipt")
        assert rec["fileCount"] == len(paths) and rec["manifestTruncated"] and not has_path(rec, hidden), "No complete hidden-manifest boundary"
        ok(f"browser batch {num}: actual pending compact receipt excludes hidden member; no premature publication",
           all(not (stations[dst].inbox / p.name).exists() for p in paths) and rec["id"] != held_id)
        review_selector(receiver, rec["id"]).click()
        receiver.get_by_role("heading", name="Review incoming files", exact=True).wait_for()
        receiver.get_by_role("searchbox", name="Find a file").fill(hidden)
        hidden_row = receiver.locator(".manifest-file").filter(has=receiver.get_by_text(hidden, exact=True))
        expect(hidden_row).to_have_count(1)
        hidden_row.locator("summary").click()
        expect(hidden_row.locator(".hash")).to_have_text(facts[hidden]["sha256"])
        if num in (1, len(slots)):
            audit(dst, f"browser batch {num} selected incoming review")
            screenshot(dst, f"batch-{num:02d}-{dst}-review.png")
        accept_start = time.monotonic()
        button(receiver, "Accept files").click()
        expect(receiver.locator("dialog")).not_to_be_visible()
        def completed():
            s, r = local[src].get_state(), local[dst].get_state()
            return any(has_path(j, first) and j["status"]=="completed" for j in s["transfers"]) and any(
                o["id"] == rec["id"] and o["status"] == "completed" for o in r["offers"])
        wait_until(completed, "browser sender and receiver completion", timeout=80)
        expected[dst].update(facts)
        verify_files(); held_state()
        accept_to_verified = time.monotonic() - accept_start
        for n in (src, dst):
            show_detail(n, hidden, facts[hidden])
        ok(f"browser batch {num}: both real history searches expose hidden exact SHA; every prior published path and held approval intact")
        report["browserBatches"].append({
            "number": num, "from": src, "to": dst, "files": len(paths),
            "bytes": sum(x["size"] for x in facts.values()), "verified": facts,
            "acceptedToVerifiedSeconds": round(accept_to_verified, 3),
            "acceptedToBothDetailChecksSeconds": round(time.monotonic()-accept_start, 3),
        })
        settle_activity()
        phase[0] = "idle"
        sample(force=True)

    def summarize():
        ordinary = [x for x in report["samples"] if x["measurement"]]
        if not ordinary:
            return
        rep = {"samples": len(ordinary), "sampleSpanSeconds": round(ordinary[-1]["tSeconds"]-ordinary[0]["tSeconds"], 3)}
        rep["browserRSSBytes"] = stats([x["process"]["chromium"]["rssSumBytes"] for x in ordinary])
        rep["rendererRSSBytes"] = stats([x["process"]["chromium"]["rendererRSSSumBytes"] for x in ordinary])
        rep["peers"] = {n: stats([x["process"]["peers"][n]["rssBytes"] for x in ordinary]) for n in actors}
        by = {}
        for n in actors:
            v = [x["views"][n] for x in ordinary]
            by[n] = {k: stats([e.get("heap",{}).get(k) for e in v if isinstance(e.get("heap",{}).get(k), (int,float))])
                     for k in ("usedSize", "totalSize")}
            by[n]["DOMNodes"] = stats([e["dom"]["nodes"] for e in v if "dom" in e])
            by[n]["JSEventListeners"] = stats([e["dom"]["jsEventListeners"] for e in v if "dom" in e])
            by[n]["startEndJSUsedBytes"] = [v[0].get("heap",{}).get("usedSize"), v[-1].get("heap",{}).get("usedSize")]
        rep["views"] = by
        rep["naturalCompactDuringMeasurement"] = {}
        for n,w in wires.items():
            rows=w.routes.get("/api/state:compact",[])[measurement_route_idx.get(n,0):]
            rep["naturalCompactDuringMeasurement"][n]={
                "requests":len(rows),
                "durationMilliseconds":stats([r["ms"] for r in rows]),
                "decodedBodyBytes":stats([r["decodedBodyBytes"] for r in rows]),
                "totalDecodedBodyBytes":sum(r["decodedBodyBytes"] for r in rows),
            }
        if rep["sampleSpanSeconds"] > 0:
            first, last = ordinary[0]["process"], ordinary[-1]["process"]
            def cpu(curr, old): return round(max(0,curr-old)/rep["sampleSpanSeconds"],5)
            rep["averageApproxBrowserCPUCores"] = cpu(last["chromium"]["cpuSumSeconds"], first["chromium"]["cpuSumSeconds"])
            rep["averageApproxPeerCPUCores"] = {n:cpu(last["peers"][n]["cpuSeconds"],first["peers"][n]["cpuSeconds"]) for n in actors}
        rep["firstAndLastBrowserRSSBytes"] = [ordinary[0]["process"]["chromium"]["rssSumBytes"], ordinary[-1]["process"]["chromium"]["rssSumBytes"]]
        report["resourceTrends"] = rep

    try:
        with tempfile.TemporaryDirectory(prefix="offlinebridge-history-qa-") as directory, sync_playwright() as pw, contextlib.ExitStack() as stack:
            tmp = pathlib.Path(directory)
            for n in actors:
                st = Station(binary, tmp / n, "History test " + n)
                st.launch()
                stations[n] = st
                stack.callback(st.stop)
            chrome_instance = pw.chromium.launch(
                executable_path=str(chrome), headless=True,
                args=["--no-sandbox","--disable-dev-shm-usage","--disable-background-networking","--disable-gpu","--renderer-process-limit=2"],
            )
            stack.callback(chrome_instance.close)
            for n in actors:
                ctx = chrome_instance.new_context(
                    viewport={"width":1440,"height":900} if n=="desktop" else {"width":393,"height":852},
                    is_mobile=n=="mobile", has_touch=n=="mobile", device_scale_factor=1,
                    reduced_motion="reduce",color_scheme="light" if n=="desktop" else "dark",
                )
                p = ctx.new_page(); p.set_default_timeout(18000)
                pages[n] = p
                u = urllib.parse.urlsplit(stations[n].ready["url"])
                origin = f"{u.scheme}://{u.netloc}"
                wires[n] = ReceiptWire(n,p,ctx,origin,phase,errors)
                stations[n].open(p)
                local[n] = Local(p,origin)
            a, b = pages["desktop"], pages["mobile"]
            join(a, fresh_invite(b))
            button(b,"Review request").click()
            b.locator("#confirm-fingerprint").check()
            button(b,"Trust device").tap()
            a.get_by_text("Pairing complete. This device is now trusted.", exact=True).wait_for(timeout=25000)
            close(a)
            for n in actors:
                state = local[n].get_state()
                peer_ids[n] = state["self"]["id"]
            ok("Real production launcher hash and two local peers paired with explicit fingerprint approvals")
            prefill()
            visit("start", audits=True)
            started = time.monotonic()
            phase[0] = "idle"
            for n,w in wires.items():
                measurement_route_idx[n]=prior_route_idx[n]=w.count("/api/state:compact")
            sample(force=True)
            end = started + duration
            next_i = 0
            visits = 0
            next_visit = started + (18 if args.smoke else 83)
            while time.monotonic() < end:
                now = time.monotonic()
                if next_i < len(slots) and now >= started+slots[next_i]:
                    src,dst = ("desktop","mobile") if next_i % 2 == 0 else ("mobile","desktop")
                    browser_batch(next_i+1,src,dst,tmp)
                    next_i += 1
                elif now >= next_visit:
                    visits += 1
                    visit("midpoint" if visits == 15 else f"history revisit {visits}", audits=visits==15)
                    next_visit = time.monotonic() + (12 if args.smoke else 87)
                else:
                    pages["desktop"].wait_for_timeout(max(1,min(1000,int((end-now)*1000))))
                    sample()
            ok("Completed all planned full rendered browser transfer/review/accept batches", next_i == len(slots))
            ok("Natural high-history measurement completed requested wall duration", time.monotonic()-started >= duration)
            phase[0] = "final"
            visit("end", audits=True)
            verify_files()
            held_state()
            for n in actors:
                state = local[n].get_state()
                count = sum(x["status"] == "completed" for x in state["offers"])
                report.setdefault("finalRetention",{})[n] = {
                    "ordinaryCompletedIncomingReceipts": count,
                    "completedOutgoingJobs": sum(x["status"] == "completed" for x in state["transfers"]),
                    "exactPublishedFiles":len(expected[n]),
                }
                accepted_batches = sum(b["from"]==n for b in report["browserBatches"])
                expected_completed = accepted_batches + (prefill_count if n=="desktop" else 0)
                expected_pending = 1 if n=="desktop" else 0
                ok(f"{n}: exact outgoing job count with no duplicate/extra admission; bounded incoming receipts",
                   count <= RECEIPT_CAP and len(state["transfers"]) == expected_completed + expected_pending
                   and sum(x["status"] == "completed" for x in state["transfers"]) == expected_completed
                   and sum(x["status"] == "pending" for x in state["offers"]) == (1 if n=="mobile" else 0))
            # Ensure the unapproved sender remains the same uncompleted job.
            hs = one(local["desktop"].get_state()["transfers"], lambda j:j["id"]==held_job, "Held sender missing or duplicated")
            ok("Held original sender and receiver still pending review and exactly zero held file publication",
               hs["status"]=="waiting" and not (stations["mobile"].inbox/HELD_NAME).exists())
            sample(force=True)
            for n,w in wires.items():
                measured_polls=sum(count for (ph,route),count in w.phase_counts.items()
                                   if route=="/api/state:compact" and ph not in ("setup","prefill"))
                ok(f"{n}: real compact polling remained active; never requested full/unknown state",
                   measured_polls>=max(3,duration//12) and w.count("/api/state:full-or-unknown")==0,
                   {"compact":measured_polls,"fullOrUnknown":w.count("/api/state:full-or-unknown")})
                ok(f"{n}: real renderer heap and DOM counters sampled throughout",
                   all("heap" in x["views"][n] and "dom" in x["views"][n]
                       for x in report["samples"] if x["measurement"]))
            ok("No runtime errors, unexpected HTTP or network failures, external requests or axe violations",
               not errors and all(not w.external and not w.http_errors and not w.failures for w in wires.values())
               and all(not e["violations"] for e in report["axeAudits"]))
            for n,w in wires.items():
                measured = w.routes.get("/api/state:compact",[])[measurement_route_idx.get(n,0):]
                statuses = collections.Counter(x["status"] for x in measured)
                full = sum(x["status"]==200 and not x["receiptsUnchanged"] for x in measured)
                partial = sum(x["status"]==200 and x["receiptsUnchanged"] for x in measured)
                ok(f"{n}: real complete compact and exact acknowledged-receipt responses occurred",
                   full>0 and partial+statuses[204]>0,
                   {"fullCompact200":full,"partial200":partial,"notModified204":statuses[204]})
            report["status"]="PASS"
            report["verifiedPublishedFiles"]={n:len(expected[n]) for n in actors}
            report["realHistoryRevisits"]=visits
            summarize()
            snapshot()
    except BaseException as err:
        report["status"]="CANCELLED" if isinstance(err,KeyboardInterrupt) else "FAIL"
        report["error"]={"type":type(err).__name__,"message":safe_error(err),
                         "trace":[{"file":pathlib.Path(x.filename).name,"line":x.lineno,"function":x.name}
                                  for x in traceback.extract_tb(err.__traceback__)]}
        print(report["status"],report["error"],flush=True)
        with contextlib.suppress(Exception):
            summarize()
    finally:
        snapshot()
    return 0 if report["status"]=="PASS" else 1


if __name__=="__main__":
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--peer",required=True);ap.add_argument("--chrome",required=True)
    ap.add_argument("--axe",required=True);ap.add_argument("--output",required=True)
    ap.add_argument("--expected-sha",required=True)
    ap.add_argument("--duration-seconds",type=int,default=3300)
    ap.add_argument("--prefill",type=int,default=224)
    ap.add_argument("--browser-rss-cap-mib",type=int,default=1000)
    ap.add_argument("--smoke",action="store_true")
    signal.signal(signal.SIGTERM,lambda *_: (_ for _ in ()).throw(KeyboardInterrupt("history endurance interrupted")))
    raise SystemExit(main(ap.parse_args()))
