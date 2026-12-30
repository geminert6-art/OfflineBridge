#!/usr/bin/env python3
"""Real UI / synthetic API browser harness. NOT evidence of real LAN transport."""

import argparse
import re
import datetime as dt
import hashlib
import http.server
import json
import pathlib
import threading
import urllib.parse
from playwright.sync_api import sync_playwright, expect

ASSETS = pathlib.Path(__file__).resolve().parents[1] / "assets"
OWN = hashlib.sha256(b"fixture-1").hexdigest()
PEER = hashlib.sha256(b"fixture-2").hexdigest()


def now(seconds=0):
    return (
        (dt.datetime.now(dt.timezone.utc) + dt.timedelta(seconds=seconds))
        .isoformat()
        .replace("+00:00", "Z")
    )


def inv(id=OWN, name="Desk station"):
    return {
        "version": 1,
        "device": {"id": id, "name": name},
        "address": "192.168.18.42:49102",
        "token": "X" * 43,
        "expiresAt": now(120),
    }


def fixture():
    return {
        "version": "1.0.0-rc.1",
        "platform": "windows",
        "self": {
            "id": OWN,
            "name": "Desk station",
            "address": "192.168.18.42:49102",
            "addresses": ["192.168.18.42:49102"],
            "status": "ready",
        },
        "peers": [],
        "nearby": [],
        "pairRequests": [],
        "offers": [],
        "transfers": [],
        "profiles": [],
        "settings": {
            "deviceName": "Desk station",
            "discovery": True,
            "receiveRoot": "C:\\Bridge\\Inbox",
            "theme": "light",
        },
        "capabilities": {"version": "1.0.0-rc.1", "folderSync": True},
    }


class Harness(http.server.ThreadingHTTPServer):
    daemon_threads = True
    allow_reuse_address = True

    def __init__(self):
        super().__init__(("127.0.0.1", 0), Handler)
        self.s = fixture()
        self.calls = []
        self.stage = {}
        self.fail = False


