#!/usr/bin/env python3
"""Real explicit manual conflict resolutions on two local, private disposable peers."""

import argparse
import contextlib
import json
import pathlib
import tempfile
import time

from playwright.sync_api import sync_playwright, expect
from live_browser import (
    add_profile,
    approve_offer,
    button,
    close,
    commit_update,
    nav,
    preview_ready,
    review_and_queue,
)
from resilience_browser import Station, fresh_invite, join, sha, wait


def open_incoming(page):
    nav(page, "Folder links")
    button(page, "Review update").first.wait_for(timeout=30000)
    button(page, "Review update").first.click()
    page.get_by_role("heading", name="Apply received files?", exact=True).wait_for()
    return page.locator("select[data-resolution-index]").first


def apply_choice(page, value=None):
    pick = open_incoming(page)
    if value:
        pick.select_option(value)
    if page.locator("#confirm-commit").count():
        page.locator("#confirm-commit").check()
    if value:
        expect(button(page, "Apply received update")).to_be_disabled()
        page.locator("#confirm-override").check()
    send = button(page, "Apply received update")
    if not send.count():
        send = button(page, "Mark reviewed")
    send.click()
    page.get_by_role("heading", name="Folder update applied").wait_for(timeout=15000)
    button(page, "Done").click()


def private_version_record(path):
    # Real recovery bytes and receipts are retained only at the replacing peer.
    # They are reserved internal objects, not part of the user's share manifest.
    return path.name.startswith(
        (
            ".offlinebridge-complete-",
            ".offlinebridge-capture-",
            ".offlinebridge-receipt-",
            ".offlinebridge-old-",
        )
    )


def tree(root):
    return {
        p.relative_to(root).as_posix(): sha(p)
        for p in root.rglob("*")
        if p.is_file() and not private_version_record(p)
    }


