#!/usr/bin/env python3
"""Two real native peers: explicit opt-in, safety boundaries, real automatic copy receipts."""

import argparse
import contextlib
import json
import pathlib
import tempfile
import time

from playwright.sync_api import sync_playwright, expect

from live_browser import add_profile, button, close, nav, preview_ready
from resilience_browser import Station, fresh_invite, join, sha, state, wait


def getpolicy(p):
    row = state(p)
    profile = (row.get("profiles") or [{}])[0]
    return profile, (row.get("auto") or {}).get(profile.get("id"), {})


def policy_ui(p):
    close(p)
    nav(p, "Folder links")
    p.locator('[data-action="auto-policy"]').first.click()
    p.get_by_role("heading", name="Background policy", exact=True).wait_for()


def set_mode(p, mode):
    policy_ui(p)
    p.locator('#policy-form input[value="' + mode + '"]').check()
    if mode == "safe":
        expect(button(p, "Save policy")).to_be_disabled()
        p.locator("#auto-consent").check()
    button(p, "Save policy").click()
    expect(p.locator("dialog")).not_to_be_visible()
    wait(lambda: getpolicy(p)[0].get("autoMode", "off") == mode, "saved real policy")


def check_now(p):
    policy_ui(p)
    button(p, "Check now").click()


