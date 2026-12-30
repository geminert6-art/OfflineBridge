#!/usr/bin/env python3
"""Production application protocol/UI round trip on two disposable Linux peers.

Real authenticated TLS, Go services, UI, filesystem and content integrity.
NOT a Windows-on-hardware / Android-on-phone network test. Never pass user data.
"""

import argparse
import contextlib
import hashlib
import json
import os
import pathlib
import random
import re
import subprocess
import tempfile
import time
from playwright.sync_api import sync_playwright, expect


def ok(name, condition=True):
    assert condition, name
    CHECKS.append(name)
    print("PASS", name, flush=True)


CHECKS = []


def same(path, data):
    p = pathlib.Path(path)
    return (
        p.is_file()
        and hashlib.sha256(p.read_bytes()).digest() == hashlib.sha256(data).digest()
    )


def wait_pred(fn, desc, timeout=35):
    t = time.monotonic()
    while time.monotonic() - t < timeout:
        if fn():
            return
        time.sleep(0.15)
    raise AssertionError("Timeout: " + desc)


@contextlib.contextmanager
def peer(binary, folder, name, production=False):
    folder.mkdir(parents=True, exist_ok=True, mode=0o700)
    argv = (
        [
            str(binary),
            "--state-dir",
            str(folder / "profile"),
            "--inbox",
            str(folder / "inbox"),
            "--name",
            name,
            "--listen",
            "127.0.0.1:0",
            "--disable-discovery",
            "--no-open",
            "--ready-json",
        ]
        if production
        else [str(binary), str(folder), name]
    )
    proc = subprocess.Popen(
        argv,
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    info = proc.stdout.readline()
    if not info:
        raise RuntimeError(proc.stderr.read(2500))
    try:
        ready = json.loads(info)
        ready["inbox"] = str(folder / "inbox")
        ready["_process"] = proc
        yield ready
    finally:
        proc.stdin.close()
        if production and proc.poll() is None:
            proc.terminate()
        try:
            proc.wait(timeout=12)
        except subprocess.TimeoutExpired:
            proc.terminate()
            proc.wait(timeout=6)
        proc.stdout.close()
        proc.stderr.close()


def button(page, label):
    return page.get_by_role("button", name=label, exact=True)


def nav(page, name):
    page.get_by_role("navigation", name="Workspace").get_by_role(
        "button", name=name, exact=True
    ).click()


def close(page):
    if page.locator("dialog").is_visible():
        page.keyboard.press("Escape")


def maybe_done(page):
    if button(page, "Done").count() and button(page, "Done").last.is_visible():
        button(page, "Done").last.click()
    else:
        close(page)


def screenshot(page, out, name):
    page.screenshot(path=str(out / name), full_page=False, animations="disabled")


def add_profile(p, path):
    nav(p, "Folder links")
    button(p, "New link").click()
    p.locator("#profile-name").fill("Workshop")
    p.locator("#profile-root").fill(str(path))
    p.locator("#profile-grant").check()
    button(p, "Create folder link").click()
    p.get_by_text("Workshop", exact=True).wait_for()


def preview_ready(p):
    p.locator("dialog h2").filter(
        has_text=re.compile(
            "Review folder changes|Couldn.t compare folders|Folder comparison limit reached"
        )
    ).wait_for(timeout=35000)
    if p.get_by_role("heading", name="Review folder changes").count() != 1:
        raise RuntimeError(
            "Preview rejected: " + p.locator("dialog .note.error").inner_text()
        )


def review_and_queue(p, risks=False):
    nav(p, "Folder links")
    button(p, "Preview").first.click()
    preview_ready(p)
    if p.locator("#confirm-plan").count():
        p.locator("#confirm-plan").check()
    button(p, "Apply preview").click()
    p.get_by_role("heading", name="Changes queued for review").wait_for()
    button(p, "Done").click()


def approve_offer(p):
    nav(p, "Transfer desk")
    button(p, "Review").first.wait_for(timeout=35000)
    button(p, "Review").first.click()
    p.get_by_role("heading", name="Review incoming files").wait_for()
    button(p, "Accept files").click()
    expect(p.locator("dialog")).not_to_be_visible()


def commit_update(p, inspect=None):
    nav(p, "Folder links")
    button(p, "Review update").first.wait_for(timeout=35000)
    button(p, "Review update").first.click()
    p.get_by_role("heading", name="Apply received files?").wait_for()
    if inspect is not None:
        inspect(p)
    if p.locator("#confirm-commit").count():
        p.locator("#confirm-commit").check()
    b = button(p, "Apply received update")
    if not b.count():
        b = button(p, "Mark reviewed")
    b.click()
    p.get_by_role("heading", name="Folder update applied").wait_for()
    button(p, "Done").click()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--production", action="store_true")
    ap.add_argument("--chrome", required=True)
    ap.add_argument("--peer", required=True)
    ap.add_argument("--output", required=True)
    ap.add_argument("--axe")
    args = ap.parse_args()
    chrome = pathlib.Path(args.chrome).resolve()
    binary = pathlib.Path(args.peer).resolve()
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    errs = []
    outside = []
    ax = []
    evidence = {
        "binarySHA256": hashlib.sha256(binary.read_bytes()).hexdigest(),
        "productionLauncher": args.production,
    }
    status = "FAIL"
    start = time.monotonic()
    try:
        with (
            tempfile.TemporaryDirectory(prefix="ob-ui-e2e-") as t,
            sync_playwright() as pw,
            contextlib.ExitStack() as ex,
        ):
            tmp = pathlib.Path(t)
            a = ex.enter_context(
                peer(binary, tmp / "a", "Desk station", args.production)
            )
            b = ex.enter_context(peer(binary, tmp / "b", "Field kit", args.production))
            A = tmp / "a" / "workshop"
            B = (
                tmp
                / "b"
                / (
                    "workshop "
                    if args.production and os.name == "posix"
                    else "workshop"
                )
            )
            A.mkdir()
            B.mkdir()
            Bbox = pathlib.Path(b["inbox"])
            browser = ex.enter_context(
                contextlib.closing(
                    pw.chromium.launch(
                        executable_path=str(chrome),
                        headless=True,
                        args=["--no-sandbox", "--disable-dev-shm-usage"],
                    )
                )
            )
            pair = []
            for item in [a, b]:
                c = browser.new_context(
                    viewport={"width": 1440, "height": 900},
                    color_scheme="light",
                    reduced_motion="reduce",
                )
                p = c.new_page()
                p.set_default_timeout(10000)
                p.on("pageerror", lambda e: errs.append(str(e)))
                p.on(
                    "request",
                    lambda r: (
                        outside.append(re.sub(r"\?.*$", "", r.url))
                        if not r.url.startswith(("http://127.0.0.1:", "data:", "blob:"))
                        else None
                    ),
                )
                p.goto(item["url"])
                p.get_by_role("heading", name="Transfer desk", exact=True).wait_for()
                pair.append(p)
            pa, pb = pair
            ok("Two separate real loopback services open via single-use launch links")
            screenshot(pa, out, "live-desk-windows-size.png")
            if args.axe:
                pa.evaluate(pathlib.Path(args.axe).read_text())
                ax.extend(
                    pa.evaluate(
                        "async()=> (await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(v=>({id:v.id,impact:v.impact,nodes:v.nodes.map(x=>x.target)}))"
                    )
                )
                ok("Desktop automated accessibility scan executed")
            button(pb, "Pair a device").click()
            pb.locator("#qr-code svg").wait_for()
            qr = pb.locator("#qr-code").screenshot(animations="disabled")
            button(pa, "Use an invitation").click()
            pa.locator("#qr-input").set_input_files(
                {"name": "pair.png", "mimeType": "image/png", "buffer": qr}
            )
            expect(pa.locator("#join-payload")).to_have_value(re.compile(r".+"))
            button(pa, "Review invitation").click()
            pa.get_by_role(
                "heading", name="Review inviting device", exact=True
            ).wait_for()
            expect(button(pa, "Request pairing")).to_be_disabled()
            pa.locator("#confirm-inviter-fingerprint").check()
            button(pa, "Request pairing").click()
            pa.get_by_role("heading", name="Check both devices").wait_for()
            pb.locator("#pair-request-hint").get_by_role(
                "button", name="Review request"
            ).wait_for(timeout=20000)
            button(pb, "Review request").click()
            expect(button(pb, "Trust device")).to_be_disabled()
            pb.locator("#confirm-fingerprint").check()
            button(pb, "Trust device").click()
            pa.get_by_text(
                "Pairing complete. This device is now trusted.", exact=True
            ).wait_for(timeout=20000)
            close(pa)
            pa.get_by_text("Your devices, linked.", exact=True).wait_for()
            ok(
                "Real QR round-trip, TLS request, two-device verification and explicit trust"
            )
            rng = random.Random(573612)
            data = rng.randbytes(1024 * 1024 + 373)
            name = "Field notes 雪.bin"
            pa.locator("#file-input").set_input_files(
                [
                    {
                        "name": name,
                        "mimeType": "application/octet-stream",
                        "buffer": data,
                    },
                    {
                        "name": "empty.txt",
                        "mimeType": "application/octet-stream",
                        "buffer": b"",
                    },
                    {
                        "name": " lead.txt",
                        "mimeType": "text/plain",
                        "buffer": b"leading name",
                    },
                    {
                        "name": "lead.txt",
                        "mimeType": "text/plain",
                        "buffer": b"plain name",
                    },
                    {"name":"trail","mimeType":"text/plain","buffer":b"plain trail"},
                    {"name":"trail\u00a0","mimeType":"text/plain","buffer":b"trailing NBSP"},
                    {"name":"\u00a0","mimeType":"text/plain","buffer":b"all NBSP"},
                ]
            )
            expect(button(pa, "Send offer")).to_be_enabled()
            if args.production:
                # Model a second authorized local browser removing one
                # prepared draft copy before the original tab submits it.
                # The service must reject this particular request before
                # admitting any job; only explicit retry restages the missing
                # bytes and preserves the six still-valid snapshot handles.
                pa.evaluate("""() => {
                  const original=window.fetch.bind(window);
                  let removed=false;
                  window.fetch=async(resource, options={})=>{
                    if(!removed && resource==='/api/action' && options.method==='POST'){
                      const a=JSON.parse(options.body);
                      if(a.action==='send'){
                        removed=true;
                        const r=await original('/api/action',{method:'POST',
                          headers:{'Content-Type':'application/json'},
                          body:JSON.stringify({action:'discardStage',id:a.files[0]})});
                        if(!r.ok)throw Error('Test draft cleanup did not succeed');
                      }
                    }
                    return original(resource,options);
                  };
                }""")
                send_response = lambda r: (r.url.endswith("/api/action") and
                    (r.request.post_data_json or {}).get("action") == "send")
                with pa.expect_response(send_response) as rejected:
                    button(pa, "Send offer").click()
                refused = rejected.value
                original_ids = refused.request.post_data_json["files"]
                expect(button(pa, "Send offer")).to_be_enabled()
                expect(pa.locator("#toast")).to_contain_text("Your selection is retained")
                ok("Removed temporary copy receives an explicit pre-admission 410 and no new sender job",
                   refused.status == 410 and refused.json()["missingStageIds"] == original_ids[:1] and
                   pa.evaluate("()=>fetch('/api/state?view=compact').then(r=>r.json()).then(s=>s.transfers.length)") == 0)
                with pa.expect_response(send_response) as accepted:
                    button(pa, "Send offer").click()
                admitted = accepted.value
                new_ids = admitted.request.post_data_json["files"]
                ok("Explicit user retry restages only missing copy, reuses other six IDs and queues one job",
                   admitted.status == 200 and new_ids[0] != original_ids[0] and
                   new_ids[1:] == original_ids[1:] and
                   pa.evaluate("()=>fetch('/api/state?view=compact').then(r=>r.json()).then(s=>s.transfers.length)") == 1)
            else:
                button(pa, "Send offer").click()
            button(pb, "Review").first.wait_for(timeout=30000)
            assert not (Bbox / name).exists()
            ok("No destination bytes before receiver approval")
            t0=time.monotonic()
            pb.set_viewport_size({"width":393,"height":852})
            button(pb,"Review").first.click()
            pb.get_by_role("heading",name="Review incoming files",exact=True).wait_for()
            labels=pb.locator(".manifest-name").evaluate_all("""rows=>rows.map(x=>({text:x.textContent,marker:getComputedStyle(x,'::before').content,whiteSpace:getComputedStyle(x).whiteSpace,title:x.title,aria:x.closest('summary').getAttribute('aria-label')}))""")
            lookup={x["text"]:x for x in labels}
            for leading,plain in [(" lead.txt","lead.txt"),("trail\u00a0","trail")]:
                assert lookup[leading]["marker"] not in ('none','normal','""') and lookup[plain]["marker"] in ('none','normal','""')
                assert lookup[leading]["whiteSpace"]=="pre-wrap" and leading in lookup[leading]["title"] and lookup[leading]["aria"]!=lookup[plain]["aria"]
            assert "whitespace-only" in lookup["\u00a0"]["marker"] and pb.evaluate("document.documentElement.scrollWidth<=innerWidth")
            ok("Actual file-review rendered whitespace indicators distinguish leading/trailing/all-whitespace and exact names; no overflow")
            screenshot(pb,out,"live-exact-path-review.png")
            button(pb,"Accept files").click();expect(pb.locator("dialog")).not_to_be_visible()
            pb.set_viewport_size({"width":1440,"height":900})
            wait_pred(
                lambda: (
                    same(Bbox / name, data)
                    and (Bbox / "empty.txt").is_file()
                    and same(Bbox / " lead.txt", b"leading name")
                    and same(Bbox / "lead.txt", b"plain name")
                    and same(Bbox/"trail",b"plain trail")
                    and same(Bbox/"trail\u00a0",b"trailing NBSP")
                    and same(Bbox/"\u00a0",b"all NBSP")
                ),
                "verified destination payload",
            )
            evidence["fullFileSHA256"] = hashlib.sha256(data).hexdigest()
            evidence["verifiedBytes"] = len(data)
            evidence["wallSecondsAfterApprove"] = round(time.monotonic() - t0, 3)
            ok(
                "1 MiB+373 bytes and zero-byte file published exactly; SHA-256 matches original"
            )
            ok(
                "Leading-space and ordinary filenames stay distinct with exact bytes across actual transfer",
                same(Bbox / " lead.txt", b"leading name")
                and same(Bbox / "lead.txt", b"plain name"),
            )
            original = (Bbox / name).read_bytes()
            data2 = b"Second distinct document with same proposed name."
            pa.locator("#file-input").set_input_files(
                {"name": name, "mimeType": "application/octet-stream", "buffer": data2}
            )
            button(pa, "Send offer").click()
            approve_offer(pb)
            wait_pred(
                lambda: any(same(p, data2) for p in Bbox.glob("*") if p.name != name),
                "collision-safe copy",
            )
            assert (Bbox / name).read_bytes() == original
            ok(
                "Same incoming filename preserved original and delivered separate verified copy"
            )
            nav(pb, "Activity")
            pb.get_by_text("Completed", exact=True).last.wait_for()
            screenshot(pb, out, "live-ledger.png")
            va = b"Desk original, one\n"
            vb = b"Field original, two\n"
            (A / "outline.md").write_bytes(va)
            (A / " historical.md").write_bytes(b"exact leading-spaced prior")
            (A / "historical.md").write_bytes(b"plain historical prior")
            (A / "field-notes.md").write_bytes(b"field notes prior")
            (B / "directions.txt").write_bytes(vb)
            add_profile(pa, A)
            add_profile(pb, B)
            ok("Separate selected folder grants created on both real peers")
            if args.production and os.name == "posix":
                ok(
                    "Selected Linux folder name ending in a literal space is preserved exactly, never silently trimmed",
                    pb.evaluate(
                        "() => fetch('/api/state').then(r=>r.json()).then(s=>s.profiles[0].root)"
                    )
                    == str(B),
                )
            nav(pa, "Folder links")
            button(pa, "Preview").first.click()
            preview_ready(pa)
            pa.set_viewport_size({"width":393,"height":852})
            preview_labels=pa.locator("dialog .plan-line .row-title").evaluate_all("""rows=>rows.map(x=>({text:x.textContent,marker:getComputedStyle(x,'::before').content,title:x.title}))""")
            preview_lookup={x["text"]:x for x in preview_labels}
            assert preview_lookup[" historical.md"]["marker"] not in ('none','normal','""') and preview_lookup["historical.md"]["marker"] in ('none','normal','""') and pa.evaluate("document.documentElement.scrollWidth<=innerWidth")
            ok("Real mobile sync preview visibly distinguishes leading-space and plain paths with exact title")
            screenshot(pa,out,"live-exact-sync-preview.png")
            pa.set_viewport_size({"width":1440,"height":900})
            assert (
                not (A / "directions.txt").exists() and not (B / "outline.md").exists()
            )
            screenshot(pa, out, "live-sync-preview.png")
            ok(
                "Real manifest comparison previews both directions without file mutations"
            )
            button(pa, "Apply preview").click()
            pa.get_by_role("heading", name="Changes queued for review").wait_for()
            button(pa, "Done").click()
            approve_offer(pa)
            approve_offer(pb)
            button(pa, "Review update").first.wait_for(timeout=30000)
            button(pb, "Review update").first.wait_for(timeout=30000)
            assert (
                not (A / "directions.txt").exists() and not (B / "outline.md").exists()
            )
            ok("Completed sync downloads stay staged until separate destination review")
            def check_single_review(p):
                region = p.locator("dialog .plan-list")
                expect(region.locator(".plan-line")).to_have_count(1)
                ok(
                    "Unclipped single-file review adds no passive region or redundant Tab stop",
                    region.evaluate("""e => e.scrollHeight <= e.clientHeight+1 &&
                    !e.hasAttribute('tabindex') && !e.hasAttribute('role')"""),
                )

            commit_update(pa, check_single_review)
            commit_update(pb)
            assert same(A / "directions.txt", vb) and same(B / "outline.md", va)
            ok("Reviewed two-way folder copies published with matching content")
            # Each side observes a common baseline before the next independent edit.
            for p in [pa, pb]:
                nav(p, "Folder links")
                button(p, "Preview").first.click()
                preview_ready(p)
                close(p)
            va2 = b"Desk revision, complete\n"
            (A / "outline.md").write_bytes(va2)
            (A/" historical.md").write_bytes(b"exact leading-spaced new version")
            (A/"historical.md").write_bytes(b"plain historical new")
            (A/"field-notes.md").write_bytes(b"field notes revised")
            review_and_queue(pa)
            approve_offer(pb)

            def check_four_row_review(p):
                region = p.get_by_role("region", name="Reviewed incoming file changes", exact=True)
                expect(region).to_have_count(1)
                expect(region.locator(".plan-line")).to_have_count(4)
                assert region.evaluate("e=>e.scrollHeight>e.clientHeight+1 && e.scrollTop===0")
                last = region.locator(".plan-line").last
                def entirely_visible():
                    return last.evaluate("""e=>{const box=e.getBoundingClientRect();
                        const region=e.closest('.plan-list').getBoundingClientRect();
                        return box.top>=region.top-1 && box.bottom<=region.bottom+1}""")
                assert not entirely_visible()
                for _ in range(12):
                    p.keyboard.press("Tab")
                    if region.evaluate("e=>e===document.activeElement"): break
                ok(
                    "Real Tab reaches clipped four-file replacement review with a visible focus indicator",
                    region.evaluate("""e=>e===document.activeElement && e.matches(':focus-visible') &&
                    getComputedStyle(e).outlineStyle!=='none' && parseFloat(getComputedStyle(e).outlineWidth)>=2"""),
                )
                p.keyboard.press("PageDown")
                wait_pred(entirely_visible, "PageDown scrolls final row fully into view", timeout=5)
                ok("PageDown reveals the complete final replacement row inside the named list",
                   region.evaluate("e=>e.scrollTop>0"))
                p.keyboard.press("Tab")
                ok("Keyboard exits replacement list to the explicit file-change consent control",
                    p.locator("#confirm-commit").evaluate("e=>e===document.activeElement"))
                if args.axe:
                    p.evaluate(pathlib.Path(args.axe).read_text())
                    findings=p.evaluate("""async()=> (await axe.run(document,{runOnly:{type:'tag',
                        values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(v=>v.id)""")
                    ok("Actual four-file replacement/consent screen has zero automated WCAG A/AA findings",
                       not findings)
                screenshot(p,out,"live-clipped-review-keyboard.png")

            pb.set_viewport_size({"width":1280,"height":740})
            commit_update(pb, check_four_row_review)
            pb.set_viewport_size({"width":1440,"height":900})
            assert same(B / "outline.md", va2)
            ok("Reviewed update replaces unchanged file with verified new bytes")
            nav(pb, "Folder links")
            button(pb, "Versions").first.click()
            pb.locator("#version-path").fill("outline.md")
            button(pb, "Find retained versions").click()
            button(pb, "Recover…").first.wait_for()
            button(pb, "Recover…").first.click()
            pb.locator("#restore-target").fill("outline-recovered.md")
            button(pb, "Recover copy").click()
            expect(pb.locator("dialog")).not_to_be_visible()
            assert same(B / "outline-recovered.md", va) and same(B / "outline.md", va2)
            ok(
                "Previous version restored under separate chosen path; current bytes retained"
            )
            nav(pb, "Folder links")
            button(pb, "Versions").first.click()
            pb.set_viewport_size({"width":393,"height":852})
            pb.get_by_role("searchbox",name="Find a retained path").fill("historical")
            expect(pb.locator(".inventory-path")).to_have_count(2)
            inventory=pb.locator(".inventory-path .row-title").evaluate_all("""rows=>rows.map(x=>({text:x.textContent,marker:getComputedStyle(x,'::before').content,title:x.title,aria:x.closest('button').getAttribute('aria-label')}))""")
            hist={x["text"]:x for x in inventory}
            assert hist[" historical.md"]["marker"] not in ('none','normal','""') and hist["historical.md"]["marker"] in ('none','normal','""')
            assert hist[" historical.md"]["aria"]!=hist["historical.md"]["aria"] and pb.evaluate("document.documentElement.scrollWidth<=innerWidth")
            ok("Real mobile retained-version inventory visually and accessibly distinguishes leading-space and plain paths")
            screenshot(pb,out,"live-exact-version-inventory.png")
            pb.set_viewport_size({"width":1440,"height":900})
            pb.locator("#version-path").fill(" historical.md ")
            button(pb, "Find retained versions").click()
            expect(pb.locator("dialog .form-error")).to_contain_text(
                "portable relative path"
            )
            pb.locator("#version-path").fill(" historical.md")
            button(pb, "Find retained versions").click()
            button(pb, "Recover…").first.click()
            pb.locator("#restore-target").fill(" recovered historical.md")
            button(pb, "Recover copy").click()
            expect(pb.locator("dialog")).not_to_be_visible()
            ok(
                "Exact leading-space version path and restore name recover the intended prior bytes; trailing-space typo is rejected",
                same(B / " recovered historical.md", b"exact leading-spaced prior")
                and same(B / " historical.md", b"exact leading-spaced new version")
                and same(B / "historical.md", b"plain historical new")
                and not (B / "recovered historical.md").exists(),
            )

            if args.production:
                profile = pb.evaluate(
                    "() => fetch('/api/state').then(r=>r.json()).then(s=>s.profiles[0].id)"
                )
                nav(pb, "Folder links")

                def open_local():
                    button(pb, "Recover versions from a folder").click()
                    pb.locator("#recovery-root").fill(str(B))
                    pb.locator("#recovery-consent").check()
                    button(pb, "Browse local versions").click()
                    button(pb, "Show versions of outline.md").click()
                    button(pb, "Recover…").first.click()

                open_local()
                expect(
                    pb.get_by_text(
                        "An existing folder link overlaps this folder.", exact=False
                    )
                ).to_be_visible()
                expect(pb.locator("#confirm-linked-restore")).to_have_count(0)
                changed = pb.evaluate(
                    """async id=>{const r=await fetch('/api/action',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action:'setAutoMode',profileId:id,autoMode:'safe',confirmAuto:true})});return r.ok;}""",
                    profile,
                )
                assert changed
                pb.locator("#restore-target").fill("late-overlap.md")
                button(pb, "Recover copy").click()
                expect(pb.locator("dialog .form-error")).to_contain_text(
                    "Choose folder again"
                )
                ok(
                    "A new Safe overlap after local review rejects unconfirmed restore and directs re-selection",
                    not (B / "late-overlap.md").exists(),
                )
                button(pb, "Choose folder again").click()
                pb.locator("#recovery-root").fill(str(B))
                pb.locator("#recovery-consent").check()
                button(pb, "Browse local versions").click()
                button(pb, "Show versions of outline.md").click()
                button(pb, "Recover…").first.click()
                expect(
                    pb.get_by_text("Existing Safe-sync link.", exact=True)
                ).to_be_visible()
                expect(button(pb, "Recover copy")).to_be_disabled()
                pb.locator("#restore-target").fill("safe-consented-recovered.md")
                pb.set_viewport_size({"width": 393, "height": 852})
                screenshot(pb, out, "live-linked-recovery-consent.png")
                pb.locator("#confirm-linked-restore").check()
                with pb.expect_response(
                    lambda r: (
                        r.url.endswith("/api/action")
                        and (r.request.post_data_json or {}).get("action")
                        == "restoreVersion"
                        and r.ok
                    )
                ) as restore_response:
                    button(pb, "Recover copy").click()
                expect(pb.locator("dialog")).not_to_be_visible()
                payload = restore_response.value.request.post_data_json
                ok(
                    "Current Safe overlap requires explicit linked-restore consent; prior bytes stay local with peer Manual",
                    payload.get("confirmLinkedRestore") is True
                    and "recoveryId" in payload
                    and "profileId" not in payload
                    and same(B / "safe-consented-recovered.md", va)
                    and same(B / "outline.md", va2)
                    and not (A / "safe-consented-recovered.md").exists(),
                )
                nav(pb, "Folder links")
                pb.locator('[data-action="auto-policy"]').first.click()
                pb.locator('#policy-form input[value="off"]').check()
                button(pb, "Save policy").click()
                expect(pb.locator("dialog")).not_to_be_visible()
                pb.set_viewport_size({"width": 1440, "height": 900})
            # Stale plan must refuse to apply even if UI displays the original preview.
            (A / "stale.txt").write_bytes(b"before")
            nav(pa, "Folder links")
            button(pa, "Preview").first.click()
            preview_ready(pa)
            (A / "stale.txt").write_bytes(b"after")
            button(pa, "Apply preview").click()
            pa.locator(".form-error").get_by_text(
                re.compile("changed after review|preview again")
            ).wait_for()
            assert not (B / "stale.txt").exists()
            ok("Changed source invalidates reviewed plan; no destination mutation")
            close(pa)
            nav(pa, "Transfer desk")
            pa.set_viewport_size({"width": 393, "height": 852})
            screenshot(pa, out, "live-desk-mobile-size.png")
            assert pa.evaluate("document.documentElement.scrollWidth <= innerWidth+1")
            ok("Live service at phone-sized viewport without horizontal overflow")
            assert pa.evaluate(
                "document.querySelector('.shell').getBoundingClientRect().bottom <= document.querySelector('#nav').getBoundingClientRect().top + 1"
            )
            ok("Phone scrollpane ends above bottom navigation; no overlay")
            if args.axe:
                pa.evaluate(pathlib.Path(args.axe).read_text())
                ax.extend(
                    pa.evaluate(
                        "async()=> (await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(v=>({id:v.id,impact:v.impact,nodes:v.nodes.map(x=>x.target)}))"
                    )
                )
                ok("Phone-sized automated accessibility scan executed")
            button(pa, "Manage Field kit").click()
            button(pa, "Remove trust…").click()
            button(pa, "Remove trust").click()
            expect(pa.locator("dialog")).not_to_be_visible()
            pa.get_by_text("Open a private line.", exact=True).wait_for()
            ok("Trust removed by explicit confirmation")
            if args.production:
                local = pb.evaluate("() => fetch('/api/state').then(r=>r.json())")
                old_profile = next(
                    (p["id"] for p in local["profiles"] if p["name"] == "Workshop"),
                    None,
                )
                assert old_profile and local["peers"]
                # Hold an actual pre-revoke compact response to expose the
                # old forced-refresh skip race. Do not manually refresh later.
                pb.evaluate("""()=>{
                  const original=window.fetch.bind(window);window.__restoreFetch=()=>{window.fetch=original;};
                  window.__holdOldPoll=true;window.__heldPeer=false;window.__freshPolls=0;
                  window.fetch=async(url,options)=>{
                    const compact=typeof url==='string'&&url.includes('/api/state?view=compact');
                    if(compact&&window.__holdOldPoll){
                      window.__holdOldPoll=false;
                      const headers=new Headers(options?.headers);headers.delete('X-OfflineBridge-State-Known');headers.delete('X-OfflineBridge-Receipts-Known');
                      const r=await original(url,{...options,headers});if(r.status!==200)throw Error('Expected full held pre-revoke response');
                      const raw=await r.clone().json();window.__heldPeer=raw.peers.length>0;
                      await new Promise(resolve=>{window.__releaseOldPoll=resolve;});return r;
                    }
                    const r=await original(url,options);if(compact)window.__freshPolls++;return r;
                  };
                }""")
                nav(pb,"Activity");button(pb,"Refresh").click()
                wait_pred(lambda:pb.evaluate("window.__heldPeer===true&&typeof window.__releaseOldPoll==='function'"),"held pre-revoke actual state",timeout=10)
                try:
                    nav(pb,"Transfer desk");button(pb,"Manage Desk station").click();button(pb,"Remove trust…").click()
                    with pb.expect_response(lambda r:r.url.endswith("/api/action") and (r.request.post_data_json or {}).get("action")=="revoke" and r.ok):
                        button(pb,"Remove trust").click()
                    expect(pb.locator("dialog")).not_to_be_visible()
                    wait_pred(lambda:pb.evaluate("() => fetch('/api/state').then(r=>r.json()).then(s=>s.peers.length===0&&s.profiles.every(p=>p.enabled===false))"),"receiver trust and linked grants revoked")
                    revoked=pb.evaluate("""async id=>{const r=await fetch('/api/action',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action:'historyPaths',profileId:id,query:''})});return r.ok;}""",old_profile)
                    assert not revoked
                    nav(pb,"Folder links");expect(pb.get_by_role("button",name="Versions",exact=True)).to_have_count(1)
                    pb.evaluate("window.__releaseOldPoll()")
                    expect(pb.get_by_role("button",name="Versions",exact=True)).to_have_count(0,timeout=12000)
                    expect(pb.get_by_text('Link disabled · recreate matching links to reauthorize',exact=True)).to_be_visible()
                    expect(pb.locator('[data-action=auto-policy]')).to_have_count(0)
                    expect(button(pb,'Preview')).to_be_disabled()
                    expect(button(pb,'Review limit')).to_have_count(0)
                    meta = pb.locator(".profile-meta").first
                    ok("Disabled link consent/status renders on its own visibly separated line",
                       meta.evaluate("e=>getComputedStyle(e).display==='block' && parseFloat(getComputedStyle(e).marginTop)>0"))
                    ok("Forced post-revoke refresh queues behind actual stale state, then renders fresh denied authorization without manual rescue",pb.evaluate("__freshPolls")>=1 and not revoked)
                finally:
                    pb.evaluate("window.__releaseOldPoll?.();window.__restoreFetch?.()")
                ok("Revocation removes linked version access, not retained local file bytes",not revoked and same(B/"outline.md",va2))
                a["_process"].terminate()
                a["_process"].wait(timeout=10)
                pb.set_viewport_size({"width": 393, "height": 852})
                button(pb, "Recover versions from a folder").click()
                expect(button(pb, "Browse local versions")).to_be_disabled()
                pb.locator("#recovery-root").fill(str(B))
                pb.locator("#recovery-consent").check()
                with pb.expect_response(
                    lambda r: (
                        r.url.endswith("/api/action")
                        and (r.request.post_data_json or {}).get("action")
                        == "startLocalRecovery"
                        and r.ok
                    )
                ) as authorized:
                    button(pb, "Browse local versions").click()
                local_grant = authorized.value.json()["id"]
                pb.get_by_role(
                    "heading", name="Version recovery", exact=True
                ).wait_for()
                ok("Explicitly reselected recovery folder is described as local, never as a linked grant",
                   pb.get_by_text("Local recovery records from this selected folder.", exact=False).is_visible())
                pb.get_by_role("searchbox", name="Find a retained path").fill("outline")
                button(pb, "Show versions of outline.md").click()
                pb.get_by_role("heading", name="Retained versions").wait_for()
                screenshot(pb, out, "live-local-recovery-after-revoke.png")
                button(pb, "Recover…").first.click()
                pb.locator("#restore-target").fill("outline.md")
                button(pb, "Recover copy").click()
                expect(pb.locator("dialog .form-error")).not_to_be_empty()
                ok(
                    "Local-only recovery still refuses to overwrite the live original",
                    same(B / "outline.md", va2),
                )
                pb.locator("#restore-target").fill("offline-only-recovered.md")
                with pb.expect_response(
                    lambda r: (
                        r.url.endswith("/api/action")
                        and (r.request.post_data_json or {}).get("action")
                        == "closeLocalRecovery"
                        and r.ok
                    )
                ):
                    button(pb, "Recover copy").click()
                expect(pb.locator("dialog")).not_to_be_visible()
                closed = pb.evaluate(
                    """async id=>{const r=await fetch('/api/action',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action:'historyPaths',recoveryId:id,query:''})});return r.ok;}""",
                    local_grant,
                )
                ok(
                    "Explicit local re-selection restored retained pre-sync bytes to a separate unused name even with revoked peer offline",
                    not closed
                    and same(B / "offline-only-recovered.md", va)
                    and same(B / "outline.md", va2)
                    and a["_process"].poll() is not None,
                )
                button(pb, "Recover versions from a folder").click()
                pb.locator("#recovery-root").fill(str(B))
                pb.locator("#recovery-consent").check()
                button(pb, "Browse local versions").click()
                button(pb, "Show versions of outline.md").wait_for()
                saved = B.with_name("workshop-unmoved-versioned")
                B.rename(saved)
                B.mkdir()
                try:
                    button(pb, "Show versions of outline.md").click()
                    expect(pb.locator("dialog .form-error")).to_contain_text(
                        "Choose folder again"
                    )
                    button(pb, "Choose folder again").click()
                    expect(
                        pb.get_by_role(
                            "heading", name="Recover versions from a folder", exact=True
                        )
                    ).to_be_visible()
                    ok(
                        "Changed local root fails closed and offers explicit re-selection",
                        not list(B.iterdir()) and same(saved / "outline.md", va2),
                    )
                    close(pb)
                finally:
                    B.rmdir()
                    saved.rename(B)
            assert not errs, errs
            assert not outside, outside
            ok("No JavaScript errors or non-loopback runtime requests")
            assert not ax, ax
            ok(
                "No automated WCAG A/AA violations in audited screens"
                if args.axe
                else "No accessibility result claimed without scanner"
            )
            status = "PASS"
    finally:
        report = {
            "kind": "two isolated real application services with browser UI on cloud Linux; synthetic files",
            "status": status,
            "elapsedSeconds": round(time.monotonic() - start, 2),
            "checks": CHECKS,
            "productEvidence": evidence,
            "jsErrors": errs,
            "outsideRequests": outside,
            "axeViolations": ax,
            "unverified": [
                "Physical Android/Windows LAN network",
                "Native camera capture",
                "Physical screen reader",
            ],
        }
        (out / "live-browser-results.json").write_text(
            json.dumps(report, indent=2), encoding="utf-8"
        )


if __name__ == "__main__":
    main()
