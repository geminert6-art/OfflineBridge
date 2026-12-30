#!/usr/bin/env python3
"""Regenerate the distributable .ico from the source SVG (Inkscape + Pillow)."""
import os, subprocess, tempfile
from pathlib import Path
from PIL import Image
root=Path(__file__).resolve().parents[1]; src=root/'web/assets/mark.svg'
out=root/'platform/windows/OfflineBridge.ico'
with tempfile.TemporaryDirectory() as td:
    p=Path(td); png=p/'source.png'
    env={**os.environ,'HOME':td,'XDG_CACHE_HOME':str(p/'cache'),'XDG_CONFIG_HOME':str(p/'config'),'INKSCAPE_PROFILE_DIR':str(p/'inkscape')}
    subprocess.run(['inkscape',str(src),'--export-type=png',f'--export-filename={png}','--export-width=512','--export-height=512'],
                   check=True,env=env)
    with Image.open(png) as im:
        im=im.convert('RGBA')
        im.save(out, format='ICO', sizes=[(16,16),(24,24),(32,32),(48,48),(64,64),(128,128),(256,256)], bitmap_format='bmp')
print(out.name, out.stat().st_size,'bytes')