class Handler(http.server.SimpleHTTPRequestHandler):
    def __init__(self, *a, **kw):
        super().__init__(*a, directory=str(ASSETS), **kw)

    def log_message(self, *a):
        pass

    def end_headers(self):
        self.send_header(
            "Content-Security-Policy",
            "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; form-action 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
        )
        self.send_header("Cache-Control", "no-store")
        super().end_headers()

    def obj(self, status, data):
        b = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def do_GET(self):
        if self.path.split("?")[0] == "/api/state":
            return (
                self.obj(503, {"error": "QC test: local service unavailable"})
                if self.server.fail
                else self.obj(200, self.server.s)
            )
        return super().do_GET()

    def do_POST(self):
        srv = self.server
        s = srv.s
        length = int(self.headers.get("Content-Length", "0"))
        b = self.rfile.read(length)
        if self.path.startswith("/api/stage?"):
            q = dict(urllib.parse.parse_qsl(urllib.parse.urlsplit(self.path).query))
            assert int(q["size"]) == len(b)
            id = "s" + str(len(srv.stage) + 1)
            srv.stage[id] = {
                "id": id,
                "path": q["name"],
                "size": len(b),
                "sha256": hashlib.sha256(b).hexdigest(),
            }
            return self.obj(201, srv.stage[id])
        if self.path != "/api/action":
            return self.obj(404, {"error": "unknown endpoint"})
        d = json.loads(b)
        act = d["action"]
        srv.calls.append(d)
        r = {"ok": True}
        if act == "createInvite":
            r = {"invitation": inv(name="Desk station 雪")}
        elif act == "inspectInvitation":
            r = {"invitation": json.loads(d["invitation"])}
        elif act == "pair":
            s["pairRequests"].append(
                {
                    "id": PEER,
                    "name": "Field kit",
                    "direction": "outgoing",
                    "status": "pending",
                }
            )
        elif act == "approvePair":
            s["pairRequests"] = []
            s["peers"] = [
                {
                    "id": PEER,
                    "name": "Field kit",
                    "trusted": True,
                    "online": True,
                    "address": "192.168.18.2:41234",
                }
            ]
        elif act == "send":
            s["transfers"].append(
                {
                    "id": "tx-fixture",
                    "peerId": d["peerId"],
                    "direction": "outgoing",
                    "status": "waiting",
                    "files": [srv.stage[k] for k in d["files"]],
                    "updatedAt": now(),
                }
            )
            r = {"id": "tx-fixture", "status": "queued"}
        elif act == "accept":
            next(o for o in s["offers"] if o["id"] == d["id"])["status"] = "approved"
        elif act == "startLocalRecovery":
            r = {
                "id": "fixture-local-recovery",
                "folder": "Android private mirror"
                if s.get("platform") == "android"
                else d.get("root"),
                "linkedFolder": False,
                "autoMayShare": False,
                "expiresAt": "2090-01-01T00:00:00Z",
            }
        elif act == "closeLocalRecovery":
            r = {"ok": True}
        elif act == "historyPaths":
            records = [
                r
                for r in getattr(srv, "historyFixture", [])
                if d.get("query", "").casefold() in r["path"].casefold()
            ]
            remaining = [r for r in records if r["path"] > d.get("after", "")]
            chosen = remaining[: d.get("limit", 20)]
            r = {
                "paths": chosen,
                "total": len(records),
                "more": len(remaining) > len(chosen),
                "nextAfter": chosen[-1]["path"] if chosen else "",
                "skipped": 0,
            }
        elif act == "listVersions":
            r = {"versions": []}
        elif act == "addProfile":
            s["profiles"].append(
                {
                    "id": "profile-one",
                    "name": d["name"],
                    "root": d["root"],
                    "peerId": d["peerId"],
                    "enabled": True,
                }
            )
        elif act == "previewSync":
            r = {
                "planId": "plan-test",
                "profileId": "profile-one",
                "actions": [
                    {
                        "path": "essay.md",
                        "kind": "conflict",
                        "reason": "Both versions changed",
                    },
                    {"path": "stubs.txt", "kind": "send", "reason": "New local file"},
                ],
            }
        elif act == "applySync":
            r = {"status": "reviewed", "outgoing": 1, "incoming": 1}
        elif act == "settings":
            s["settings"].update({k: v for k, v in d.items() if k != "action"})
            s["self"]["name"] = d["deviceName"]
        elif act == "chooseFolder":
            r = {"path": "C:\\FieldNotes"}
        return self.obj(200, r)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--chrome", required=True)
    ap.add_argument("--output", required=True)
    ap.add_argument("--axe")
    args = ap.parse_args()
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    srv = Harness()
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    url = "http://127.0.0.1:%d" % srv.server_port
    checks = []
    console = []
    external = []
    ax = []
    audits = []
    runstatus = "FAIL"

    def yes(label, cond=True):
        if not cond:
            raise AssertionError(label)
        checks.append(label)
        print("PASS", label, flush=True)

    def audit(page, name):
        if not args.axe:
            return
        if not page.evaluate("!!window.axe"):
            page.evaluate(pathlib.Path(args.axe).read_text())
        scan = page.evaluate(
            "async()=>{const r=await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}});return {passes:r.passes.length,incomplete:r.incomplete.map(v=>v.id),violations:r.violations.map(v=>({id:v.id,impact:v.impact,description:v.description,nodes:v.nodes.map(n=>n.target)}))}}"
        )
        audits.append(
            {"view": name, "passes": scan["passes"], "manual": scan["incomplete"]}
        )
        ax.extend(dict(x, view=name) for x in scan["violations"])

    def snap(page, name):
        page.screenshot(path=str(out / name), full_page=True, animations="disabled")

    def btn(p, label):
        return p.get_by_role("button", name=label, exact=True)

    try:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(
                executable_path=args.chrome,
                headless=True,
                args=["--no-sandbox", "--disable-dev-shm-usage"],
            )
            ctx = browser.new_context(
                viewport={"width": 1440, "height": 960},
                color_scheme="light",
                reduced_motion="reduce",
            )
            p = ctx.new_page()
            p.on("pageerror", lambda e: console.append(str(e)))
            p.on(
                "request",
                lambda r: (
                    external.append(r.url)
                    if not r.url.startswith(url + "/")
                    and not r.url.startswith(("data:", "blob:"))
                    else None
                ),
            )
            p.goto(url)
            p.get_by_role("heading", level=1, name="Transfer desk").wait_for()
            yes("Desktop workspace rendered")
            snap(p, "desk-desktop-fixture.png")
            audit(p, "desktop")
            btn(p, "Pair a device").click()
            p.locator("#qr-code svg").wait_for()
            yes("Locally generated invitation QR rendered")
            p.locator("#qr-code").screenshot(path=str(out / "invite-qr-fixture.png"))
            snap(p, "invite-desktop-fixture.png")
            audit(p, "invite")
            p.keyboard.press("Escape")
            yes("Escape dismisses native modal", not p.locator("dialog").is_visible())
            yes(
                "Dialog launcher regains keyboard focus",
                p.evaluate("document.activeElement?.dataset.action") == "show-invite",
            )
            btn(p, "Use an invitation").click()
            audit(p, "join")
            p.locator("#qr-input").set_input_files(str(out / "invite-qr-fixture.png"))
            expect(p.locator("#join-payload")).to_have_value(re.compile(r".+"))
            payload = json.loads(p.locator("#join-payload").input_value())
            yes(
                "QR decoded locally and Unicode device identity round-trips",
                payload["device"]["name"] == "Desk station 雪",
            )
            p.locator("#join-payload").fill(json.dumps(inv(PEER, "Field kit")))
            btn(p, "Review invitation").click()
            p.get_by_role(
                "heading", name="Review inviting device", exact=True
            ).wait_for()
            expect(btn(p, "Request pairing")).to_be_disabled()
            p.locator("#confirm-inviter-fingerprint").check()
            btn(p, "Request pairing").click()
            p.get_by_role("heading", name="Check both devices").wait_for()
            yes("Pasted invitation submitted")
            p.keyboard.press("Escape")
            srv.s["pairRequests"] = [
                {
                    "id": PEER,
                    "name": "Field kit",
                    "direction": "incoming",
                    "status": "pending",
                    "address": "192.168.18.2:41234",
                }
            ]
            btn(p, "Review").wait_for(timeout=6000)
            btn(p, "Review").click()
            audit(p, "trust")
            yes(
                "Trust is disabled until explicit check",
                btn(p, "Trust device").is_disabled(),
            )
            p.locator("#confirm-fingerprint").check()
            btn(p, "Trust device").click()
            p.get_by_text("Your devices, linked.", exact=True).wait_for()
            yes("Approved identity becomes trusted")
            payload = b"Data selected by user only\n" + bytes(range(255))
            p.locator("#file-input").set_input_files(
                {"name": "notes.txt", "mimeType": "text/plain", "buffer": payload}
            )
            p.locator("#recipient").select_option(PEER)
            audit(p, "send-queue")
            btn(p, "Send offer").click()
            expect(p.locator("#recipient")).to_have_count(0)
            yes(
                "User-selected bytes reached local staging unchanged",
                next(iter(srv.stage.values()))["sha256"]
                == hashlib.sha256(payload).hexdigest(),
            )
            p.get_by_role("navigation").get_by_role("button", name="Activity").click()
            p.get_by_text("notes.txt", exact=True).wait_for()
            yes("Transfer appears in real Activity UI")
            snap(p, "activity-fixture.png")
            audit(p, "activity")
            p.get_by_role("navigation").get_by_role(
                "button", name="Transfer desk"
            ).click()
            srv.s["offers"] = [
                {
                    "id": "rx",
                    "peerId": PEER,
                    "status": "pending",
                    "files": [{"path": "<draft & notes>", "size": 2}],
                    "progress": {},
                    "createdAt": now(),
                }
            ]
            btn(p, "Review").wait_for(timeout=6000)
            btn(p, "Review").click()
            expect(p.locator(".manifest-name").first).to_have_text("<draft & notes>")
            audit(p, "offer")
            yes(
                "Untrusted filename rendered as inert text",
                p.locator("dialog img").count() == 0,
            )
            btn(p, "Accept files").click()
            expect(p.locator("dialog")).not_to_be_visible()
            yes(
                "Explicit offer approval posted",
                srv.s["offers"][0]["status"] == "approved",
            )
            p.get_by_role("navigation").get_by_role(
                "button", name="Folder links"
            ).click()
            btn(p, "New link").click()
            p.locator("#profile-name").fill("Field notes")
            btn(p, "Choose local folder…").click()
            p.locator("#profile-grant").check()
            btn(p, "Create folder link").click()
            p.get_by_text("Field notes", exact=True).wait_for()
            btn(p, "Preview").click()
            p.get_by_role("heading", name="Review folder changes").wait_for()
            audit(p, "sync-preview")
            yes(
                "Conflict preview cannot apply until reviewed",
                btn(p, "Apply preview").is_disabled(),
            )
            p.locator("#confirm-plan").check()
            btn(p, "Apply preview").click()
            p.get_by_role("heading", name="Changes queued for review").wait_for()
            btn(p, "Done").click()
            yes(
                "Only explicit preview ID submitted",
                any(i.get("planId") == "plan-test" for i in srv.calls),
            )
            btn(p, "Preferences").click()
            audit(p, "settings")
            p.locator("#pref-name").fill("Road station")
            p.locator("#pref-theme").select_option("dark")
            btn(p, "Save preferences").click()
            expect(p.locator("html")).to_have_attribute("data-theme", "dark")
            yes("Saved theme and name rendered")
            p.get_by_role("navigation").get_by_role(
                "button", name="Transfer desk"
            ).click()
            snap(p, "desk-dark-fixture.png")
            for width, height in [(393, 852), (320, 640), (720, 360), (1024, 768)]:
                p.set_viewport_size({"width": width, "height": height})
                p.wait_for_timeout(100)
                overflow = p.evaluate(
                    "({doc:document.documentElement.scrollWidth,w:innerWidth})"
                )
                yes(
                    "No horizontal overflow at %d×%d" % (width, height),
                    overflow["doc"] <= overflow["w"] + 1,
                )
                if width == 393:
                    snap(p, "desk-mobile-dark-fixture.png")
                    audit(p, "mobile-dark")
            srv.s = fixture()
            srv.s["platform"] = "android"
            p.reload()
            p.set_viewport_size({"width": 393, "height": 852})
            p.get_by_text("Open a private line.", exact=True).wait_for()
            snap(p, "desk-mobile-fixture.png")
            yes(
                "Mobile navigation occupies its own space",
                p.evaluate(
                    "document.querySelector('.shell').getBoundingClientRect().bottom <= document.querySelector('#nav').getBoundingClientRect().top+1"
                ),
            )
            audit(p, "mobile")
            srv.fail = True
            p.get_by_text("Local service unavailable.", exact=True).wait_for(
                timeout=10000
            )
            yes("Service failure is explicit")
            srv.fail = False
            btn(p, "Reconnect").click()
            expect(p.locator("#service-banner")).to_have_text("")
            yes("Recovery refresh restores workspace")
            yes("No browser exceptions", not console)
            yes("No external runtime requests", not external)
            runstatus = "FAIL" if ax else "PASS"
            browser.close()
    finally:
        srv.shutdown()
        srv.server_close()
        report = {
            "kind": "synthetic-api browser QA, not real LAN evidence",
            "status": runstatus,
            "accessibilityAudits": audits,
            "checks": checks,
            "consoleExceptions": console,
            "outsideRequests": external,
            "axeViolations": ax,
        }
        (out / "ui-fixture-results.json").write_text(
            json.dumps(report, indent=2), encoding="utf-8"
        )
    if ax:
        print("ACCESSIBILITY findings:", json.dumps(ax, indent=2))
        raise SystemExit(3)
    print(len(checks), "passed.")


if __name__ == "__main__":
    main()
