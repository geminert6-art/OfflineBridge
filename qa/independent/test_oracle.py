"""Validate the QC oracle itself, not the product. Run: python3 -m unittest discover -s qa/independent -p test_oracle.py"""
import tempfile
import unittest
from pathlib import Path
from fixtures import create, difference, inventory

class QCOracle(unittest.TestCase):
    def test_equal_then_corruption(self):
        with tempfile.TemporaryDirectory() as d:
            r = Path(d)
            a, b = r/'a', r/'b'
            create(a, 1)
            create(b, 1)
            sa, sb = inventory(a), inventory(b)
            self.assertEqual(len(sa), 38)
            self.assertEqual(sa['stream.bin']['bytes'], (1 << 20) + 31)
            self.assertFalse(any(difference(sa, sb).values()))
            (b/'empty.bin').write_bytes(b'1')
            self.assertEqual(difference(sa,inventory(b))['different'], ['empty.bin'])
            (b/'empty.bin').unlink()
            (b/'extra.txt').write_text('x')
            dif = difference(sa,inventory(b))
            self.assertEqual(dif['missing'],['empty.bin'])
            self.assertEqual(dif['extra'],['extra.txt'])

    def test_refuses_existing_path(self):
        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(FileExistsError):
                create(Path(d), 0)

    def test_reject_non_directory(self):
        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(SystemExit): inventory(Path(d)/'missing')


if __name__ == '__main__': unittest.main()