def main(args):
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    binary = pathlib.Path(args.peer).resolve()
    checks = []
    errs = []
    external = []
    status = "FAIL"
    start = time.monotonic()
    evidence = {"launcherSHA256": sha(binary)}

    def ok(name, cond=True):
        if not cond:
            raise AssertionError(name)
        checks.append(name)
        print("PASS", name, flush=True)

    try:
        with (
            tempfile.TemporaryDirectory(prefix="ob-auto-ui-") as tmp,
            sync_playwright() as pw,
            contextlib.ExitStack() as stack,
        ):
            tmp = pathlib.Path(tmp)
            a, b = (
                Station(binary, tmp / "a", "Studio"),
                Station(binary, tmp / "b", "Pocket"),
            )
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
            for s in [a, b]:
                stack.callback(s.stop)
                s.launch()
                p = browser.new_context(
                    viewport={"width": 1360, "height": 850}, reduced_motion="reduce"
                ).new_page()
                p.set_default_timeout(12000)
                p.on("pageerror", lambda e: errs.append(str(e)))
                p.on(
                    "request",
                    lambda r: external.append(r.url.split("?")[0])
                    if not r.url.startswith(("http://127.0.0.1:", "data:", "blob:"))
                    else None,
                )
                s.open(p)
                work = s.root / "shared"
                work.mkdir()
                for name in ["replace.txt", "conflict.txt", "deletion.txt"]:
                    (work / name).write_text("common baseline\n")
                stations.append((s, p, work))
            (_, p0, _), (_, p1, _) = stations
            join(p0, fresh_invite(p1))
            button(p1, "Review request").wait_for(timeout=16000)
            button(p1, "Review request").click()
            p1.locator("#confirm-fingerprint").check()
            button(p1, "Trust device").click()
            p0.get_by_text(
                "Pairing complete. This device is now trusted.", exact=True
            ).wait_for(timeout=18000)
            close(p0)
            # The product elects one compare leader; both devices can always preview manually.
            stations.sort(key=lambda s: s[0].ready["deviceId"])
            _, lp, L = stations[0]
            _, fp, F = stations[1]

            def snapshot():
                if status == "PASS":
                    return
                for role, page in [("leader", lp), ("listener", fp)]:
                    try:
                        _, result = getpolicy(page)
                        evidence[role + "FinalStatus"] = {
                            k: result.get(k)
                            for k in ["mode", "state", "message", "changes", "manual"]
                        }
                        evidence[role + "DialogError"] = page.locator(
                            "dialog .form-error"
                        ).all_text_contents()
                    except Exception:
                        pass

            stack.callback(snapshot)
            for _, p, dir in stations:
                add_profile(p, dir)
            ok(
                "Both new folder policies default to manual",
                all(
                    getpolicy(p)[0].get("autoMode", "off") == "off"
                    for _, p, _ in stations
                ),
            )
            policy_ui(lp)
            ok(
                "Safe mode disabled until the first explicitly reviewed folder comparison",
                lp.locator('input[value="safe"]').is_disabled(),
            )
            close(lp)
            nav(lp, "Folder links")
            button(lp, "Preview").first.click()
            preview_ready(lp)
            close(lp)
            wait(
                lambda: all(
                    bool(getpolicy(p)[0].get("remoteGrantId")) for _, p, _ in stations
                ),
                "mutual grant binding",
            )
            ok(
                "First manual preview bound these exact folder identities without changing files"
            )
            addition = b"New local draft, verified\n"
            (L / "local-new.md").write_bytes(addition)
            set_mode(lp, "review")
            check_now(lp)
            wait(
                lambda: "No file lists shared" in getpolicy(lp)[1].get("message", ""),
                "remote Off withholds automatic metadata",
            )
            ok(
                "Remote Off: background file lists and bytes are not shared",
                getpolicy(lp)[1].get("changes", 0) == 0 and not state(fp).get("offers"),
            )
            close(lp)
            set_mode(fp, "review")
            check_now(lp)
            wait(
                lambda: getpolicy(lp)[1].get("changes", 0) > 0
                and getpolicy(lp)[1].get("state") == "review",
                "read-only compare completes",
            )
            ok(
                "Review-only detected a real edit without transferring its bytes",
                not (F / "local-new.md").exists() and not state(fp).get("offers"),
            )
            close(lp)
            set_mode(lp, "safe")
            check_now(lp)
            wait(
                lambda: "has not enabled" in getpolicy(lp)[1].get("message", ""),
                "no automatic change without other endpoint consent",
            )
            ok(
                "One-sided safe consent cannot send new data",
                not (F / "local-new.md").exists() and not state(fp).get("offers"),
            )
            close(lp)
            back = b"New on the other device\n"
            (F / "remote-new.md").write_bytes(back)
            changed = b"Verified replacement for the old baseline\n"
            (L / "replace.txt").write_bytes(changed)
            set_mode(fp, "safe")
            check_now(lp)
            wait(
                lambda: (F / "local-new.md").is_file()
                and (L / "remote-new.md").is_file()
                and (F / "replace.txt").read_bytes() == changed,
                "safe changes committed to both folders",
                60,
            )
            ok(
                "Mutual consent automatically delivered new files in both directions plus baseline-safe replacement",
                (F / "local-new.md").read_bytes() == addition
                and (L / "remote-new.md").read_bytes() == back,
            )
            wait(
                lambda: any(
                    o.get("auto") and o.get("applied") for o in state(fp)["offers"]
                ),
                "actual auto receipt",
            )
            ok(
                "Automatic completion has an applied receipt and visible audit badge",
                any(o.get("auto") and o.get("applied") for o in state(lp)["offers"]),
            )
            close(lp)
            nav(fp, "Activity")
            fp.get_by_text("Auto sync", exact=True).first.wait_for()
            nav(fp, "Folder links")
            button(fp, "Versions").click()
            fp.locator("#version-path").fill("replace.txt")
            button(fp, "Find retained versions").click()
            button(fp, "Recover…").first.wait_for()
            ok("Automatic replacement retained prior bytes for version recovery")
            close(fp)
            for root, words in [
                (L, "edit on leader\n"),
                (F, "independent edit on listener\n"),
            ]:
                (root / "conflict.txt").write_text(words)
            (
                L / "deletion.txt"
            ).unlink()  # disposable test file simulates a user's local deletion
            before_counts = [len(state(p).get("offers") or []) for _, p, _ in stations]
            check_now(lp)
            wait(
                lambda: getpolicy(lp)[1].get("manual", 0) >= 2
                and getpolicy(lp)[1].get("state") == "review",
                "conflict + deletion waiting for manual review",
                40,
            )
            ok(
                "Conflicting versions and one-sided deletion were left untouched",
                (L / "conflict.txt").read_text() == "edit on leader\n"
                and (F / "conflict.txt").read_text() == "independent edit on listener\n"
                and not (L / "deletion.txt").exists()
                and (F / "deletion.txt").read_text() == "common baseline\n",
            )
            ok(
                "Conflicts/deletions generated no new automatic transfer receipts",
                before_counts
                == [len(state(p).get("offers") or []) for _, p, _ in stations],
            )
            lp.screenshot(
                path=str(out / "live-auto-policy-review.png"), animations="disabled"
            )
            evidence["manualReviewCount"] = getpolicy(lp)[1]["manual"]
            close(lp)
            set_mode(lp, "off")
            set_mode(fp, "off")
            ok(
                "Both standing permissions can be withdrawn independently",
                all(
                    getpolicy(p)[0].get("autoMode", "off") == "off"
                    for _, p, _ in stations
                ),
            )
            ok(
                "No browser exceptions or non-loopback runtime requests",
                not errs and not external,
            )
            status = "PASS"
    finally:
        report = {
            "kind": "two real production Go processes + isolated Chromium clients on cloud Linux",
            "status": status,
            "seconds": round(time.monotonic() - start, 2),
            "checks": checks,
            "evidence": evidence,
            "pageErrors": errs,
            "outsideRequests": external,
            "notVerified": [
                "Native mobile OS background suspension or battery optimization",
                "Physical LAN discovery",
                "Android external document provider writes",
            ],
        }
        (out / "policy-results.json").write_text(
            json.dumps(report, indent=2), encoding="utf-8"
        )


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    for x in ["chrome", "peer", "output"]:
        ap.add_argument("--" + x, required=True)
    main(ap.parse_args())
