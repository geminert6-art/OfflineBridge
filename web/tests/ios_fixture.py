#!/usr/bin/env python3
"""Responsive UI with a simulated iOS bridge. Not WKWebView or device evidence."""
import argparse
import json
import pathlib
import threading
from playwright.sync_api import sync_playwright, expect
from browser_flows import Harness, PEER, fixture

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--chrome", default="/usr/bin/chromium")
    parser.add_argument("--output", required=True)
    args = parser.parse_args()
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    srv = Harness()
    srv.s = fixture()
    srv.s["platform"] = "ios"
    srv.s["settings"].update({"deviceName":"iPhone fixture","discovery":False,"receiveRoot":"private/Inbox"})
    srv.s["capabilities"].update({"platform":"ios","iosBridge":True,"iosMirror":True,"localRecovery":True,"folderExclusions":True,"canQuit":False,"discoveryModeManualOnly":True})
    srv.s["peers"] = [{"id":PEER,"name":"Mac fixture","address":"192.168.18.2:41234","trusted":True,"platform":"darwin"}]
    threading.Thread(target=srv.serve_forever,daemon=True).start()
    url = f"http://127.0.0.1:{srv.server_port}"
    checks,errors,external = [],[],[]
    def record(name):
        checks.append(name)
        print("PASS", name,flush=True)
    try:
        with sync_playwright() as pw:
            browser=pw.chromium.launch(executable_path=args.chrome,headless=True,args=["--no-sandbox","--disable-dev-shm-usage"])
            context=browser.new_context(viewport={"width":393,"height":852},is_mobile=True,has_touch=True,device_scale_factor=2,reduced_motion="reduce")
            context.add_init_script("""window.fixtureCalls=[]; window.webkit={messageHandlers:{offlineBridgeFiles:{postMessage:(action)=>window.fixtureCalls.push(action)}}};""")
            page=context.new_page()
            page.on("pageerror",lambda error:errors.append(str(error)))
            page.on("request",lambda req: external.append(req.url) if not req.url.startswith((url+"/","blob:","data:")) else None)
            page.goto(url)
            def button(label): return page.get_by_role("button",name=label,exact=True)
            def nav(label): page.get_by_role("navigation").get_by_role("button",name=label,exact=True).click()
            expect(page.get_by_role("heading",name="Transfer desk",exact=True)).to_be_visible()
            expect(button("Choose folder")).to_have_count(0)
            assert page.evaluate("window.fixtureCalls.length") == 0
            record("iOS initial render has no privileged native calls or raw folder selection")
            nav("Activity")
            expect(button("Open inbox in app…")).to_be_visible()
            button("Open inbox in app…").click()
            assert page.evaluate("window.fixtureCalls") == ["inbox"]
            page.screenshot(path=str(out/"ios-activity-fixture.png"),full_page=True)
            record("explicit Inbox action reaches only fixed native inbox bridge")
            nav("Folder links")
            expect(page.get_by_role("heading",name="Private sync workspace")).to_be_visible()
            button("Import files…").click()
            button("Open workspace…").click()
            assert page.evaluate("window.fixtureCalls") == ["inbox","import","workspace"]
            page.screenshot(path=str(out/"ios-workspace-fixture.png"),full_page=True)
            record("private workspace import/export actions use exact allowlisted messages")
            button("Create a folder link").click()
            expect(page.locator("#profile-root")).to_have_count(0)
            expect(page.get_by_text("Folder links use the private sync workspace.",exact=False)).to_be_visible()
            expect(page.get_by_text("user-selected iOS files",exact=False)).to_be_visible()
            button("Close dialog").click()
            record("iOS folder-link consent does not request external filesystem paths")
            expect(page.locator("dialog")).not_to_be_visible()
            button("Preferences").click()
            expect(page.get_by_role("heading",name="Preferences",exact=True)).to_be_visible()
            expect(page.locator("#pref-discovery")).to_have_count(0)
            expect(page.get_by_text("Automatic nearby broadcast discovery is not enabled on iOS.",exact=False)).to_be_visible()
            expect(page.get_by_text("Background transfer on Android",exact=True)).to_have_count(0)
            expect(button("Quit OfflineBridge…")).to_have_count(0)
            page.screenshot(path=str(out/"ios-preferences-fixture.png"),full_page=True)
            button("Save preferences").click()
            expect(page.locator("dialog")).not_to_be_visible()
            assert srv.s["settings"]["discovery"] is False
            record("settings preserve manual-only pairing and do not advertise Android background controls")
            assert page.evaluate("document.documentElement.scrollWidth<=innerWidth")
            assert not errors, errors
            assert not external, external
            record("393px mobile layout no horizontal overflow, script errors or external traffic")
            # The packaged macOS shell deliberately denies live media capture.
            # Verify that the shared UI still exposes the image/text pairing flow.
            context.close()
            srv.s=fixture()
            srv.s["platform"]="darwin"
            srv.s["capabilities"]["platform"]="darwin"
            mac=browser.new_page(viewport={"width":980,"height":760})
            mac.goto(url)
            expect(mac.get_by_role("heading",name="Transfer desk",exact=True)).to_be_visible()
            mac.get_by_role("button",name="Use an invitation",exact=True).click()
            expect(mac.get_by_role("button",name="Read a QR image…",exact=True)).to_be_visible()
            expect(mac.get_by_role("button",name="Scan with camera…",exact=True)).to_have_count(0)
            record("macOS pairing retains image and paste controls without an unavailable live camera")
            browser.close()
    finally:
        srv.shutdown()
        (out/"ios-fixture-report.json").write_text(json.dumps({"kind":"simulated iOS bridge, not native runtime","checks":checks,"errors":errors,"external":external},indent=2)+"\n")
if __name__=="__main__": main()
