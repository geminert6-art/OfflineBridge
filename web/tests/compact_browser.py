#!/usr/bin/env python3
"""Large actual manifests, compact polling and lazy complete-file review."""

import argparse
import contextlib
import json
import pathlib
import re
import tempfile
import time

from playwright.sync_api import sync_playwright, expect
from live_browser import button, close, nav
from resilience_browser import Station, fresh_invite, join, sha, wait


def action(page, name, **data):
    result = page.evaluate(
        """async ([name,data])=>{
          const r=await fetch('/api/action',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action:name,...data})});
          const result=await r.json();return {ok:r.ok,result};}""",
        [name, data],
    )
    if not result["ok"] or result["result"].get("error"):
        raise RuntimeError(name + ": " + repr(result["result"]))
    return result["result"]


def state(page, compact=True):
    return page.evaluate(
        """async compact=>{
          const text=await (await fetch('/api/state'+(compact?'?view=compact':''),{cache:'no-store'})).text();
          return {bytes:new TextEncoder().encode(text).length,state:JSON.parse(text)};
        }""",
        compact,
    )


def stage_512(page, hidden):
    # This uses the actual local staging endpoint, not injected service state.
    # Input is generated in-memory exclusively for these disposable test peers.
    return page.evaluate(
        """async name=>{
           const ids=[];
           for(let i=0;i<512;i++){
             const filename=i===511?name:'chapter-'+String(i).padStart(3,'0')+'.txt';
             const body=i===511?new Uint8Array(3*1024*1024).fill(91):new TextEncoder().encode('row '+i);
             const q=new URLSearchParams({name:filename,size:String(body.length),group:'large-manifest-test'});
             const r=await fetch('/api/stage?'+q,{method:'POST',headers:{'Content-Type':'application/octet-stream'},body});
             const file=await r.json();if(!r.ok||!file.id)throw Error('staging failed '+JSON.stringify(file));
             ids.push(file.id);
           }
           return ids;
        }""",
        hidden,
    )


