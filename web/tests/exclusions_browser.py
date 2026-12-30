#!/usr/bin/env python3
"""Real paired folder exclusion policy and safe large-index limit UI."""

import argparse
import contextlib
import json
import pathlib
import tempfile
import time

from playwright.sync_api import expect, sync_playwright
from live_browser import approve_offer, button, close, commit_update, nav, preview_ready
from resilience_browser import Station, fresh_invite, join, sha

RULES_A = ".env\n.git\nNODE_modules\nprivate\nPrivate/nested"
RULES_B = "private\n.GIT\nnode_modules\n.ENV\nprivate/nested\n.env"
EXCLUDED = {
    ".env",
    ".git/config",
    "node_modules/pkg/index.js",
    "private/secret.txt",
    "private/nested/secret.txt",
}


def snapshot(page):
    return page.evaluate(
        "() => fetch('/api/state',{cache:'no-store'}).then(r=>r.json())"
    )


def create(page, folder, rules, invalid=False, audit=None):
    nav(page, "Folder links")
    button(page, "New link").click()
    page.locator("#profile-name").fill("Filtered workshop")
    page.locator("#profile-root").fill(str(folder))
    page.locator("#profile-exclusions").fill("src/*" if invalid else rules)
    expect(button(page, "Create folder link")).to_be_disabled()
    if audit:
        assert page.evaluate("document.documentElement.scrollWidth<=innerWidth")
        audit(page, "creation")
    page.locator("#profile-grant").check()
    if invalid:
        button(page, "Create folder link").click()
        expect(page.locator("dialog .form-error")).to_contain_text("relative paths")
        assert not snapshot(page)["profiles"]
        page.locator("#profile-exclusions").fill(rules)
        expect(button(page, "Create folder link")).to_be_disabled()
        page.locator("#profile-grant").check()
    button(page, "Create folder link").click()
    page.get_by_text("Filtered workshop", exact=True).wait_for()


def remove(page):
    nav(page, "Folder links")
    button(page, "Scope").click()
    button(page, "Remove link…").click()
    button(page, "Remove link").click()
    page.get_by_text("No linked folders yet", exact=True).wait_for()


def excluded_bytes(root):
    return {name: (root / name).read_bytes() for name in EXCLUDED}


