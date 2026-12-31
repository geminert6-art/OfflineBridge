#!/usr/bin/env python3
"""Portable tests for Apple verification and deterministic source selection."""
import importlib.util
import json
from pathlib import Path
import tempfile
import plistlib
import subprocess
import xml.etree.ElementTree as ET
from unittest import mock
import unittest

HERE = Path(__file__).resolve().parent


def module(name):
    spec = importlib.util.spec_from_file_location(name.replace('-', '_'), HERE / (name + '.py'))
    obj = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(obj)
    return obj


C = module('apple-checks')
P = module('package-source')
K = module('apple-test-keychain')


class AppleChecks(unittest.TestCase):
    def test_available_iphone_type_and_runtime_not_existing_uuid(self):
        rt = 'com.apple.CoreSimulator.SimRuntime.iOS-26-5'
        device = 'com.apple.CoreSimulator.SimDeviceType.iPhone-17'
        sim = {'identifier': rt, 'isAvailable': True, 'version': '26.5'}
        cfg = {'runtimes': [sim], 'devices': {rt: [{'isAvailable': True, 'deviceTypeIdentifier': device,
                                                    'udid': 'never-boot-this-device'}]}}
        self.assertEqual(C.pick_simulator(cfg), (device, rt))
        sim['isAvailable'] = False
        with self.assertRaises(ValueError):
            C.pick_simulator(cfg)

    def test_runtime_can_supply_compatible_device_without_existing_default(self):
        rt = 'com.apple.CoreSimulator.SimRuntime.iOS-26-5'
        dev = 'com.apple.CoreSimulator.SimDeviceType.iPhone-17'
        cfg = {'runtimes': [{'identifier': rt, 'isAvailable': True, 'version': '26.5',
                             'supportedDeviceTypes': [{'identifier': dev}]}], 'devices': {}}
        self.assertEqual(C.pick_simulator(cfg), (dev, rt))

    def test_no_other_platforms_and_no_unsupported_old_runtime(self):
        for rt, v, dev in [('iOS-15-0', '15.0', 'iPhone-15'), ('tvOS-26-5', '26.5', 'iPhone-17'),
                           ('iOS-26-5', '26.5', 'Apple-TV')]:
            cfg = {'runtimes': [{'identifier': 'com.apple.CoreSimulator.SimRuntime.' + rt, 'isAvailable': True,
                                 'version': v,
                                 'supportedDeviceTypes': [{'identifier': 'com.apple.CoreSimulator.SimDeviceType.' + dev}]}]}
            with self.assertRaises(ValueError):
                C.pick_simulator(cfg)

    def test_xctest_rejects_empty_skips_and_failures(self):
        self.assertEqual(C.xctest_summary({'totalTestCount': 2, 'passedTests': 2}), {'passed': 2, 'total': 2})
        self.assertEqual(C.xctest_summary({'totalTestCount': 5, 'passedTests': 5}, 5), {'passed': 5, 'total': 5})
        with self.assertRaises(ValueError):
            C.xctest_summary({'totalTestCount': 4, 'passedTests': 4}, 5)
        for bad in ({}, {'totalTestCount': 0, 'passedTests': 0}, {'totalTestCount': 2, 'passedTests': 1},
                    {'totalTestCount': 2, 'passedTests': 2, 'skippedTests': 1},
                    {'totalTestCount': 2, 'passedTests': 2, 'failedTests': 1}):
            with self.assertRaises(ValueError):
                C.xctest_summary(bad)

    def test_product_members_cannot_escape_bundle(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            root = tmp / 'example.app'
            root.mkdir()
            (tmp / 'outside').write_bytes(b'not a bundled file')
            (root / 'link').symlink_to(tmp/'outside')
            with self.assertRaises(ValueError):
                C.regular_inside(root, 'link')
            (root / 'contents').write_bytes(b'local')
            self.assertEqual(C.regular_inside(root, 'contents'), root/'contents')

    def test_scheme_enables_both_real_test_targets_and_privacy_resource(self):
        path = P.ROOT/'platform/ios/OfflineBridge.xcodeproj'
        scheme = ET.parse(path/'xcshareddata/xcschemes/OfflineBridge.xcscheme')
        targets = {n.find('BuildableReference').get('BlueprintName')
                   for n in scheme.findall('./TestAction/Testables/TestableReference') if n.get('skipped') == 'NO'}
        self.assertEqual(targets, {'OfflineBridgeTests', 'OfflineBridgeUITests'})
        privacy = P.ROOT/'platform/ios/OfflineBridge/PrivacyInfo.xcprivacy'
        self.assertIs(plistlib.loads(privacy.read_bytes())['NSPrivacyTracking'], False)

    def test_keychain_refuses_normal_mac_user(self):
        with mock.patch.object(K.sys, 'platform', 'darwin'), mock.patch.dict(K.os.environ, clear=True), mock.patch.object(K, 'invoke') as invoke:
            with self.assertRaisesRegex(RuntimeError, 'disposable'):
                K.main(['unexecuted'])
            invoke.assert_not_called()

    def test_keychain_restores_after_child_failure(self):
        calls, selected = [], {'path': '/test/original keychain'}
        def fake(operation, *args, output=False):
            calls.append((operation, args))
            if operation == 'default-keychain':
                if output: return [selected['path']]
                selected['path'] = args[-1]
            if operation == 'list-keychains' and output: return ['/test/original keychain']
            if operation == 'create-keychain': Path(args[-1]).touch()
        with mock.patch.object(K.sys, 'platform', 'darwin'), mock.patch.dict(K.os.environ, OB_DISPOSABLE_MAC_USER='1'), \
             mock.patch.object(K, 'invoke', side_effect=fake), mock.patch.object(K.subprocess, 'run', side_effect=OSError('fixture failure')):
            with self.assertRaisesRegex(OSError, 'fixture failure'):
                K.main(['unexecuted'])
        self.assertEqual(selected['path'], '/test/original keychain')
        self.assertEqual(calls[-3][0], 'list-keychains')
        self.assertEqual(calls[-3][1][-1], '/test/original keychain')
        self.assertEqual(calls[-1][0], 'delete-keychain')

    def test_mac_native_core_gate_aggregation_continues_and_fails_closed(self):
        script = (HERE/'apple-ci.sh').read_text()
        start = script.index('    core_failed=0\n')
        end = script.index('    bash platform/macos/build.sh', start)
        gates = script[start:end]
        # Run the production shell fragment with a controlled go command.
        # Model the independent strict bundle step as a sentinel; verify
        # failures survive it, and that production returns the same status.
        finish = script.index('    exit "$core_failed"\n', end)
        self.assertLess(script.index('    bash platform/macos/smoke.sh "$app"', end), finish)
        return_line = script[finish:].splitlines()[0]
        fixture = r'''
go() {
  case "$*" in
    vet*) name=go-vet ;;
    *-race*) name=go-race ;;
    *) name=go-test ;;
  esac
  test "$name" != "$FAIL_NATIVE"
}
'''
        for fail in ('', 'go-vet', 'go-test', 'go-race'):
            with self.subTest(fail=fail):
                proc = subprocess.run(['bash', '-euo', 'pipefail', '-c',
                                       fixture + gates + '\necho BUNDLE_ATTEMPTED\n' + return_line],
                                      env={**K.os.environ, 'FAIL_NATIVE': fail}, text=True, capture_output=True)
                self.assertEqual(proc.returncode, int(bool(fail)), proc.stderr)
                self.assertIn('BUNDLE_ATTEMPTED', proc.stdout)
                for gate in ('go-vet', 'go-test', 'go-race'):
                    if gate == fail:
                        self.assertIn('FAIL ' + gate, proc.stderr)
                    else:
                        self.assertIn('PASS ' + gate, proc.stdout)

    def test_source_only_apple_allowlist(self):
        for key in P.APPLE_SOURCES:
            self.assertTrue(P.want(P.ROOT / key))
        for key in ('platform/ios/OfflineBridge/Unreviewed.plist', 'platform/macos/secret.mobileprovision',
                    'platform/ios/OfflineBridge.xcodeproj/xcuserdata/account.plist', 'platform/macos/private/a.swift',
                    'platform/macos/DerivedData/App.app/Info.plist'):
            self.assertFalse(P.want(P.ROOT / key))
        for key in ('platform/ios/../else/a.m', 'platform/macos/build/Info.plist', 'platform/ios/.keys/identity.h',
                    'platform/ios/Credentials.p8', 'platform/ios/Tests.xcresult/Info.plist'):
            self.assertFalse(P.approved_apple_path(key))
        paths = json.loads((HERE/'apple-source-files.json').read_text())
        self.assertEqual(paths, sorted(set(paths)), 'Manifest must be sorted and duplicate-free')


if __name__ == '__main__':
    unittest.main()
