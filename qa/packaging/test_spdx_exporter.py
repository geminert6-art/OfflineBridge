#!/usr/bin/env python3
"""Offline package metadata helper tests using only synthetic files."""
import runpy,stat,tempfile,unittest,zipfile
from pathlib import Path
M=runpy.run_path(str(Path(__file__).resolve().parents[2]/'tools/package-sbom.py'),run_name='exporter')
class ExporterTests(unittest.TestCase):
 def document(self):return M['Document']('1.0.0-rc.99','0'*64,'2026-01-01T00:00:00Z','historical')
 def test_known_relationships(self):
  d=self.document();root=d.package('TestProduct','Synthetic','1.0.0','APPLICATION',license_id='Apache-2.0')
  child=d.package('TestLibrary','Library','2.0','LIBRARY',license_id='MIT')
  d.relate('SPDXRef-DOCUMENT','DESCRIBES',root);d.relate(root,'DEPENDS_ON',child)
  r=d.finish(root);self.assertEqual(r['spdxVersion'],'SPDX-2.3');self.assertEqual(len(r['packages']),2);self.assertEqual(len(r['relationships']),2);self.assertNotIn('checksums',r['packages'][0])
 def test_dangling_relationship(self):
  d=self.document();r=d.package('TestProduct','Synthetic');d.relate(r,'DEPENDS_ON','SPDXRef-Missing')
  with self.assertRaisesRegex(ValueError,'Dangling'):d.finish(r)
 def test_digest_verifies_actual_bytes(self):
  with tempfile.TemporaryDirectory() as t:
   f=Path(t)/'synthetic.bin';f.write_bytes(b'fixture');record={'bytes':7,'sha256':M['file_sha'](f)};self.assertEqual(M['checked_file'](f,record)['sha256'],record['sha256'])
   record['sha256']='0'*64
   with self.assertRaisesRegex(ValueError,'differs'):M['checked_file'](f,record)
 def test_private_path_and_case_ambiguity(self):
  with tempfile.TemporaryDirectory() as t:
   f=Path(t)/'synthetic.zip'
   for names in [['../escape.txt'],['folder/../escape.txt'],['folder/.AWS/credentials.txt'],['folder/signing.p12'],['folder/a.txt','Folder/A.txt']]:
    with zipfile.ZipFile(f,'w') as z:
     for n in names:z.writestr(n,b'synthetic')
    with self.assertRaises(ValueError):M['safe_archive_entries'](f)
 def test_symlink_entry_rejected(self):
  with tempfile.TemporaryDirectory() as t:
   f=Path(t)/'synthetic.zip'
   with zipfile.ZipFile(f,'w') as z:
    i=zipfile.ZipInfo('link.txt');i.create_system=3;i.external_attr=(stat.S_IFLNK|0o777)<<16;z.writestr(i,'../outside')
   with self.assertRaisesRegex(ValueError,'linked ZIP'):M['safe_archive_entries'](f)
 def test_safe_archive(self):
  with tempfile.TemporaryDirectory() as t:
   f=Path(t)/'synthetic.zip'
   with zipfile.ZipFile(f,'w') as z:z.writestr('fixture/README.md',b'test')
   with M['safe_archive_entries'](f) as z:self.assertEqual(z.read('fixture/README.md'),b'test')
if __name__=='__main__':unittest.main()
