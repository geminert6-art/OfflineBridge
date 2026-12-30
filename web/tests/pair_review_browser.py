#!/usr/bin/env python3
"""Actual strict invitation review, malformed input rejection, QR bounds."""

import argparse
import contextlib
import json
import pathlib
import tempfile
import time

from playwright.sync_api import expect, sync_playwright
from live_browser import button, close, nav
from resilience_browser import Station, fresh_invite, sha


def pairing_state(page):
    state = page.evaluate(
        "() => fetch('/api/state',{cache:'no-store'}).then(r=>r.json())"
    )
    return state["peers"], state["pairRequests"]


def main(args):
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    binary = pathlib.Path(args.peer).resolve()
    checks = []
    errors = []
    outside = []
    axe = []
    calls = []
    status = "FAIL"
    start = time.monotonic()
    facts = {"launcherSHA256": sha(binary)}

    def ok(label, condition=True):
        assert condition, label
        checks.append(label)
        print("PASS", label, flush=True)

    try:
        with (
            tempfile.TemporaryDirectory(prefix="ob-invite-review-") as tmp,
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
            stations = []
            for k, name in [("a", "Pine"), ("b", "Birch")]:
                st = Station(binary, base / k, name)
                st.launch()
                stack.callback(st.stop)
                p = browser.new_context(
                    viewport={"width": 393, "height": 852}, reduced_motion="reduce"
                ).new_page()
                p.set_default_timeout(15000)
                p.on("pageerror", lambda e: errors.append(str(e)))
                p.on(
                    "request",
                    lambda r: (
                        outside.append(r.url.split("?")[0])
                        if not r.url.startswith(("http://127.0.0.1:", "data:", "blob:"))
                        else None
                    ),
                )
                if k == "a":

                    def count(r):
                        if r.url.endswith("/api/action"):
                            calls.append((r.post_data_json or {}).get("action", ""))

                    p.on("request", count)
                st.open(p)
                stations.append(p)
            a, b = stations
            raw = fresh_invite(b)
            canonical_expected = json.loads(raw)
            qr = b.locator("#qr-code").screenshot(animations="disabled")
            nav(a, "Transfer desk")
            button(a, "Use an invitation").click()
            a.evaluate(
                """()=>{window.__qrDecodeCount=0;const original=window.createImageBitmap.bind(window);window.createImageBitmap=(...args)=>{window.__qrDecodeCount++;return original(...args);};}"""
            )
            oversized = bytearray(qr)
            oversized[16:20] = (5000).to_bytes(4, "big")
            a.locator("#qr-input").set_input_files(
                {
                    "name": "oversized.png",
                    "mimeType": "image/png",
                    "buffer": bytes(oversized),
                }
            )
            expect(a.locator("dialog .form-error")).to_contain_text("4096")
            ok(
                "Oversized PNG header rejected before browser decoder; no pairing request",
                a.evaluate("__qrDecodeCount") == 0
                and pairing_state(a) == ([], [])
                and "pair" not in calls,
            )
            a.locator("#qr-input").set_input_files(
                {"name": "actual-pair.png", "mimeType": "image/png", "buffer": qr}
            )
            expect(a.locator("#join-payload")).not_to_have_value("")
            ok(
                "Actual bounded QR decodes locally without dispatch",
                json.loads(a.locator("#join-payload").input_value())
                == canonical_expected
                and a.evaluate("__qrDecodeCount") == 1
                and "pair" not in calls,
            )
            plain = json.dumps(canonical_expected, separators=(",", ":"))
            malformed = [
                '{"version":1,' + plain[1:],
                '{"Version":1,' + plain[1:],
                '{"unexpected":"synthetic",' + plain[1:],
                plain + " {}",
                plain.replace('"device":{', '"device":{"name":"Duplicate",', 1),
                plain.replace('"device":{', '"device":{"Name":"Alias",', 1),
            ]
            for candidate in malformed:
                a.locator("#join-payload").fill(candidate)
                with a.expect_response(
                    lambda r: (
                        r.url.endswith("/api/action")
                        and (r.request.post_data_json or {}).get("action")
                        == "inspectInvitation"
                    )
                ) as inspected:
                    button(a, "Review invitation").click()
                assert (
                    not inspected.value.ok
                    and inspected.value.request.post_data_json["invitation"]
                    == candidate
                )
                expect(a.locator("dialog .form-error")).not_to_be_empty()
                expect(button(a, "Request pairing")).to_have_count(0)
            facts["malformedInvitationsRejected"] = len(malformed)
            ok(
                "Six malformed duplicate/alias/unknown/trailing raw invitations rejected before consent or outgoing requests",
                pairing_state(a) == ([], [])
                and pairing_state(b) == ([], [])
                and "pair" not in calls,
            )
            a.locator("#join-payload").fill(raw)
            with a.expect_response(
                lambda r: (
                    r.url.endswith("/api/action")
                    and (r.request.post_data_json or {}).get("action")
                    == "inspectInvitation"
                    and r.ok
                )
            ) as reviewed:
                button(a, "Review invitation").click()
            assert reviewed.value.request.post_data_json["invitation"] == raw
            canonical = reviewed.value.json()["invitation"]
            a.get_by_role(
                "heading", name="Review inviting device", exact=True
            ).wait_for()
            expect(button(a, "Request pairing")).to_be_disabled()
            expect(
                a.get_by_text(canonical["device"]["name"], exact=True)
            ).to_be_visible()
            expect(a.get_by_text(canonical["address"], exact=True)).to_be_visible()
            expect(a.get_by_text("Expires (local time)", exact=True)).to_be_visible()
            assert (
                a.locator("#inviter-fingerprint").inner_text().replace(" ", "")
                == canonical["device"]["id"]
            )
            ok(
                "Valid raw review displays full identity/address/expiry with no peer state change",
                pairing_state(a) == ([], [])
                and pairing_state(b) == ([], [])
                and "pair" not in calls,
            )
            a.screenshot(
                path=str(out / "live-invitation-review.png"), animations="disabled"
            )
            if args.axe:
                a.evaluate(pathlib.Path(args.axe).read_text())
                axe.extend(
                    a.evaluate(
                        """async()=> (await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(v=>({id:v.id,impact:v.impact,nodes:v.nodes.map(n=>n.target)}))"""
                    )
                )
                ok(
                    "Fingerprint review zero automated A/AA findings at mobile size",
                    not axe,
                )
            a.locator("#confirm-inviter-fingerprint").check()
            a.evaluate(
                """expiry=>{window.__realNow=Date.now;Date.now=()=>Date.parse(expiry)+10;}""",
                canonical["expiresAt"],
            )
            try:
                button(a, "Request pairing").click()
                expect(a.locator("dialog .form-error")).to_contain_text("expired")
                ok(
                    "Simulated elapsed expiry after review prevents pair request",
                    pairing_state(a) == ([], []) and "pair" not in calls,
                )
            finally:
                a.evaluate("Date.now=window.__realNow")
            button(a, "Cancel").click()
            expect(a.locator("dialog")).not_to_be_visible()
            button(a, "Use an invitation").click()
            expect(a.locator("#join-payload")).to_have_value("")
            ok("Cancel discards review; reopening requires fresh input")
            a.locator("#qr-input").set_input_files(
                {"name": "actual-pair.png", "mimeType": "image/png", "buffer": qr}
            )
            expect(a.locator("#join-payload")).not_to_have_value("")
            with a.expect_response(
                lambda r: (
                    r.url.endswith("/api/action")
                    and (r.request.post_data_json or {}).get("action")
                    == "inspectInvitation"
                    and r.ok
                )
            ) as review2:
                button(a, "Review invitation").click()
            canonical2 = review2.value.json()["invitation"]
            expect(button(a, "Request pairing")).to_be_disabled()
            a.locator("#confirm-inviter-fingerprint").check()
            with a.expect_response(
                lambda r: (
                    r.url.endswith("/api/action")
                    and (r.request.post_data_json or {}).get("action") == "pair"
                    and r.ok
                )
            ) as paired:
                button(a, "Request pairing").click()
            ok(
                "Explicit inviter recognition sends exact inspected canonical object",
                paired.value.request.post_data_json["invitation"] == canonical2
                and calls.count("pair") == 1,
            )
            button(b, "Review request").click()
            expect(button(b, "Trust device")).to_be_disabled()
            b.locator("#confirm-fingerprint").check()
            button(b, "Trust device").click()
            a.get_by_text(
                "Pairing complete. This device is now trusted.", exact=True
            ).wait_for(timeout=20000)
            ok(
                "Separate receiver fingerprint approval remains required; legitimate QR pairing completes",
                bool(pairing_state(a)[0]) and bool(pairing_state(b)[0]),
            )
            close(a)
            ok(
                "No page errors or external browser requests",
                not errors and not outside,
            )
            status = "PASS"
    finally:
        (out / "pair-review-results.json").write_text(
            json.dumps(
                {
                    "kind": "actual two-peer loopback + Chromium; generated local invitations and QR image",
                    "status": status,
                    "seconds": round(time.monotonic() - start, 2),
                    "checks": checks,
                    "evidence": facts,
                    "pageErrors": errors,
                    "outsideRequests": outside,
                    "axeViolations": axe,
                },
                indent=2,
            )
        )


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    for arg in ["peer", "chrome", "output"]:
        p.add_argument("--" + arg, required=True)
    p.add_argument("--axe")
    main(p.parse_args())
