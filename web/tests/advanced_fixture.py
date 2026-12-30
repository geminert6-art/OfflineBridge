#!/usr/bin/env python3
"""Additional UI coverage with explicitly simulated native responses (not Android OS evidence)."""

import argparse
import contextlib
import json
import pathlib
import threading

from playwright.sync_api import expect, sync_playwright

from browser_flows import Harness, PEER, fixture


BRIDGE = """(() => {
  const n={linked:false,granted:false,enabled:false,count:2,camera:false,calls:[]};
  window.uiFixtureNative=n;
  const ok=x=>({ok:true,status:'ready',message:'',...x});
  function method(name,fn){return async()=>{n.calls.push(name);return fn();}}
  window.OfflineBridgeAndroid={
    sharedStatus:method('sharedStatus',()=>ok({count:n.count})),
    discardShared:method('discardShared',()=>{n.count=0;return ok({message:'Dismissed.'});}),
    syncFolderStatus:method('syncFolderStatus',()=>ok({linked:n.linked,granted:n.granted,label:n.linked?'Selected local folder':'No folder selected',historyAvailable:n.granted})),
    canCapturePhoto:method('canCapturePhoto',()=>ok({available:n.camera})),
    backgroundStatus:method('backgroundStatus',()=>ok({enabled:n.enabled})),
    openNativeMode:method('openNativeMode',()=>ok({status:'cancelled',message:'Switch canceled.'})),
    enableBackground:method('enableBackground',()=>{n.enabled=true;return ok({enabled:true,message:'Background mode is on.'});}),
    disableBackground:method('disableBackground',()=>{n.enabled=false;return ok({enabled:false,message:'Background mode is off.'});}),
    chooseSyncFolder:method('chooseSyncFolder',()=>{n.linked=n.granted=true;return ok({message:'Folder connected.'});}),
    forgetSyncFolder:method('forgetSyncFolder',()=>{n.granted=false;return ok({message:'Folder grant revoked.'});}),
    importSyncFolder:method('importSyncFolder',()=>({ok:false,status:'partial',copied:2,updated:1,mirrorNewer:1,skipped:3,conflicts:1,failed:1,bytes:4096,message:'One provider file could not be copied.'})),
    exportSyncFolder:method('exportSyncFolder',()=>ok({status:'complete',copied:1,skipped:1,conflicts:0,failed:0,bytes:16})),
    exportMirrorHistory:method('exportMirrorHistory',()=>ok({status:'complete',copied:1,skipped:0,conflicts:0,failed:0,bytes:6})),
    exportInbox:method('exportInbox',()=>ok({status:'complete',copied:1,skipped:0,conflicts:0,failed:0,bytes:6}))
  };
})();"""


