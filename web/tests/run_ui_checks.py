#!/usr/bin/env python3
"""Run the embedded UI checks without touching a real device profile, LAN or user files."""

import argparse
import hashlib
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parents[2]
TESTS = pathlib.Path(__file__).resolve().parent


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--chrome",
        help="Path to an installed Chromium/Chrome executable. Default: Playwright Chromium.",
    )
    parser.add_argument(
        "--peer",
        help="Production launcher binary for this host. By default, build the current source to a temporary directory.",
    )
    parser.add_argument(
        "--output",
        default="web/test-results",
        help="Output directory for JSON and screenshots.",
    )
    parser.add_argument(
        "--axe",
        help="Optional local axe-core JavaScript bundle for WCAG A/AA scans. Nothing is downloaded by this runner.",
    )
    parser.add_argument(
        "--fixtures-only",
        action="store_true",
        help="Run only synthetic-API browser tests and Node unit tests.",
    )
    args = parser.parse_args()
    out = pathlib.Path(args.output).resolve()
    out.mkdir(parents=True, exist_ok=True)
    if args.chrome:
        browser = pathlib.Path(args.chrome).resolve()
    else:
        from playwright.sync_api import sync_playwright

        with sync_playwright() as pw:
            browser = pathlib.Path(pw.chromium.executable_path)
    if not browser.is_file():
        parser.error(
            "Chromium is not installed; provide --chrome or install Playwright Chromium first."
        )
    axe = pathlib.Path(args.axe).resolve() if args.axe else None
    if axe and not axe.is_file():
        parser.error("--axe must refer to a local axe-core JavaScript bundle")
    for tool in ["node"] + ([] if args.peer or args.fixtures_only else ["go"]):
        if not shutil.which(tool):
            parser.error(tool + " is required on PATH")
    results = []

    def run(label, argv):
        before = time.monotonic()
        completed = subprocess.run([str(a) for a in argv], cwd=ROOT, check=False)
        results.append(
            {
                "suite": label,
                "exitCode": completed.returncode,
                "seconds": round(time.monotonic() - before, 2),
            }
        )
        return completed.returncode == 0

    binary = None
    with tempfile.TemporaryDirectory(prefix="ob-ui-build-") as tmp:
        if not args.fixtures_only:
            binary = (
                pathlib.Path(args.peer).resolve()
                if args.peer
                else pathlib.Path(tmp)
                / ("offlinebridge.exe" if os.name == "nt" else "offlinebridge")
            )
            if not args.peer and not run(
                "native launcher build",
                ["go", "build", "-buildvcs=false", "-o", binary, "./cmd/offlinebridge"],
            ):
                raise SystemExit("Native launcher build failed.")
            if not binary.is_file():
                parser.error("--peer must refer to a native executable for this host")
        # Run every suite to preserve its independent result; report failure if any failed.
        run(
            "Node display & permission semantics",
            ["node", "--test", TESTS / "ui.test.mjs"],
        )
        suites = [
            ("browser_flows.py", out, True),
            ("advanced_fixture.py", out, True),
            ("incoming_review_race.py", out, True),
        ]
        if binary:
            suites.extend(
                (
                    name,
                    out / "live",
                    name
                    in (
                        "live_browser.py",
                        "exclusions_browser.py",
                        "pair_review_browser.py",
                    ),
                )
                for name in [
                    "live_browser.py",
                    "resilience_browser.py",
                    "policy_browser.py",
                    "conflict_browser.py",
                    "compact_browser.py",
                    "exclusions_browser.py",
                    "pair_review_browser.py",
                ]
            )
        for name, folder, supports_axe in suites:
            argv = [
                sys.executable,
                TESTS / name,
                "--chrome",
                browser,
                "--output",
                folder,
            ]
            if folder == out / "live":
                argv.extend(["--peer", binary])
            if name == "live_browser.py":
                argv.append("--production")
            if supports_axe and axe:
                argv.extend(["--axe", axe])
            run(name, argv)
        report = {
            "status": "PASS" if all(r["exitCode"] == 0 for r in results) else "FAIL",
            "fixtureOnly": args.fixtures_only,
            "hostPlatform": sys.platform,
            "actualLauncherSHA256": hashlib.sha256(binary.read_bytes()).hexdigest()
            if binary
            else None,
            "chromiumVersion": subprocess.run(
                [browser, "--version"], capture_output=True, text=True, check=False
            ).stdout.strip(),
            "axeSupplied": bool(axe),
            "suites": results,
        }
    (out / "ui-suite-results.json").write_text(
        json.dumps(report, indent=2), encoding="utf-8"
    )
    print(
        report["status"]
        + ": "
        + str(len(results))
        + " suite result(s) under "
        + str(out)
    )
    if report["status"] != "PASS":
        raise SystemExit(1)


if __name__ == "__main__":
    main()
