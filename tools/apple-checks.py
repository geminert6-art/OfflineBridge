#!/usr/bin/env python3
"""Verify Apple build products. Runs real lipo/codesign checks on Apple.
Pure validation functions are also exercised by portable unit tests.
Never serialize device identifiers, user paths, test attachments or credentials.
"""
import argparse
import json
from pathlib import Path
import plistlib
import re
import subprocess
import sys


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def regular_inside(root, *parts):
    root = Path(root).resolve(strict=True)
    p = root.joinpath(*parts)
    require(p.resolve(strict=True).is_relative_to(root) and p.is_file(),
            'Missing or escaping build product file')
    return p


def plist_at(root, *parts):
    with regular_inside(root, *parts).open('rb') as f:
        return plistlib.load(f)


def validate_framework(root):
    libs = plist_at(root, 'Info.plist').get('AvailableLibraries', [])
    got = {}
    for lib in libs:
        ident, path = lib['LibraryIdentifier'], lib['LibraryPath']
        require(re.fullmatch(r'ios-[a-z0-9_-]+', ident) is not None and path == 'Mobile.framework',
                'Unexpected XCFramework library identifier or path')
        require(lib.get('SupportedPlatform') == 'ios', 'Unexpected framework platform')
        variant = lib.get('SupportedPlatformVariant', 'device')
        require(variant in {'device', 'simulator'} and variant not in got, 'Unexpected/duplicate framework variant')
        f = regular_inside(root, ident, path, 'Mobile')
        model = set(lib['SupportedArchitectures'])
        actual = set(subprocess.check_output(['xcrun', 'lipo', '-archs', f], text=True).split())
        require(model == actual, 'XCFramework manifest and actual architectures disagree')
        for name in ['Headers/Mobile.h', 'Headers/Mobile.objc.h', 'Modules/module.modulemap']:
            require(regular_inside(root, ident, path, name).stat().st_size > 0, 'Missing framework API')
        got[variant] = actual
    require(got == {'device': {'arm64'}, 'simulator': {'arm64', 'x86_64'}},
            'Expected arm64 device and arm64/x86_64 simulator code')
    print('Verified two iOS framework variants and their architectures.')


def pick_simulator(config):
    """Pick a compatible device type/runtime; never boot an existing device."""
    runtimes = {r['identifier']: r for r in config.get('runtimes', [])
                if r.get('isAvailable') and r['identifier'].startswith('com.apple.CoreSimulator.SimRuntime.iOS-')
                and re.fullmatch(r'\d+(?:\.\d+)*', r.get('version', ''))}
    candidates = []
    for ident, runtime in runtimes.items():
        version = tuple(map(int, runtime['version'].split('.')))
        if version < (16,):
            continue
        compatible = set()
        for d in config.get('devices', {}).get(ident, []):
            if d.get('isAvailable'):
                compatible.add(d.get('deviceTypeIdentifier', ''))
        for d in runtime.get('supportedDeviceTypes', []):
            if isinstance(d, dict):
                compatible.add(d.get('identifier', ''))
        for kind in compatible:
            if re.fullmatch(r'com\.apple\.CoreSimulator\.SimDeviceType\.iPhone-[a-zA-Z0-9-]+', kind):
                # Anything supported works; prefer a base iPhone over Pro/Max.
                candidates.append((version, not any(x in kind for x in ('Pro', 'Plus', 'Max')), kind, ident))
    require(candidates, 'No compatible installed iOS runtime/iPhone device type. Install an iOS Simulator in Xcode.')
    return max(candidates)[2:]


def xctest_summary(summary, minimum=1):
    passed, total = summary.get('passedTests'), summary.get('totalTestCount')
    require(type(total) is int and type(passed) is int and passed >= minimum and passed == total,
            'XCTest did not run all tests successfully')
    require(summary.get('failedTests', 0) == 0 and summary.get('skippedTests', 0) == 0,
            'XCTest reported failing/skipped cases')
    return {'passed': passed, 'total': total}


def validate_app(path, kind):
    root = Path(path).resolve(strict=True)
    info = plist_at(root, 'Info.plist')
    platform = 'iPhoneSimulator' if kind == 'sim' else 'iPhoneOS'
    require(info['CFBundleIdentifier'] == 'org.offlinebridge.ios', 'Wrong iOS app bundle')
    require(platform in info.get('CFBundleSupportedPlatforms', []), 'App built for wrong platform')
    require(bool(info.get('NSLocalNetworkUsageDescription')), 'Missing local network privacy explanation')
    for notice in ('LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.txt'):
        reference = Path(__file__).resolve().parents[1] / notice
        require(regular_inside(root, notice).read_bytes() == reference.read_bytes(), 'Stale or incomplete bundled notice')
    with regular_inside(root, 'PrivacyInfo.xcprivacy').open('rb') as privacy:
        require(plistlib.load(privacy).get('NSPrivacyTracking') is False, 'Missing no-tracking privacy declaration')
    executable = info['CFBundleExecutable']
    require(isinstance(executable, str) and re.fullmatch(r'[a-zA-Z0-9_-]+', executable),
            'Invalid iOS executable basename')
    exe = regular_inside(root, executable)
    archs = subprocess.check_output(['xcrun', 'lipo', '-archs', exe], text=True).split()
    require('arm64' in archs, 'Apple silicon iOS binary required')
    require(not any(root.rglob('*.mobileprovision')), 'Unexpected provisioning profile in engineering build')
    require(not any(root.rglob('*.xctest')), 'Test bundle embedded in distributable engineering app')
    if kind == 'device':
        require(not (root / '_CodeSignature').exists(), 'Device validation bundle must be unsigned')
    print(f'Verified {platform} build, bundle identifier, privacy declaration and architectures.')


def main():
    p = argparse.ArgumentParser(description=__doc__)
    sub = p.add_subparsers(dest='command', required=True)
    sub.add_parser('framework').add_argument('path', type=Path)
    sub.add_parser('sim-destination')
    summary = sub.add_parser('test-summary')
    summary.add_argument('--minimum', type=int, required=True, choices=[1, 5])
    a = sub.add_parser('app')
    a.add_argument('kind', choices=['device', 'sim'])
    a.add_argument('path', type=Path)
    args = p.parse_args()
    if args.command == 'framework':
        validate_framework(args.path)
    elif args.command == 'sim-destination':
        print(*pick_simulator(json.load(sys.stdin)))
    elif args.command == 'test-summary':
        print(json.dumps(xctest_summary(json.load(sys.stdin), args.minimum), sort_keys=True))
    else:
        validate_app(args.path, args.kind)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, KeyError, subprocess.CalledProcessError) as e:
        sys.exit(f'Apple verification failed: {e}')