def main(args):
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    srv = Harness()
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    url = "http://127.0.0.1:%d" % srv.server_port
    evidence = {
        "kind": "synthetic API and simulated native bridge; not a native-device test",
        "status": "FAIL",
        "checks": [],
        "axe": [],
        "violations": [],
        "external": [],
        "errors": [],
    }

    def ok(label, cond=True):
        if not cond:
            raise AssertionError(label)
        evidence["checks"].append(label)
        print("PASS", label, flush=True)

    def audit(p, view):
        if not args.axe:
            return
        if not p.evaluate("!!window.axe"):
            p.evaluate(pathlib.Path(args.axe).read_text())
        d = p.evaluate(
            "async()=>{const r=await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}});return {passes:r.passes.length,manual:r.incomplete.map(x=>x.id),violations:r.violations.map(x=>({id:x.id,nodes:x.nodes.map(n=>n.target)}))}}"
        )
        evidence["axe"].append(
            {"view": view, "passes": d["passes"], "manual": d["manual"]}
        )
        evidence["violations"].extend(dict(x, view=view) for x in d["violations"])

    def btn(p, n):
        return p.get_by_role("button", name=n, exact=True)

    def nav(p, n):
        p.get_by_role("navigation").get_by_role("button", name=n, exact=True).click()

    def observe(p):
        p.on("pageerror", lambda e: evidence["errors"].append(str(e)))
        p.on(
            "request",
            lambda r: (
                evidence["external"].append(r.url.split("?")[0])
                if not r.url.startswith((url + "/", "data:", "blob:"))
                else None
            ),
        )

    try:
        with (
            sync_playwright() as pw,
            contextlib.closing(
                pw.chromium.launch(
                    executable_path=str(pathlib.Path(args.chrome).resolve()),
                    headless=True,
                    args=["--no-sandbox", "--disable-dev-shm-usage"],
                )
            ) as browser,
        ):
            srv.s["peers"] = [
                {
                    "id": PEER,
                    "name": "Field kit",
                    "address": "192.168.18.2:41234",
                    "trusted": True,
                }
            ]
            p = browser.new_context(
                viewport={"width": 1100, "height": 820}, reduced_motion="reduce"
            ).new_page()
            observe(p)
            p.goto(url)
            p.get_by_role("heading", name="Transfer desk", exact=True).wait_for()
            p.locator("#file-input").set_input_files(
                [
                    {
                        "name": "piece-%03d.txt" % i,
                        "mimeType": "text/plain",
                        "buffer": b"item",
                    }
                    for i in range(121)
                ]
            )
            p.get_by_text("121 selected files", exact=True).wait_for()
            btn(p, "Review").click()
            p.get_by_role("heading", name="Selected files").wait_for()
            btn(p, "Next").click()
            p.get_by_text("2 of 7", exact=True).wait_for()
            p.get_by_role("searchbox").fill("piece-120")
            p.locator("summary").get_by_text("piece-120.txt", exact=True).click()
            btn(p, "Remove piece-120.txt from selection").click()
            p.get_by_text("No file paths match.", exact=True).wait_for()
            btn(p, "Done").click()
            p.get_by_text("120 selected files", exact=True).wait_for()
            ok(
                "121 selected files can be browsed, searched, and individually removed before staging",
                not srv.stage,
            )
            # No fixture downloads are involved; this is the real manifest UI under a large offer.
            srv.s["offers"] = [
                {
                    "id": "rx-large",
                    "peerId": PEER,
                    "status": "pending",
                    "files": [
                        {"path": "a/n-%03d.txt" % i, "size": 4, "sha256": "b" * 64}
                        for i in range(121)
                    ],
                    "progress": {},
                }
            ]
            p.locator('[data-action="review-offer"]').wait_for(timeout=6000)
            p.locator('[data-action="review-offer"]').click()
            p.get_by_role("searchbox").fill("n-120")
            p.locator("summary").get_by_text("a/n-120.txt", exact=True).click()
            p.get_by_text("b" * 64, exact=True).wait_for()
            ok(
                "Offer manifests show every path and exact hash beyond the first 100 entries"
            )
            audit(p, "large-manifest")
            p.keyboard.press("Escape")
            srv.s["profiles"] = [
                {
                    "id": "my-link",
                    "peerId": PEER,
                    "name": "Workshop",
                    "root": "Local fixture folder",
                    "enabled": True,
                }
            ]
            srv.historyFixture = [
                {
                    "path": "record-%02d.txt" % i,
                    "versions": 2,
                    "previousBytes": 100,
                    "unsettled": 1 if i == 40 else 0,
                }
                for i in range(46)
            ]
            nav(p, "Folder links")
            btn(p, "Versions").wait_for(timeout=7000)
            btn(p, "Versions").click()
            btn(p, "Show versions of record-00.txt").wait_for()
            btn(p, "Next paths").click()
            btn(p, "Show versions of record-20.txt").wait_for()
            btn(p, "Previous paths").click()
            btn(p, "Show versions of record-00.txt").wait_for()
            p.get_by_role("searchbox", name="Find a retained path").fill("40.txt")
            btn(p, "Show versions of record-40.txt").wait_for()
            p.get_by_text("1 interrupted record", exact=True).wait_for()
            ok(
                "Version inventory searches and pages across all 46 test paths, identifies unsettled records and keeps exact-path fallback",
                p.locator("#version-path").is_visible(),
            )
            audit(p, "version-inventory")
            # With a non-empty native search field focused, Escape may clear
            # that field first. Use the explicit dialog close control here.
            btn(p, "Close dialog").click()
            expect(p.locator("dialog")).not_to_be_visible()
            nav(p, "Transfer desk")
            p.emulate_media(forced_colors="active")
            p.get_by_role("heading", name="Transfer desk", exact=True).wait_for()
            ok(
                "Forced-colors mode preserves keyboard buttons and does not introduce overflow",
                p.evaluate("document.documentElement.scrollWidth<=innerWidth"),
            )
            p.keyboard.press("Control+Alt+2")
            p.get_by_role("heading", name="Folder links", exact=True).wait_for()
            p.keyboard.press("Control+Alt+Comma")
            p.get_by_role("heading", name="Preferences", exact=True).wait_for()
            p.locator("#pref-name").focus()
            p.keyboard.press("Control+Alt+3")
            ok(
                "Keyboard routes work and never intercept typing inside a field",
                p.get_by_role("heading", name="Preferences", exact=True).is_visible(),
            )
            p.keyboard.press("Escape")
            p.close()

            srv.s = fixture()
            srv.s["platform"] = "android"
            srv.s["capabilities"]["localRecovery"] = True
            srv.stage = {}
            ctx = browser.new_context(
                viewport={"width": 393, "height": 852}, reduced_motion="reduce"
            )
            ctx.add_init_script(BRIDGE)
            m = ctx.new_page()
            observe(m)
            m.goto(url)
            m.get_by_role("heading", name="2 files offered from Android").wait_for()
            ok(
                "Android startup reads status only, not files or permissions",
                set(m.evaluate("uiFixtureNative.calls"))
                <= {
                    "sharedStatus",
                    "syncFolderStatus",
                    "canCapturePhoto",
                    "backgroundStatus",
                },
            )
            btn(m, "Dismiss").click()
            expect(
                m.get_by_role("heading", name="2 files offered from Android")
            ).to_have_count(0)
            ok(
                "Share-sheet draft can be dismissed without staging or sending files",
                not srv.stage,
            )
            btn(m, "Use an invitation").click()
            ok(
                "No-camera phone offers the local QR image fallback",
                btn(m, "Read a QR image…").is_visible()
                and btn(m, "Take a QR photo…").count() == 0,
            )
            ok(
                "System Back first dismisses the modal",
                m.evaluate("window.OfflineBridgeBack()") is True,
            )
            expect(m.locator("dialog")).not_to_be_visible()
            nav(m, "Folder links")
            before_recovery = len(srv.calls)
            btn(m, "Recover versions from a folder").click()
            expect(btn(m, "Browse local versions")).to_be_disabled()
            ok(
                "Android local recovery is fixed to its private mirror and has no raw path input",
                m.get_by_text("Android private mirror", exact=True).is_visible()
                and m.locator("#recovery-root").count() == 0,
            )
            m.locator("#recovery-consent").check()
            btn(m, "Browse local versions").click()
            m.get_by_role("heading", name="Version recovery", exact=True).wait_for()
            m.get_by_text("Selected local folder", exact=True).wait_for()
            expect(m.get_by_text("Android private mirror", exact=True)).to_be_visible()
            m.locator("#version-inventory .inventory-path").first.wait_for()
            ok(
                "Android simulated local inventory requests only recovery scope, no profile or native filesystem path",
                any(
                    d == {"action": "startLocalRecovery"}
                    for d in srv.calls[before_recovery:]
                )
                and any(
                    d.get("action") == "historyPaths"
                    and d.get("recoveryId") == "fixture-local-recovery"
                    and "profileId" not in d
                    for d in srv.calls[before_recovery:]
                ),
            )
            with m.expect_response(
                lambda r: (
                    r.url.endswith("/api/action")
                    and (r.request.post_data_json or {}).get("action")
                    == "closeLocalRecovery"
                )
            ):
                btn(m, "Done").click()
            m.get_by_text("No folder selected", exact=True).wait_for()
            ok(
                "Without a storage grant, import/export are disabled",
                btn(m, "Import folder…").is_disabled()
                and btn(m, "Save to phone folder…").is_disabled(),
            )
            btn(m, "Choose Android folder…").click()
            m.get_by_text(
                "Connected · read and write access granted", exact=True
            ).wait_for()
            expect(btn(m, "Save previous mirror versions…")).to_be_enabled()
            audit(m, "android-mirror")
            m.locator(".shell").evaluate("e=>e.scrollTo(0,e.scrollHeight)")
            m.screenshot(
                path=str(out / "android-mirror-fixture.png"), animations="disabled"
            )
            ok("Explicit native grant state enables only its fixed copy actions")
            btn(m, "Import folder…").click()
            m.get_by_role("heading", name="Some files need attention").wait_for()
            m.get_by_text(
                "One provider file could not be copied.", exact=True
            ).wait_for()
            ok(
                "Partial native copy draws explicit failed and preserved-version counts",
                m.get_by_text("Newer private versions kept", exact=True).is_visible()
                and m.get_by_text("Failed", exact=True).is_visible(),
            )
            audit(m, "android-partial-receipt")
            btn(m, "Done").click()
            btn(m, "Revoke folder access…").click()
            m.get_by_text(
                "Original folder retained · access revoked", exact=True
            ).wait_for()
            expect(btn(m, "Import folder…")).to_be_disabled()
            ok(
                "Revoked folder access is explicit and original reauthorization is available",
                btn(m, "Reauthorize original folder…").is_visible(),
            )
            btn(m, "Preferences").click()
            m.get_by_text("Background transfer on Android", exact=True).click()
            m.get_by_text(
                "Off · keep OfflineBridge open during transfers.", exact=True
            ).wait_for()
            btn(m, "Enable notification").click()
            m.get_by_text(
                "On · visible transfer notification enabled.", exact=True
            ).wait_for()
            ok("Foreground setting changes only after explicit native action")
            m.get_by_text("Android interface", exact=True).click()
            assert "openNativeMode" not in m.evaluate("uiFixtureNative.calls")
            btn(m, "Open native transfer mode").click()
            m.get_by_text("Switch canceled.", exact=True).wait_for()
            ok(
                "Full workspace requests native mode only after explicit button; canceled bridge confirmation leaves workspace open",
                m.evaluate(
                    "uiFixtureNative.calls.filter(x=>x==='openNativeMode').length"
                )
                == 1
                and m.get_by_role(
                    "heading", name="Preferences", exact=True
                ).is_visible(),
            )
            m.keyboard.press("Escape")
            srv.s["capabilities"]["folderExclusions"] = True
            srv.s["peers"] = [
                {
                    "id": PEER,
                    "name": "Field kit",
                    "trusted": True,
                    "online": True,
                    "address": "192.168.18.2:41234",
                }
            ]
            nav(m, "Activity")
            btn(m, "Refresh").click()
            nav(m, "Folder links")
            btn(m, "New link").click()
            expect(m.locator("#profile-exclusions")).to_be_visible()
            expect(
                m.get_by_text(
                    "These rules filter only folder-link network comparison and exchange.",
                    exact=False,
                )
            ).to_be_visible()
            ok(
                "Android exclusion form distinguishes the private mirror's network filter from separate explicit SAF copying, and names the peer",
                m.locator("#profile-root").count() == 0
                and m.locator("#profile-consent-peer").inner_text() == "Field kit"
                and btn(m, "Create folder link").is_disabled(),
            )
            m.keyboard.press("Escape")
            ok(
                "System Back from Folder links returns to desk",
                m.evaluate("OfflineBridgeBack()") is True,
            )
            m.get_by_role("heading", name="Transfer desk", exact=True).wait_for()
            ok(
                "System Back on desk yields control to Android",
                m.evaluate("OfflineBridgeBack()") is False,
            )
            ok(
                "No script errors or non-local runtime requests",
                not evidence["external"] and not evidence["errors"],
            )
            ok(
                "No automated WCAG A/AA violations on extra audited views"
                if args.axe
                else "No accessibility result claimed without scanner",
                not evidence["violations"],
            )
            evidence["status"] = "PASS"
    finally:
        srv.shutdown()
        srv.server_close()
        (out / "advanced-fixture-results.json").write_text(
            json.dumps(evidence, indent=2), encoding="utf-8"
        )


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    for k in ["chrome", "output"]:
        ap.add_argument("--" + k, required=True)
    ap.add_argument("--axe")
    main(ap.parse_args())
