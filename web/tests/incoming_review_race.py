#!/usr/bin/env python3
"""Actual UI, synthetic local API: slow old receipts cannot replace a newer review."""
import argparse
import contextlib
import hashlib
import json
import pathlib
import threading

from playwright.sync_api import expect, sync_playwright
from browser_flows import Harness, PEER, now

# Intercept named local review requests only. No clock sleeps or real large files.
# The release hook waits until read()/json parsing and subsequent UI work have
# drained through the JS event loop before the test inspects the dialog.
HOLD_REVIEWS = """(() => {
  const originalFetch = window.fetch.bind(window);
  const pending = new Map();
  window.fetch = (resource, options = {}) => {
    if (resource === '/api/action' && options.method === 'POST') {
      const action = JSON.parse(options.body);
      if (action.action === 'reviewIncoming') {
        return new Promise(resolve => pending.set(action.id, resolve));
      }
    }
    return originalFetch(resource, options);
  };
  window.reviewIsHeld = id => pending.has(id);
  window.releaseReview = async ({id, payload, status}) => {
    const send = pending.get(id);
    if (!send) throw Error('No delayed review for '+id);
    pending.delete(id);
    send(new Response(JSON.stringify(payload), {
      status, headers: {'Content-Type':'application/json'}
    }));
    await new Promise(resolve => setTimeout(resolve, 0));
    await new Promise(resolve => setTimeout(resolve, 0));
  };
})();"""


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--chrome", required=True)
    ap.add_argument("--output", required=True)
    ap.add_argument("--axe")
    args = ap.parse_args()
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    srv = Harness()
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    url = f"http://127.0.0.1:{srv.server_port}"
    report = {
        "kind": "actual browser, deterministic delayed synthetic local review responses",
        "status": "FAIL",
        "checks": [],
        "errors": [],
        "outsideRequests": [],
        "axeViolations": [],
    }

    def ok(name, passed=True):
        assert passed, name
        report["checks"].append(name)
        print("PASS", name, flush=True)

    second_peer = hashlib.sha256(b"another synthetic peer").hexdigest()
    srv.s["peers"] = [
        {"id": PEER, "name": "Old desk", "trusted": True},
        {"id": second_peer, "name": "New desk", "trusted": True},
    ]
    root_a, root_b = "C:\\Archive", "C:\\Selected "
    grants = [
        {"id": "grant-a", "name": "Old grant", "root": root_a, "peerId": PEER, "enabled": True},
        {"id": "grant-b", "name": "New grant", "root": root_b, "peerId": second_peer, "enabled": True},
    ]
    srv.s["profiles"] = grants
    offers = []
    replies = {}
    for letter, g in zip(("a", "b"), grants):
        path = "notes.md"
        f = {"path": path, "size": 3, "sha256": letter * 64}
        offers.append({
            "id": f"receipt-{letter}", "profile": g["name"], "profileId": g["id"],
            "peerId": g["peerId"], "status": "completed", "syncReview": True,
            "files": [f], "createdAt": now(), "progress": {},
        })
        replies[letter] = {
            "offerId": f"receipt-{letter}", "profileId": g["id"], "planId": f"plan-{letter}",
            "incoming": [
                {"original": path, "target": path, "kind": "replace", "file": f,
                 "reason": f"Reviewed copy {letter.upper()}."}
            ],
        }
    srv.s["offers"] = offers

    try:
        with sync_playwright() as pw, contextlib.closing(
            pw.chromium.launch(executable_path=str(pathlib.Path(args.chrome).resolve()),
                               headless=True, args=["--no-sandbox", "--disable-dev-shm-usage"])
        ) as browser:
            p = browser.new_page(viewport={"width": 1280, "height": 800}, reduced_motion="reduce")
            p.on("pageerror", lambda _: report["errors"].append("JavaScript error"))
            p.on("request", lambda r: report["outsideRequests"].append("unexpected origin")
                  if not r.url.startswith((url + "/", "data:", "blob:")) else None)
            p.add_init_script(HOLD_REVIEWS)
            p.goto(url)
            p.get_by_role("heading", name="Transfer desk", exact=True).wait_for()

            def select(letter):
                p.locator(f'[data-action="review-incoming"][data-id="receipt-{letter}"]').click()
                expect(p.get_by_role("heading", name="Checking received files")).to_be_visible()
                # evaluate rather than wait_for_function for the harness's strict CSP.
                assert p.evaluate("""async id=>{
                  const start=performance.now();
                  while(!reviewIsHeld(id)&&performance.now()-start<2000)
                    await new Promise(resolve=>setTimeout(resolve,0));
                  return reviewIsHeld(id);
                }""", f"receipt-{letter}")

            def close():
                p.get_by_role("button", name="Close dialog").click()
                expect(p.locator("dialog")).not_to_be_visible()

            def release(letter, payload=None, status=200):
                p.evaluate("async args => await releaseReview(args)", {
                    "id": f"receipt-{letter}", "payload": payload or replies[letter], "status": status
                })

            for failed in (False, True):
                select("a")
                close()
                select("b")
                if failed:
                    release("a", {"error": "Old request failed"}, 409)
                else:
                    release("a")
                ok(
                    "Delayed old review " + ("failure" if failed else "success") +
                    " leaves the newer loading dialog untouched",
                    p.get_by_role("heading", name="Checking received files").is_visible(),
                )
                release("b")
                expect(p.get_by_role("heading", name="Apply received files?")).to_be_visible()
                dest = p.locator("#incoming-destination")
                ok("Selected receipt B shows its exact local root including trailing space, link and peer",
                   dest.locator(".exact-path").text_content() == root_b
                   and "trailing 1 space" in dest.locator(".exact-path").get_attribute("title")
                   and "New grant" in dest.text_content() and "New desk" in dest.text_content()
                   and "Old grant" not in dest.text_content())
                ok("Only the selected receipt B's immutable reviewed rows are visible",
                   p.locator("dialog").get_by_text("Reviewed copy B.", exact=True).is_visible()
                   and p.locator("dialog").get_by_text("Reviewed copy A.", exact=True).count()==0)
                expect(p.get_by_role("button", name="Apply received update")).to_be_disabled()
                if not failed and args.axe:
                    p.evaluate(pathlib.Path(args.axe).read_text())
                    report["axeViolations"] = p.evaluate("""async()=> (await axe.run(document,{runOnly:{type:'tag',
                       values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(v=>v.id)""")
                    ok("Incoming destination context has no automated WCAG A/AA violations",
                       not report["axeViolations"])
                close()

            # A response whose identity does not match the selected receipt
            # must not expose a commit control.
            select("a")
            release("a", replies["b"])
            ok("Mismatched response identity fails closed",
               p.get_by_role("heading", name="Couldn’t prepare the update").is_visible()
               and p.get_by_role("button", name="Apply received update").count()==0)
            close()
            # Backend roots are immutable under a grant ID. Simulate a
            # defensive inconsistent local-state response anyway, during
            # loading and after a rendered review.
            p.get_by_role("navigation").get_by_role("button", name="Folder links", exact=True).click()
            def change_root(value):
                grants[1]["root"] = value
                p.evaluate("document.dispatchEvent(new Event('visibilitychange'))")
                expect(p.locator(".profile-row").filter(has_text="New grant").locator(".exact-path")).to_have_text(value)

            select("b")
            change_root("C:\\Inconsistent")
            release("b")
            ok("Same-ID inconsistent root during loading invalidates the old review",
               p.get_by_role("heading", name="Couldn’t prepare the update").is_visible())
            close()
            change_root(root_b)
            select("b")
            release("b")
            expect(p.get_by_role("heading", name="Apply received files?")).to_be_visible()
            change_root("C:\\Other")
            ok("Same-ID inconsistent root after review removes old commit control",
               p.get_by_role("heading", name="Review the update again").is_visible()
               and p.get_by_role("button", name="Apply received update").count()==0)
            close()
            change_root(root_b)
            select("b")
            release("b")
            p.locator("#confirm-commit").check()
            p.get_by_role("button", name="Apply received update").click()
            expect(p.get_by_role("heading", name="Folder update applied")).to_be_visible()
            commits = [c for c in srv.calls if c.get("action") == "commitIncoming"]
            ok("Only explicit selected receipt B consent submits B's plan and grant",
               commits == [{"action": "commitIncoming", "profileId": "grant-b", "planId": "plan-b"}])
            ok("No browser errors or unexpected external requests",
               not report["errors"] and not report["outsideRequests"])
            report["status"] = "PASS"
    finally:
        srv.shutdown()
        srv.server_close()
        (out / "incoming-review-race-results.json").write_text(json.dumps(report, indent=2))
    if report["status"] != "PASS":
        raise SystemExit(1)


if __name__ == "__main__":
    main()
