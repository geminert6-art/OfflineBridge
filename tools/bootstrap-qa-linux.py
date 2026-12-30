#!/usr/bin/env python3
"""Recover pinned optional browser/axe/7-Zip QA tools; no system or runtime app changes."""
import argparse,base64,hashlib,json,platform,subprocess,tarfile,zipfile
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1];CACHE=ROOT/'.toolchain';D=CACHE/'downloads';LOCK=json.loads((ROOT/'tools/qa-toolchains-linux-x64.json').read_text())
def digest(p,alg='sha256'):
 with p.open('rb') as f:return hashlib.file_digest(f,alg).digest()
def install(r):
 name=r['name'];f=D/r['file']
 def verified(path):return path.is_file() and path.stat().st_size==r['bytes'] and digest(path).hex()==r['sha256']
 if not f.exists():
  tmp=D/(r['file']+'.part')
  subprocess.run(['curl','-fLsS','--proto','=https','--proto-redir','=https','--retry','2','--max-time','300',r['url'],'-o',str(tmp)],check=True)
  if not verified(tmp):raise SystemExit('Verification failed: '+name)
  tmp.replace(f)
 if not verified(f):raise SystemExit('Corrupt cached QA archive: '+name)
 if 'integrity' in r and 'sha512-'+base64.b64encode(digest(f,'sha512')).decode()!=r['integrity']:raise SystemExit('NPM archive integrity failure')
 if name=='chrome-headless-shell':
  s=CACHE/'ui-browser';ex=s/'chrome-headless-shell-linux64/chrome-headless-shell'
  if not ex.is_file():
   s.mkdir(exist_ok=True);subprocess.run(['unzip','-qt',str(f)],check=True);subprocess.run(['unzip','-qo',str(f),'-d',str(s)],check=True)
  out=subprocess.check_output([str(ex),'--version'],text=True);assert r['version'] in out
 elif name=='axe-core':
  with tarfile.open(f) as t:data=t.extractfile('package/axe.min.js').read()
  if hashlib.sha256(data).hexdigest()!=r['bundleSha256']:raise SystemExit('axe bundle digest mismatch')
  (CACHE/'ui-axe.min.js').write_bytes(data)
 elif name=='7zip':
  s=CACHE/'test-runners';s.mkdir(exist_ok=True);subprocess.run(['dpkg-deb','-x',str(f),str(s)],check=True)
 elif name=='prettier':
  s=CACHE/'ui-format';s.mkdir(exist_ok=True)
  with tarfile.open(f) as t:
   for m in t.getmembers():
    parts=Path(m.name).parts
    if not parts or parts[0]!='package' or len(parts)<2:continue
    if '..' in parts or m.issym() or m.islnk():raise SystemExit('Unexpected formatter archive link/path')
    to=s.joinpath(*parts[1:])
    if m.isdir():to.mkdir(parents=True,exist_ok=True)
    elif m.isfile():to.parent.mkdir(parents=True,exist_ok=True);to.write_bytes(t.extractfile(m).read());to.chmod(m.mode&0o777)
 elif name=='ruff':
  s=CACHE/'ui-format-python/bin';s.mkdir(parents=True,exist_ok=True)
  with zipfile.ZipFile(f) as z:
   n=next(n for n in z.namelist() if n.endswith('/scripts/ruff'));(s/'ruff').write_bytes(z.read(n));(s/'ruff').chmod(0o755)
 else:raise SystemExit('Unreviewed QA tool')
 print(f'{name} {r["version"]}: pinned bytes verified and tool ready')
def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--formatters',action='store_true');a=p.parse_args()
 if platform.system()!='Linux' or platform.machine() not in ('x86_64','AMD64'):raise SystemExit('Linux x86-64 only')
 D.mkdir(parents=True,exist_ok=True)
 for r in LOCK['archives']:
  if r['name'] in ('prettier','ruff') and not a.formatters:continue
  install(r)
if __name__=='__main__':main()