def main(args):
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    binary = pathlib.Path(args.peer).resolve()
    checks = []
    errors = []
    outside = []
    ax = []
    facts = {"launcherSHA256": sha(binary)}
    status = "FAIL"
    start = time.monotonic()

    def ok(label, condition=True):
        assert condition, label
        checks.append(label)
        print("PASS", label, flush=True)

    def audit(page, view):
        if not args.axe:
            return
        page.evaluate(pathlib.Path(args.axe).read_text())
        issues = page.evaluate(
            """async()=> (await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(v=>({id:v.id,impact:v.impact,nodes:v.nodes.map(n=>n.target)}))"""
        )
        if issues:
            ax.append({"view": view, "violations": issues})

    try:
        with (
            tempfile.TemporaryDirectory(prefix="ob-filter-ui-") as tmp,
            sync_playwright() as pw,
            contextlib.ExitStack() as stack,
        ):
            base = pathlib.Path(tmp)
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
            for key, name in [("a", "Pine"), ("b", "Birch")]:
                st = Station(binary, base / key, name)
                st.launch()
                stack.callback(st.stop)
                work = st.root / "work"
                work.mkdir()
                for path in EXCLUDED:
                    f = work / path
                    f.parent.mkdir(parents=True, exist_ok=True)
                    f.write_bytes(("local-only " + key + " / " + path + "\n").encode())
                page = browser.new_context(
                    viewport={"width": 393, "height": 852}, reduced_motion="reduce"
                ).new_page()
                page.set_default_timeout(15000)
                page.on("pageerror", lambda e: errors.append(str(e)))
                page.on(
                    "request",
                    lambda r: (
                        outside.append(r.url.split("?")[0])
                        if not r.url.startswith(("http://127.0.0.1:", "data:", "blob:"))
                        else None
                    ),
                )
                st.open(page)
                pages.append((page, work))
            (a, A), (b, B) = pages
            (A / "readme.md").write_bytes(b"Included on A.\n")
            (B / "nested").mkdir()
            (B / "nested" / "notes.txt").write_bytes(b"Included on B.\n")
            excluded_A = excluded_bytes(A)
            excluded_B = excluded_bytes(B)
            join(a, fresh_invite(b))
            button(b, "Review request").click()
            b.locator("#confirm-fingerprint").check()
            button(b, "Trust device").click()
            a.get_by_text(
                "Pairing complete. This device is now trusted.", exact=True
            ).wait_for()
            close(a)
            create(a, A, RULES_A, invalid=True, audit=audit)
            ok(
                "Invalid wildcard exclusion blocked; changing rules resets explicit consent"
            )
            create(b, B, ".env\n.git\nnode_modules")
            nav(a, "Folder links")
            button(a, "Preview").click()
            a.get_by_role(
                "heading", name="Couldn’t compare folders", exact=True
            ).wait_for()
            expect(a.locator("dialog .note.error")).to_contain_text("exclusions differ")
            expect(button(a, "Review my exclusions")).to_be_visible()
            ok(
                "Mismatched initial exclusion policies block comparison and offer explicit remediation",
                not snapshot(a)["transfers"]
                and not snapshot(b)["transfers"]
                and not snapshot(a)["offers"]
                and not snapshot(b)["offers"],
            )
            a.screenshot(
                path=str(out / "live-filter-mismatch.png"), animations="disabled"
            )
            button(a, "Review my exclusions").click()
            policy = a.locator("#scope-rules").input_value().splitlines()
            ok(
                "Sharing Scope exposes saved canonical policy with redundant descendants collapsed",
                set(s.casefold() for s in policy)
                == {".env", ".git", "node_modules", "private"}
                and len(policy) == 4,
            )
            a.screenshot(
                path=str(out / "live-filter-canonical-scope.png"), animations="disabled"
            )
            audit(a, "canonical-scope")
            ok(
                "New selective-link and canonical-scope screens fit 393px",
                a.evaluate("document.documentElement.scrollWidth<=innerWidth"),
            )
            if args.axe:
                ok("New dialogs pass automated A/AA accessibility scan", not ax)
            close(a)
            remove(a)
            remove(b)
            ok(
                "Removing mismatched links retains all included and excluded source files",
                excluded_bytes(A) == excluded_A
                and excluded_bytes(B) == excluded_B
                and (A / "readme.md").exists()
                and (B / "nested" / "notes.txt").exists(),
            )
            create(a, A, RULES_A)
            create(b, B, RULES_B)
            ap = snapshot(a)["profiles"][0]
            bp = snapshot(b)["profiles"][0]
            ok(
                "Equivalent case/order/duplicate rules have same immutable canonical digest",
                bool(ap["filterDigest"])
                and ap["filterDigest"] == bp["filterDigest"]
                and len(ap["exclusions"]) == len(bp["exclusions"]) == 4,
            )
            facts["filterDigest"] = ap["filterDigest"]
            nav(a, "Folder links")
            button(a, "Preview").click()
            preview_ready(a)
            ok(
                "Real preview contains exactly included paths",
                set(a.locator("dialog .plan-line .row-title").all_text_contents())
                == {"readme.md", "nested/notes.txt"},
            )
            a.screenshot(
                path=str(out / "live-filter-preview.png"), animations="disabled"
            )
            excluded_A["private/secret.txt"] = (
                b"A new private version not for exchange\n"
            )
            (A / "private/secret.txt").write_bytes(excluded_A["private/secret.txt"])
            button(a, "Apply preview").click()
            a.get_by_role("heading", name="Changes queued for review").wait_for()
            button(a, "Done").click()
            approve_offer(a)
            approve_offer(b)
            commit_update(a)
            commit_update(b)
            ok(
                "Included regular files synced exactly both ways",
                (A / "nested" / "notes.txt").read_bytes()
                == (B / "nested" / "notes.txt").read_bytes()
                == b"Included on B.\n"
                and (A / "readme.md").read_bytes()
                == (B / "readme.md").read_bytes()
                == b"Included on A.\n",
            )
            ok(
                "Excluded files and changed private bytes untouched",
                excluded_bytes(A) == excluded_A and excluded_bytes(B) == excluded_B,
            )
            allpaths = set()
            for p in [a, b]:
                s = snapshot(p)
                for r in s["offers"] + s["transfers"] + s["history"]:
                    allpaths.update(x["path"] for x in r["files"])
            facts["transferredRelativePaths"] = sorted(allpaths)
            ok(
                "Actual full offer/transfer manifests contained included paths only",
                allpaths == {"readme.md", "nested/notes.txt"},
            )
            nav(a, "Folder links")
            button(a, "Preview").click()
            preview_ready(a)
            expect(a.get_by_text("No changes to apply", exact=True)).to_be_visible()
            ok(
                "Filtered comparison converges despite intentionally different private files"
            )
            # Actual limit path: 16,385 generated empty included files.
            close(a)
            remove(a)
            remove(b)
            large = A.parent / "scale"
            small = B.parent / "scale"
            large.mkdir()
            small.mkdir()
            bulk = large / "bulk"
            bulk.mkdir()
            for i in range(16384):
                (bulk / f"part-{i:05d}.txt").touch()
            (large / "include.txt").write_bytes(b"large root included")
            (small / "small.txt").write_bytes(b"small root included")
            create(a, large, "")
            create(b, small, "")
            prior = {
                p.url: set(
                    r["id"] for r in snapshot(p)["offers"] + snapshot(p)["transfers"]
                )
                for p in [a, b]
            }
            nav(b, "Folder links")
            button(b, "Preview").click()
            b.get_by_role(
                "heading", name="Folder comparison limit reached", exact=True
            ).wait_for(timeout=90000)
            expect(b.locator("dialog .note.error")).to_contain_text(
                "16,384 included files"
            )
            expect(
                b.get_by_text("not a connection problem", exact=False)
            ).to_be_visible()
            expect(button(b, "Review sharing scope")).to_be_visible()
            msg = b.locator("dialog .note.error").inner_text()
            b.screenshot(path=str(out / "live-index-limit.png"), animations="disabled")
            audit(b, "index-limit")
            ok(
                "Actual remote 16,385-file folder hits explicit path-free safe limit; no partial preview or offer",
                "bulk/part-" not in msg
                and button(b, "Apply preview").count() == 0
                and all(
                    set(
                        r["id"]
                        for r in snapshot(p)["offers"] + snapshot(p)["transfers"]
                    )
                    == prior[p.url]
                    for p in [a, b]
                ),
            )
            button(b, "Review sharing scope").click()
            expect(
                b.get_by_role("heading", name="Sharing scope", exact=True)
            ).to_be_visible()
            close(b)
            button(b, "Review limit").click()
            expect(b.locator("dialog .note.error")).to_have_text(msg)
            close(b)
            ok(
                "Limit explanation persists when returning from scope, with exact backend text"
            )
            remove(a)
            remove(b)
            create(a, large, "bulk")
            create(b, small, "bulk")
            nav(b, "Folder links")
            button(b, "Preview").click()
            preview_ready(b)
            ok(
                "Recreated matching exclusions narrow large comparison without deleting any of its files",
                set(b.locator("dialog .plan-line .row-title").all_text_contents())
                == {"include.txt", "small.txt"}
                and len(list(bulk.iterdir())) == 16384,
            )
            facts["largeIncludedCountBeforeNarrowing"] = 16385
            facts["narrowedPaths"] = ["include.txt", "small.txt"]
            ok(
                "No script errors or external runtime requests and no new accessibility violations",
                not errors and not outside and not ax,
            )
            status = "PASS"
    finally:
        (out / "exclusions-results.json").write_text(
            json.dumps(
                {
                    "kind": "two actual paired processes and mobile-sized Chromium; generated files",
                    "status": status,
                    "seconds": round(time.monotonic() - start, 2),
                    "checks": checks,
                    "evidence": facts,
                    "pageErrors": errors,
                    "outsideRequests": outside,
                    "axeViolations": ax,
                },
                indent=2,
            )
        )


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    for arg in ["chrome", "peer", "output"]:
        p.add_argument("--" + arg, required=True)
    p.add_argument("--axe")
    main(p.parse_args())
