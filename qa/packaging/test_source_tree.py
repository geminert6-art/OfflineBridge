#!/usr/bin/env python3
"""Focused synthetic checks for the release-source tree verifier (Linux/WSL)."""
import importlib.util
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import unittest
import zipfile

SCRIPT = Path(__file__).resolve().parents[2] / 'tools/verify-source-tree.py'
spec = importlib.util.spec_from_file_location('sourcetree', SCRIPT)
source = importlib.util.module_from_spec(spec)
spec.loader.exec_module(source)


class ConcordanceTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        d = Path(self.temp.name)
        self.archive = d / 'source.zip'
        self.tree = d / 'extracted'
        (self.tree / 'tools').mkdir(parents=True)
        self.inputs = [('main.go', b'package main\n', 0o644), ('tools/run.sh', b'#!/bin/sh\n', 0o755)]
        self.pack()
        for n, data, mode in self.inputs:
            path = self.tree / n
            path.write_bytes(data)
            path.chmod(mode)

    def pack(self, extras=()):
        with zipfile.ZipFile(self.archive, 'w') as z:
            for n, data, mode in [*self.inputs, *extras]:
                i = zipfile.ZipInfo('OfflineBridge-1.0.0-test/' + n)
                i.create_system = 3
                i.external_attr = (stat.S_IFREG | mode) << 16
                z.writestr(i, data)

    def ok(self):
        return source.verify(self.archive, self.tree)

    def test_verified_proof_is_repeatable_and_has_no_host_paths(self):
        p = self.ok()
        self.assertEqual(self.ok(), p)
        self.assertEqual((p['fileCount'], p['uncompressedBytes']), (2, 23))
        self.assertNotIn(self.temp.name, str(p))

    def test_edit_with_same_length(self):
        (self.tree / 'main.go').write_bytes(b'package xxxx\n')
        with self.assertRaisesRegex(ValueError, 'Contents differ'):
            self.ok()

    def test_missing_file(self):
        (self.tree / 'main.go').unlink()
        with self.assertRaisesRegex(ValueError, 'missing'):
            self.ok()

    def test_unarchived_file_and_empty_directory(self):
        extra = self.tree / 'extra'
        extra.touch()
        with self.assertRaisesRegex(ValueError, 'Extra file'):
            self.ok()
        extra.unlink(); extra.mkdir()
        with self.assertRaisesRegex(ValueError, 'directory'):
            self.ok()

    def test_executable_bit_is_not_silently_lost(self):
        (self.tree / 'tools/run.sh').chmod(0o644)
        with self.assertRaisesRegex(ValueError, 'mode'):
            self.ok()

    def test_symbolic_and_hard_links_are_refused(self):
        f = self.tree / 'main.go'
        outside = Path(self.temp.name) / 'outside'
        f.rename(outside); f.symlink_to(outside)
        with self.assertRaisesRegex(ValueError, 'Linked'):
            self.ok()
        f.unlink(); os.link(outside, f)
        with self.assertRaisesRegex(ValueError, 'Linked'):
            self.ok()

    def test_archive_alias_is_refused(self):
        self.pack([('MAIN.GO', b'', 0o644)])
        with self.assertRaisesRegex(ValueError, 'Case-colliding'):
            self.ok()

    def test_archive_traversal_is_refused(self):
        self.pack([('../outside', b'', 0o644)])
        with self.assertRaisesRegex(ValueError, 'Unsafe'):
            self.ok()

    def test_proof_cannot_change_tree_or_archive(self):
        for out in [self.tree / 'proof.json', self.archive]:
            r = subprocess.run([sys.executable, str(SCRIPT), '--archive', str(self.archive), '--tree',
                                str(self.tree), '--out', str(out)], capture_output=True, text=True)
            self.assertNotEqual(r.returncode, 0)
            self.assertIn('Source concordance failed', r.stderr)
        self.ok()


if __name__ == '__main__':
    unittest.main()