def main(args):
    out = pathlib.Path(args.output)
    out.mkdir(parents=True, exist_ok=True)
    binary = pathlib.Path(args.peer).resolve()
    checks = []
    errs = []
    ext = []
    status = "FAIL"
    begin = time.monotonic()
    facts = {"launcherSHA256": sha(binary)}

    def ok(label, value=True):
        if not value:
            raise AssertionError(label)
        checks.append(label)
        print("PASS", label, flush=True)

    try:
        with (
            tempfile.TemporaryDirectory(prefix="ob-conflict-ui-") as t,
            sync_playwright() as pw,
            contextlib.ExitStack() as stack,
        ):
            base = pathlib.Path(t)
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
            for k, n in [("a", "Birch"), ("b", "Aspen")]:
                st = Station(binary, base / k, n)
                st.launch()
                stack.callback(st.stop)
                p = browser.new_context(
                    viewport={"width": 1240, "height": 850}, reduced_motion="reduce"
                ).new_page()
                p.set_default_timeout(12000)
                p.on("pageerror", lambda e: errs.append(str(e)))
                p.on(
                    "request",
                    lambda r: ext.append(r.url.split("?")[0])
                    if not r.url.startswith(("http://127.0.0.1:", "data:", "blob:"))
                    else None,
                )
                st.open(p)
                work = st.root / "workshop"
                work.mkdir()
                (work / "journal.md").write_text("Shared initial version.\n")
                stations.append((p, work))
            (a, A), (b, B) = stations

            def diagnostic():
                if status == "PASS":
                    return
                for role, p in [("a", a), ("b", b)]:
                    try:
                        facts[role + "error"] = p.locator(
                            "dialog .form-error"
                        ).all_text_contents()
                    except Exception:
                        pass

            stack.callback(diagnostic)
            join(a, fresh_invite(b))
            button(b, "Review request").click()
            b.locator("#confirm-fingerprint").check()
            button(b, "Trust device").click()
            a.get_by_text(
                "Pairing complete. This device is now trusted.", exact=True
            ).wait_for(timeout=18000)
            close(a)
            for p, folder in stations:
                add_profile(p, folder)
            nav(a, "Folder links")
            button(a, "Preview").click()
            preview_ready(a)
            close(a)
            # Two independently changed versions.
            av = b"Editorial pass A.\n"
            bv = b"Different edits on B.\n"
            (A / "journal.md").write_bytes(av)
            (B / "journal.md").write_bytes(bv)
            review_and_queue(a)
            approve_offer(a)
            approve_offer(b)
            pick = open_incoming(a)
            ok(
                "Keep both is the default for independently changed originals",
                pick.input_value() == "keep-both",
            )
            a.get_by_text("Compare reviewed versions", exact=True).click()
            ok(
                "Reviewer can inspect real incoming and local SHA-256 digests",
                a.locator(".conflict-controls .hash").count() == 2,
            )
            a.screenshot(
                path=str(out / "live-conflict-review.png"), animations="disabled"
            )
            a.locator("#confirm-commit").check()
            button(a, "Apply received update").click()
            a.get_by_role("heading", name="Folder update applied").wait_for()
            button(a, "Done").click()
            kept = [p for p in A.iterdir() if p.name != "journal.md"]
            ok(
                "Default preserved local original and wrote incoming bytes under a separate reviewed name",
                len(kept) == 1
                and kept[0].read_bytes() == bv
                and (A / "journal.md").read_bytes() == av,
            )
            pick = open_incoming(b)
            b.set_viewport_size({"width": 393, "height": 852})
            pick.select_option("use-peer")
            expect(b.locator("dialog [data-destination-index]").first).to_have_text(
                "journal.md"
            )
            expect(b.locator("dialog [data-reason-index]").first).to_contain_text(
                "replace the reviewed local original"
            )
            b.locator("dialog .plan-line").first.scroll_into_view_if_needed()
            b.screenshot(
                path=str(out / "live-conflict-choice-mobile.png"), animations="disabled"
            )
            ok(
                "393px resolution row immediately shows chosen original path and replacement reason, not the default copy path"
            )
            b.locator("#confirm-commit").check()
            ok(
                "Non-default replacement remains disabled without separate original-path consent",
                button(b, "Apply received update").is_disabled(),
            )
            b.locator("#confirm-override").check()
            button(b, "Apply received update").click()
            b.get_by_role("heading", name="Folder update applied").wait_for()
            button(b, "Done").click()
            ok(
                "Consented Use peer converged both originals and did not change retained alternate",
                (B / "journal.md").read_bytes() == (A / "journal.md").read_bytes() == av
                and kept[0].read_bytes() == bv,
            )
            nav(b, "Folder links")
            button(b, "Versions").click()
            button(b, "Show versions of journal.md").wait_for(timeout=12000)
            b.get_by_role("searchbox", name="Find a retained path").fill("jour")
            button(b, "Show versions of journal.md").click()
            ok(
                "Local version inventory found a retained path and opened it without typing an exact filename"
            )
            button(b, "Recover…").first.wait_for()
            close(b)
            ok("Overridden local bytes are retained as a recoverable version")
            review_and_queue(a)
            approve_offer(b)
            commit_update(b)
            if tree(A) != tree(B) or len(tree(A)) != 2:
                facts["convergenceDiagnosticA"] = tree(A)
                facts["convergenceDiagnosticB"] = tree(B)
            ok(
                "Next reviewed sync converged every user file path and hash; private recovery records stayed local",
                tree(A) == tree(B) and len(tree(A)) == 2,
            )
            # User removes their original after the peer queues a reviewed revision.
            av2 = b"Peer revision after the common baseline.\n"
            (A / "journal.md").write_bytes(av2)
            review_and_queue(a)
            (B / "journal.md").unlink()
            approve_offer(b)
            pick = open_incoming(b)
            ok(
                "Delete-versus-edit defaults to a separate copy rather than restoring missing original",
                pick.input_value() == "keep-both" and not (B / "journal.md").exists(),
            )
            options = pick.locator("option").evaluate_all("opts=>opts.map(o=>o.value)")
            assert "restore-peer" in options
            pick.select_option("restore-peer")
            expect(b.locator("dialog [data-destination-index]").first).to_have_text(
                "journal.md"
            )
            expect(b.locator("dialog [data-reason-index]").first).to_contain_text(
                "restore the missing original"
            )
            b.locator("#confirm-commit").check()
            b.locator("#confirm-override").check()
            # An independent new file appears at the just-reviewed missing target.
            later = b"Local file created after review.\n"
            (B / "journal.md").write_bytes(later)
            button(b, "Apply received update").click()
            wait(
                lambda: b.locator("dialog .form-error").inner_text().strip()
                or b.get_by_role("heading", name="Not all changes completed").count(),
                "stale restore rejected with an actionable message",
            )
            ok(
                "Stale Restore peer never overwrites newly appeared local content",
                (B / "journal.md").read_bytes() == later,
            )
            # Re-open fresh snapshot with an intentionally missing original again.
            close(b)
            (B / "journal.md").unlink()
            apply_choice(b, "restore-peer")
            ok(
                "Freshly confirmed Restore peer created the missing original without duplication",
                (B / "journal.md").read_bytes() == av2 and tree(A) == tree(B),
            )
            nav(b, "Folder links")
            button(b, "Versions").click()
            b.locator("#version-path").fill("journal.md")
            button(b, "Find retained versions").click()
            button(b, "Forget…").first.click()
            button(b, "Keep version").click()
            ok(
                "Canceling Forget version does not remove the retained bytes",
                any(private_version_record(p) for p in B.rglob("*")),
            )
            nav(b, "Folder links")
            button(b, "Versions").click()
            b.locator("#version-path").fill("journal.md")
            button(b, "Find retained versions").click()
            button(b, "Forget…").first.click()
            button(b, "Forget version").click()
            b.get_by_role("heading", name="Retained versions", exact=True).wait_for()
            b.get_by_text("No retained versions", exact=True).wait_for()
            ok(
                "Explicit Forget version removed only settled private recovery data; current user files unchanged",
                tree(A) == tree(B) and (B / "journal.md").read_bytes() == av2,
            )
            facts["convergedUserFileCount"] = len(tree(A))
            facts["privateRecoveryRecordsExcluded"] = sum(
                1 for p in B.rglob("*") if p.is_file() and private_version_record(p)
            )
            close(b)
            # Establish fresh common baselines before simulating an intentional
            # external deletion on B. No peer command is used to remove a file.
            nav(a, "Folder links")
            button(a, "Preview").click()
            preview_ready(a)
            close(a)
            (B / "journal.md").unlink()
            nav(b, "Folder links")
            button(b, "Preview").click()
            preview_ready(b)
            ok(
                "Archive is not offered for a path present only on the other device",
                button(b, "Archive local copy…").count() == 0,
            )
            close(b)
            nav(a, "Folder links")
            button(a, "Preview").click()
            preview_ready(a)
            button(a, "Archive local copy…").click()
            expect(button(a, "Archive local copy")).to_be_disabled()
            button(a, "Keep local copy").click()
            ok(
                "Keeping a local survivor is the default; cancelling the archive changes neither station",
                (A / "journal.md").read_bytes() == av2
                and not (B / "journal.md").exists(),
            )
            button(a, "Archive local copy…").click()
            a.locator("#confirm-archive").check()
            button(a, "Archive local copy").click()
            a.get_by_role("heading", name="Local copy archived", exact=True).wait_for(
                timeout=30000
            )
            vid = a.locator("dialog .hash").inner_text()
            ok(
                "Separate explicit archive removes only the unchanged local survivor and issues a version receipt",
                len(vid) >= 16
                and not (A / "journal.md").exists()
                and not (B / "journal.md").exists(),
            )
            a.screenshot(
                path=str(out / "live-local-archive-receipt.png"), animations="disabled"
            )
            button(a, "View retained version").click()
            a.get_by_text("Local copy archived", exact=True).first.wait_for()
            button(a, "Look up another file").click()
            a.get_by_role("searchbox", name="Find a retained path").fill("jour")
            button(a, "Show versions of journal.md").click()
            row = (
                a.locator(".version-row")
                .filter(has=a.get_by_text("Local copy archived", exact=True))
                .first
            )
            row.get_by_role("button", name="Recover…", exact=True).click()
            expect(a.locator("#restore-target")).to_have_value("journal.md")
            a.locator("#restore-target").fill("recovered-from-archive.md")
            button(a, "Recover copy").click()
            wait(
                lambda: (A / "recovered-from-archive.md").exists(),
                "alternate recovered path",
            )
            ok(
                "Searchable retained history restored selected archive bytes to an unused alternate path; neither original was recreated",
                (A / "recovered-from-archive.md").read_bytes() == av2
                and not (A / "journal.md").exists()
                and not (B / "journal.md").exists()
                and not (B / "recovered-from-archive.md").exists(),
            )
            facts["recoveredArchiveSHA256"] = sha(A / "recovered-from-archive.md")
            ok("No page exceptions or non-local runtime requests", not errs and not ext)
            status = "PASS"
    finally:
        (out / "conflict-results.json").write_text(
            json.dumps(
                {
                    "kind": "live two-peer production loopback + Chromium UI; disposable files",
                    "status": status,
                    "seconds": round(time.monotonic() - begin, 2),
                    "checks": checks,
                    "evidence": facts,
                    "pageErrors": errs,
                    "outsideRequests": ext,
                },
                indent=2,
            ),
            encoding="utf-8",
        )


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    for name in ["chrome", "peer", "output"]:
        ap.add_argument("--" + name, required=True)
    main(ap.parse_args())
