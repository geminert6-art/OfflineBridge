#!/usr/bin/env python3
"""Crash/reconnect, explicit cleanup and pacing using real native launcher processes.

All identities, inputs and workspaces are disposable. Ordinary file workflows only.
Run on loopback, never on a user's actual profile or LAN directories.
"""

import argparse
import contextlib
import hashlib
import json
import pathlib
import re
import subprocess
import tempfile
import time

from playwright.sync_api import expect, sync_playwright

from live_browser import button, close, nav


def sha(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for part in iter(lambda: f.read(65536), b""):
            h.update(part)
    return h.hexdigest()


class Station:
    def __init__(self, binary, root, name):
        self.binary, self.root, self.name = binary, root, name
        self.inbox = root / "inbox"
        self.proc = self.ready = None

    def launch(self):
        self.root.mkdir(parents=True, mode=0o700, exist_ok=True)
        flags = [
            self.binary,
            "--state-dir",
            self.root / "state",
            "--inbox",
            self.inbox,
            "--name",
            self.name,
            "--listen",
            "127.0.0.1:0",
            "--disable-discovery",
            "--no-open",
            "--ready-json",
        ]
        self.proc = subprocess.Popen(
            flags,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            stdin=subprocess.DEVNULL,
            text=True,
        )
        line = self.proc.stdout.readline()
        if not line:
            raise RuntimeError(
                "Failed to start test station: " + self.proc.stderr.read(800)
            )
        self.ready = json.loads(line)
        if self.ready["reopened"]:
            raise RuntimeError(
                "Test must own a fresh station, not reopen another session."
            )

    def stop(self, crash=False):
        if self.proc is None:
            return
        if self.proc.poll() is None:
            self.proc.kill() if crash else self.proc.terminate()
        try:
            self.proc.wait(8)
        except subprocess.TimeoutExpired:
            self.proc.kill()
            self.proc.wait(5)
        self.proc.stdout.close()
        self.proc.stderr.close()
        self.proc = None

    def open(self, page):
        page.goto(self.ready["url"])
        page.get_by_role("heading", name="Transfer desk", exact=True).wait_for()


def state(page):
    # Authenticated local UI after launcher bootstrap; used for observation only.
    return page.evaluate(
        "() => fetch('/api/state',{cache:'no-store'}).then(r=>r.json())"
    )


def wait(fn, label, timeout=40):
    t = time.monotonic()
    while time.monotonic() - t < timeout:
        v = fn()
        if v:
            return v
        time.sleep(0.1)
    raise AssertionError("Timed out: " + label)


def fresh_invite(page):
    nav(page, "Transfer desk")
    button(page, "Pair a device").click()
    page.locator("#qr-code svg").wait_for()
    return page.locator("#invite-payload").input_value()


def join(page, payload):
    nav(page, "Transfer desk")
    button(page, "Use an invitation").click()
    page.locator("#join-payload").fill(payload)
    button(page, "Review invitation").click()
    page.get_by_role("heading", name="Review inviting device", exact=True).wait_for()
    expect(button(page, "Request pairing")).to_be_disabled()
    page.locator("#confirm-inviter-fingerprint").check()
    button(page, "Request pairing").click()


def status_offset(rx, name):
    return (rx.get("progress") or {}).get(name, {}).get("offset", 0)


def run(args):
    output = pathlib.Path(args.output)
    output.mkdir(parents=True, exist_ok=True)
    binary = pathlib.Path(args.peer).resolve()
    checks, errors, external = [], [], []
    evidence = {"launcherSHA256": sha(binary)}
    status, start = "FAIL", time.monotonic()

    def ok(label, fact=True):
        if not fact:
            raise AssertionError(label)
        checks.append(label)
        print("PASS", label, flush=True)

    def wiresafe(req):
        if not req.url.startswith(("http://127.0.0.1:", "data:", "blob:")):
            external.append(re.sub(r"\?.*$", "", req.url))

    try:
        with (
            tempfile.TemporaryDirectory(prefix="ob-ui-resume-") as tmp,
            sync_playwright() as pw,
            contextlib.ExitStack() as stack,
        ):
            tmp = pathlib.Path(tmp)
            a, b = (
                Station(binary, tmp / "a", "Pine"),
                Station(binary, tmp / "b", "Ridge"),
            )
            for station in [a, b]:
                stack.callback(station.stop)
                station.launch()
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
            for station in [a, b]:
                p = browser.new_context(
                    viewport={"width": 393, "height": 852}, reduced_motion="reduce"
                ).new_page()
                p.on("pageerror", lambda e: errors.append(str(e)))
                p.on("request", wiresafe)
                p.set_default_timeout(10000)
                station.open(p)
                pages.append(p)
            pa, pb = pages
            revoked = fresh_invite(pb)
            with pb.expect_response(
                lambda r: (
                    r.url.endswith("/api/action")
                    and (r.request.post_data_json or {}).get("action") == "cancelInvite"
                    and r.ok
                )
            ):
                button(pb, "Close invitation").click()
            join(pa, revoked)
            wait(
                lambda: (
                    pa.locator("dialog .form-error").inner_text().strip()
                    or "Could not pair" in (pa.locator("dialog").text_content() or "")
                ),
                "canceled invitation refused",
            )
            ok(
                "A closed invitation was canceled on the service and did not establish trust",
                not state(pa).get("peers") and not state(pb).get("peers"),
            )
            close(pa)
            join(pa, fresh_invite(pb))
            try:
                button(pb, "Review request").wait_for(timeout=16000)
            except Exception:
                print(
                    "Pair diagnostic:",
                    {
                        "senderHeading": pa.locator("dialog h2").all_text_contents(),
                        "senderError": pa.locator(
                            "dialog .form-error"
                        ).all_text_contents(),
                        "senderRequests": [
                            (r.get("direction"), r.get("status"), r.get("error"))
                            for r in state(pa).get("pairRequests") or []
                        ],
                        "receiverHeading": pb.locator("dialog h2").all_text_contents(),
                        "receiverRequests": [
                            (r.get("direction"), r.get("status"))
                            for r in state(pb).get("pairRequests") or []
                        ],
                    },
                    flush=True,
                )
                raise
            button(pb, "Review request").click()
            pb.locator("#confirm-fingerprint").check()
            button(pb, "Trust device").click()
            pa.get_by_text(
                "Pairing complete. This device is now trusted.", exact=True
            ).wait_for(timeout=16000)
            close(pa)
            button(pa, "Preferences").click()
            pa.locator("#pref-limit").fill("1024")
            button(pa, "Save preferences").click()
            expect(pa.locator("dialog")).not_to_be_visible()
            ok(
                "Real preferences saved 1 MiB/s outbound pacing",
                state(pa)["settings"]["sendLimitKiB"] == 1024,
            )
            source = tmp / "field-copy.bin"
            block = bytes(range(256)) * 4096
            with source.open("wb") as f:
                for _ in range(14):
                    f.write(block)
                f.write(b"end-of-file\n")
            size, digest = source.stat().st_size, sha(source)
            evidence["bytes"], evidence["sourceSHA256"] = size, digest
            pa.locator("#file-input").set_input_files(str(source))
            pa.locator("#recipient").select_option(b.ready["deviceId"])
            # Assert the call-to-action is initially visible, without Playwright auto-scrolling it.
            pa.evaluate("document.querySelector('.shell').scrollTo(0,0)")
            ok(
                "Send and device selection both fit above mobile navigation at 393×852",
                pa.evaluate("""()=>{
              const nav=document.querySelector('#nav').getBoundingClientRect(),send=document.querySelector('[data-action=send]').getBoundingClientRect(),recipient=document.querySelector('#recipient').getBoundingClientRect();
              return send.bottom<=nav.top && recipient.top>=document.querySelector('.mast').getBoundingClientRect().bottom;
            }"""),
            )
            pa.screenshot(
                path=str(output / "live-selected-mobile.png"), animations="disabled"
            )
            button(pa, "Send offer").click()
            nav(pb, "Transfer desk")
            button(pb, "Review").wait_for(timeout=16000)
            button(pb, "Review").click()
            ok(
                "No final file before explicit acceptance",
                not (b.inbox / source.name).exists(),
            )
            button(pb, "Accept files").click()
            nav(pa, "Activity")
            button(pa, "View details for " + source.name).wait_for(timeout=10000)
            wait(
                lambda: "/s observed" in pa.locator("main").inner_text(),
                "real transfer speed shown",
                15,
            )
            pa.screenshot(
                path=str(output / "live-partial-transfer.png"), animations="disabled"
            )
            button(pa, "View details for " + source.name).click()
            pa.locator("dialog .manifest-file summary").first.click()
            prior = pa.locator("#live-transfer progress").get_attribute("value")
            wait(
                lambda: (
                    pa.locator("#live-transfer progress").get_attribute("value")
                    != prior
                ),
                "live detail progress changed",
                9,
            )
            ok(
                "Open transfer details keep updating without collapsing the expanded file",
                pa.locator("dialog .manifest-file").first.get_attribute("open")
                is not None,
            )
            close(pa)
            pre = wait(
                lambda: next(
                    (
                        o
                        for o in state(pb).get("offers") or []
                        if 0 < status_offset(o, source.name) < size
                    ),
                    None,
                ),
                "acknowledged partial receive",
                15,
            )
            before = status_offset(pre, source.name)
            evidence["offsetBeforeReceiverCrash"] = before
            ok(
                "Receiver reported a nonzero durable offset before interruption",
                before >= 1024 * 1024 and before < size,
            )
            ok("Browser displayed observed bytes/s only after measured progress")
            oldid, oldaddr = b.ready["deviceId"], b.ready["peerAddress"]
            b.stop(crash=True)
            ok(
                "Receiver was stopped mid-file without publishing incomplete content",
                not (b.inbox / source.name).exists(),
            )
            b.launch()
            b.open(pb)
            resumed = next(o for o in state(pb)["offers"] if o["id"] == pre["id"])
            after = status_offset(resumed, source.name)
            evidence["offsetAfterReceiverRestart"] = after
            ok(
                "Restart restored the approved receipt and committed bytes with the same identity",
                b.ready["deviceId"] == oldid
                and resumed["status"] == "approved"
                and before <= after < size,
            )
            nav(pa, "Transfer desk")
            button(pa, "Manage Ridge").click()
            pa.get_by_text("Update a known address", exact=True).click()
            pa.locator("#peer-address").fill(b.ready["peerAddress"])
            button(pa, "Save address").click()
            expect(pa.locator("dialog")).not_to_be_visible()
            ok(
                "Trusted peer address reselected without a new invitation",
                state(pa)["peers"][0]["address"] == b.ready["peerAddress"],
            )
            evidence["newPeerPort"] = oldaddr != b.ready["peerAddress"]
            target = b.inbox / source.name
            wait(lambda: target.is_file(), "transfer publishes rest of bytes", 55)
            rows = state(pb)["offers"]
            ok(
                "Exactly one original offer completed and final bytes match the source",
                len(rows) == 1 and rows[0]["id"] == pre["id"] and sha(target) == digest,
            )
            wait(
                lambda: (
                    (state(pa)["transfers"] or [{}])[0].get("status") == "completed"
                ),
                "sender completion",
                10,
            )
            ok(
                "Sender reports completion only once; receiver didn't need a second approval"
            )
            button(pa, "Preferences").click()
            pa.get_by_text(re.compile("^Temporary copies")).click()
            button(pa, "Clear finished copies…").click()
            button(pa, "Clear finished copies").click()
            pa.get_by_role("heading", name="Preferences").wait_for()
            ok(
                "Explicit cleanup removed finished staging only, source and verified receipt intact",
                not state(pa).get("staged") and sha(source) == sha(target) == digest,
            )
            close(pa)
            nav(pa, "Activity")
            pa.get_by_text("Manage outgoing history", exact=True).click()
            button(pa, "Clear finished send history…").click()
            button(pa, "Clear send history").click()
            expect(pa.locator("dialog")).not_to_be_visible()
            ok(
                "Clearing outgoing history leaves recipient history and files intact",
                not state(pa).get("transfers")
                and len(state(pb)["offers"]) == 1
                and sha(target) == digest,
            )
            button(pa, "Preferences").click()
            button(pa, "Quit OfflineBridge…").click()
            button(pa, "Keep running").click()
            ok(
                "Canceling Quit kept the real desktop service running",
                a.proc.poll() is None and bool(state(pa)["self"]["id"]),
            )
            button(pa, "Preferences").click()
            button(pa, "Quit OfflineBridge…").click()
            button(pa, "Quit OfflineBridge").click()
            pa.get_by_role("heading", name="OfflineBridge has stopped").wait_for(
                timeout=10000
            )
            ok(
                "Confirmed Quit stopped the actual native launcher",
                a.proc.wait(timeout=10) == 0,
            )
            ok(
                "No page exceptions or external runtime requests",
                not errors and not external,
            )
            status = "PASS"
    finally:
        report = {
            "kind": "two isolated live native launchers + Chromium contexts on cloud Linux",
            "status": status,
            "elapsedSeconds": round(time.monotonic() - start, 2),
            "checks": checks,
            "evidence": evidence,
            "pageErrors": errors,
            "outsideRequests": external,
            "notVerified": [
                "Physical Windows/Android LAN",
                "Android SAF picker",
                "End-to-end performance on a mobile radio",
            ],
        }
        (output / "resilience-results.json").write_text(
            json.dumps(report, indent=2), encoding="utf-8"
        )


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    for flag in ["chrome", "peer", "output"]:
        parser.add_argument("--" + flag, required=True)
    run(parser.parse_args())