def main(args):
    output = pathlib.Path(args.output)
    output.mkdir(parents=True, exist_ok=True)
    binary = pathlib.Path(args.peer).resolve()
    facts = {"launcherSHA256": sha(binary)}
    checks = []
    errors = []
    outside = []
    status = "FAIL"
    start = time.monotonic()

    def ok(label, result=True):
        assert result, label
        checks.append(label)
        print("PASS", label, flush=True)

    try:
        with (
            tempfile.TemporaryDirectory(prefix="ob-compact-ui-") as tmp,
            sync_playwright() as pw,
            contextlib.ExitStack() as stack,
        ):
            tmp = pathlib.Path(tmp)
            a, b = (
                Station(binary, tmp / "a", "Cedar"),
                Station(binary, tmp / "b", "Maple"),
            )
            for st in [a, b]:
                st.launch()
                stack.callback(st.stop)
            browser = stack.enter_context(
                contextlib.closing(
                    pw.chromium.launch(
                        executable_path=str(pathlib.Path(args.chrome).resolve()),
                        headless=True,
                        args=["--no-sandbox", "--disable-dev-shm-usage"],
                    )
                )
            )
            pages = []
            polls = []
            details = []
            searches = []
            for st in [a, b]:
                p = browser.new_context(
                    viewport={"width": 393, "height": 852}, reduced_motion="reduce"
                ).new_page()
                p.set_default_timeout(30000)
                p.on("pageerror", lambda e: errors.append(str(e)))
                p.on(
                    "request",
                    lambda r: outside.append(r.url.split("?")[0])
                    if not r.url.startswith(("http://127.0.0.1:", "blob:", "data:"))
                    else None,
                )

                def note_request(r):
                    if "/api/state" in r.url:
                        polls.append(r.url.rsplit("/", 1)[1])
                    if r.url.endswith("/api/action"):
                        d = r.post_data_json or {}
                        if d.get("action") == "transferDetails":
                            details.append([d.get("id"), d.get("direction")])
                        if d.get("action") == "activitySearch":
                            searches.append(d.get("query"))

                p.on("request", note_request)
                st.open(p)
                pages.append(p)
            pa, pb = pages
            ok(
                "Browser starts and polls compact state",
                polls and all(x == "state?view=compact" for x in polls),
            )
            join(pa, fresh_invite(pb))
            button(pb, "Review request").click()
            pb.locator("#confirm-fingerprint").check()
            button(pb, "Trust device").click()
            pa.get_by_text(
                "Pairing complete. This device is now trusted.", exact=True
            ).wait_for()
            close(pa)
            hidden = "zz-after-preview-only.dat"
            ids = stage_512(pa, hidden)
            assert len(ids) == 512
            peer = state(pa)["state"]["peers"][0]["id"]
            # Two terminal receipts with the full 512-file manifest, then a
            # third pending real offer reusing the still-authorized stages.
            for _ in range(2):
                send = action(pa, "send", peerId=peer, files=ids)
                jid = send["id"]
                wait(
                    lambda: any(
                        t["id"] == jid and t["status"] == "waiting"
                        for t in state(pa)["state"]["transfers"]
                    ),
                    "remote pending offer",
                    timeout=50,
                )
                action(pa, "cancel", id=jid)
                wait(
                    lambda: any(
                        t["id"] == jid and t["status"] == "cancelled"
                        for t in state(pa)["state"]["transfers"]
                    ),
                    "terminal history",
                )
            action(pa, "settings", sendLimitKiB=512)
            send = action(pa, "send", peerId=peer, files=ids)
            jid = send["id"]
            pending = wait(
                lambda: next(
                    (
                        o
                        for o in state(pb)["state"]["offers"]
                        if o["status"] == "pending"
                    ),
                    None,
                ),
                "large incoming offer",
                timeout=50,
            )
            oid = pending["id"]
            full = state(pa, False)
            compact = state(pa, True)
            tx = next(x for x in compact["state"]["transfers"] if x["id"] == jid)
            ok(
                "512-file full transfer remains exactly two samples in compact state",
                tx["fileCount"] == 512
                and len(tx["files"]) == 2
                and tx["manifestTruncated"]
                and all(hidden != f["path"] for f in tx["files"]),
            )
            ok(
                "Multiple terminal histories are retained without duplicate history array",
                len(compact["state"]["transfers"]) == 3
                and len(full["state"]["history"]) == 2
                and not compact["state"]["history"],
            )
            facts["senderStateBytes"] = {
                "compact": compact["bytes"],
                "full": full["bytes"],
                "ratio": round(compact["bytes"] / full["bytes"], 3),
            }
            facts["senderTransferManifestBytes"] = {
                "compact": len(json.dumps(compact["state"]["transfers"])),
                "full": len(
                    json.dumps(full["state"]["transfers"] + full["state"]["history"])
                ),
            }
            ok(
                "Actual compact response is substantially smaller despite retaining staged selections",
                compact["bytes"] * 1.5 < full["bytes"],
            )
            ok(
                "Aggregate total includes hidden file bytes before acceptance",
                pending["totalBytes"] == sum(f["size"] for f in send["files"])
                and pending["doneBytes"] == 0
                and not list(b.inbox.rglob("*")),
            )
            ok(
                "Compact state contains eight staged samples and full aggregate size under twenty KiB",
                compact["state"]["stagedCount"] == 512
                and len(compact["state"]["staged"]) == 8
                and compact["state"]["stagedTruncated"]
                and compact["state"]["stagedBytes"] == pending["totalBytes"]
                and compact["bytes"] < 20 * 1024
                and "chapter-000.txt"
                not in [f["path"] for f in compact["state"]["staged"]],
            )
            nav(pa, "Activity")
            button(pa, "Refresh").click()
            pa.get_by_text("512 files", exact=True).first.wait_for()
            button(pa, "Preferences").click()
            pa.get_by_text(re.compile("^Temporary copies")).click()
            expect(
                pa.get_by_text("512 private local copies", exact=False)
            ).to_be_visible()
            button(pa, "Review temporary copies").click()
            pa.get_by_role("heading", name="Temporary copies").wait_for()
            page_rows = pa.locator("#stage-list .manifest-file")
            expect(page_rows).to_have_count(18)
            first = page_rows.first.locator(".manifest-name").inner_text()
            button(pa, "Next page").click()
            expect(page_rows).to_have_count(18)
            expect(page_rows.first.locator(".manifest-name")).not_to_have_text(first)
            button(pa, "Previous page").click()
            expect(page_rows.first.locator(".manifest-name")).to_have_text(first)
            ok(
                "Server-paged temporary copy inventory traverses different pages and returns to first"
            )
            pa.get_by_role("searchbox", name="Find a private copy").fill(
                "chapter-000.txt"
            )
            expect(page_rows).to_have_count(1)
            expect(page_rows.first.locator(".manifest-name")).to_have_text(
                "chapter-000.txt"
            )
            page_rows.first.locator("summary").click()
            button(pa, "Remove temporary copy of chapter-000.txt").click()
            expect(pa.locator("dialog .form-error")).to_contain_text(
                "referenced by a resumable transfer"
            )
            ok(
                "Hidden-stage search finds the unsampled private copy and cannot discard active-job staging",
                state(pa)["state"]["stagedCount"] == 512 and page_rows.count() == 1,
            )
            pa.screenshot(
                path=str(output / "live-staged-protected-copy.png"),
                animations="disabled",
            )
            close(pa)
            nav(pa, "Activity")
            box = pa.get_by_role("searchbox", name="Find a transfer")
            # Hidden path is absent from all summary samples. Only the
            # local full-manifest search can find these three activity rows.
            box.fill("zz-after")
            with pa.expect_response(
                lambda r: r.url.endswith("/api/action")
                and (r.request.post_data_json or {}).get("action") == "activitySearch"
                and (r.request.post_data_json or {}).get("query") == hidden
                and r.ok
            ):
                box.fill(hidden)
            expect(
                pa.get_by_text("Searching complete local manifests…", exact=True)
            ).not_to_be_visible()
            expect(pa.locator(".log-row")).to_have_count(3)
            ok(
                "Debounced hidden filename search finds all three receipts without downloading complete details",
                searches[-1] == hidden
                and len(details) == 0
                and pa.locator(".log-row").count() == 3,
            )
            box.fill("never-present-xyz")
            expect(pa.get_by_text("Nothing in this view", exact=True)).to_be_visible()
            box.fill("")
            nav(pb, "Transfer desk")
            button(pb, "Review").wait_for()
            # Fault-inject a truncated details response once. Review must fail
            # closed and the real receiving service must retain pending status.
            bad = [True]

            def partial(route):
                data = route.request.post_data_json or {}
                if data.get("action") == "transferDetails" and bad[0]:
                    bad[0] = False
                    route.fulfill(
                        status=200,
                        content_type="application/json",
                        body=json.dumps(pending),
                    )
                else:
                    route.continue_()

            pb.route("**/api/action", partial)
            button(pb, "Review").click()
            pb.get_by_role("heading", name="Couldn’t load complete files").wait_for()
            ok(
                "Truncated details response never exposes Accept; no payload was received",
                button(pb, "Accept files").count() == 0
                and next(o for o in state(pb)["state"]["offers"] if o["id"] == oid)[
                    "doneBytes"
                ]
                == 0
                and not list(b.inbox.rglob("*")),
            )
            button(pb, "Try again").click()
            pb.get_by_role("heading", name="Review incoming files").wait_for()
            expect(pb.locator(".manifest-count")).to_contain_text("512 files")
            expect(
                pb.get_by_text("512 files · 3 MiB", exact=False).first
            ).to_be_visible()
            search = pb.get_by_role("searchbox", name="Find a file")
            search.fill(hidden)
            expect(pb.locator(".manifest-count")).to_have_text("1 matching file of 512")
            pb.locator(".manifest-file summary").first.click()
            expect(pb.locator(".manifest-file .hash")).to_have_text(
                next(f["sha256"] for f in send["files"] if f["path"] == hidden)
            )
            pb.screenshot(
                path=str(output / "live-large-manifest-review.png"),
                animations="disabled",
            )
            ok(
                "Real full review exposes the formerly hidden 512th path, size and hash before approval",
                len(details) >= 2 and not list(b.inbox.rglob("*")),
            )
            button(pb, "Accept files").click()
            expect(pb.locator("dialog")).not_to_be_visible()
            nav(pb, "Activity")
            pb.get_by_role(
                "button", name="View details for 512 files", exact=True
            ).first.click()
            # The newest receipt opens. Search and expand hidden path; its
            # facts update in-place while hidden-path progress arrives.
            pb.get_by_role("heading", name="Transfer details", exact=True).wait_for()
            pb.get_by_role("searchbox", name="Find a file").fill(hidden)
            summary = pb.locator(".manifest-file summary").first
            summary.click()
            summary.focus()
            expect(pb.locator(".manifest-file")).to_have_attribute("open", "")
            seen = len(details)
            wait(
                lambda: next(
                    (
                        o
                        for o in state(pb)["state"]["offers"]
                        if o["id"] == oid and o["status"] == "completed"
                    ),
                    None,
                ),
                "512-file verified completion",
                timeout=180,
            )
            expect(pb.locator(".manifest-file")).to_have_attribute("open", "")
            expect(pb.locator(".manifest-file")).to_contain_text(
                "Verified and published", timeout=20000
            )
            expect(pb.locator(".manifest-file summary")).to_be_focused()
            ok(
                "Open complete detail refreshed hidden file progress while preserving filter, expansion and keyboard focus",
                len(details) > seen,
            )
            assert (b.inbox / hidden).read_bytes() == bytes([91]) * (3 * 1024 * 1024)
            ok(
                "All 512 received files published with correct hidden payload after explicit approval",
                len([f for f in b.inbox.rglob("*") if f.is_file()]) == 512,
            )
            facts["largePayloadSHA256"] = sha(b.inbox / hidden)
            close(pb)
            expect(pb.locator("dialog")).not_to_be_visible()
            details_after_close = len(details)
            polls_after_close = len(polls)
            pb.wait_for_timeout(3600)
            ok(
                "Closing details stops complete-manifest requests while compact polling continues",
                len(details) == details_after_close
                and len(polls) > polls_after_close
                and polls[-1] == "state?view=compact",
            )
            wait(
                lambda: any(
                    t["id"] == jid and t["status"] == "completed"
                    for t in state(pa)["state"]["transfers"]
                ),
                "sender finished",
            )
            nav(pa, "Activity")
            button(pa, "Refresh").click()
            pa.get_by_text("512 files", exact=True).first.wait_for()
            button(pa, "Preferences").click()
            pa.get_by_text(re.compile("^Temporary copies")).click()
            button(pa, "Review temporary copies").click()
            pa.get_by_role("searchbox", name="Find a private copy").fill(
                "chapter-000.txt"
            )
            expect(pa.locator("#stage-list .manifest-file")).to_have_count(1)
            pa.locator("#stage-list .manifest-file summary").click()
            button(pa, "Remove temporary copy of chapter-000.txt").click()
            wait(
                lambda: state(pa)["state"]["stagedCount"] == 511,
                "finished private copy removed",
            )
            expect(
                pa.get_by_text("0 matching private copies", exact=False)
            ).to_be_visible()
            ok(
                "Explicit finished-copy removal refreshes searched inventory and retains all published receiver bytes",
                (b.inbox / "chapter-000.txt").read_bytes() == b"row 0"
                and (b.inbox / hidden).exists(),
            )
            facts["hiddenSearchCalls"] = len(searches)
            facts["lazyDetailCalls"] = len(details)
            ok(
                "No JavaScript exceptions or external requests",
                not errors and not outside,
            )
            status = "PASS"
    finally:
        (output / "compact-results.json").write_text(
            json.dumps(
                {
                    "kind": "actual two-peer production loopback + Chromium, 512-file workload",
                    "status": status,
                    "seconds": round(time.monotonic() - start, 2),
                    "checks": checks,
                    "evidence": facts,
                    "errors": errors,
                    "external": outside,
                },
                indent=2,
            )
        )


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    for arg in ["peer", "chrome", "output"]:
        p.add_argument("--" + arg, required=True)
    main(p.parse_args())
