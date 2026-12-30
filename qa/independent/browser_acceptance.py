#!/usr/bin/env python3
"""Independent real Chromium via production desktop entry point, synthetic devices only."""
import argparse
import contextlib
import datetime
import hashlib
import json
import pathlib
import re
import subprocess
import tempfile
import time
import traceback
import uuid
from playwright.sync_api import sync_playwright, expect
from live_acceptance import Peer, fingerprint

def new_ui_link(p:Peer):
    rd=p.loc/('browser-'+uuid.uuid4().hex+'.json')
    subprocess.run([p.binary,'--state-dir',str(p.state_dir),'--inbox',str(p.inbox),'--no-open','--ready-file',str(rd),'--listen',p.addr,'--disable-discovery'],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=12)
    info=json.loads(rd.read_text())
    rd.unlink()
    assert info['reopened'] and info['pid']==p.proc.pid
    return info['url']

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--binary',type=pathlib.Path,required=True);parser.add_argument('--chrome',type=pathlib.Path,required=True)
    parser.add_argument('--output',type=pathlib.Path,required=True);parser.add_argument('--axe',type=pathlib.Path)
    args=parser.parse_args();args.output.mkdir(parents=True,exist_ok=True)
    result={'utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'kind':'Production CLI + actual embedded web UI under desktop/mobile Chromium (Linux cloud)', 'binary':fingerprint(args.binary),'checks':[],'axe':[],'runtimeErrors':[],'outsideRequests':[]}
    reconst=[]
    def check(name,truth=True,detail=None):
        row={'name':name,'status':'PASS' if truth else 'FAIL'}
        if detail is not None:row['detail']=detail
        result['checks'].append(row);print(row['status'],name,detail or '',flush=True)
        if not truth:raise AssertionError(name)
    def screenshot(p,name):p.screenshot(path=str(args.output/name),animations='disabled',full_page=False)
    def nav(p,name):return p.get_by_role('navigation',name='Workspace').get_by_role('button',name=name,exact=True)
    def btn(p,name):return p.get_by_role('button',name=name,exact=True)
    def window(p,title):p.get_by_role('heading',name=title,exact=True).wait_for(timeout=20000)
    def audit(p,name):
        if not args.axe:return
        p.evaluate(args.axe.read_text())
        violations=p.evaluate("""async()=> (await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(x=>({id:x.id,impact:x.impact,targets:x.nodes.map(n=>n.target)}))""")
        result['axe'].append({'view':name,'violations':violations})
        print('AXE',name,violations,flush=True)
    def responsive(p):
        for w,h in [(320,640),(393,852),(720,360),(1024,768),(1440,900)]:
            p.set_viewport_size({'width':w,'height':h})
            dims=p.evaluate('({w:innerWidth,scroll:document.documentElement.scrollWidth})')
            check(f'layout has no document x overflow at {w}x{h}',dims['scroll']<=dims['w']+1,dims)
    start=time.monotonic()
    a=b=None
    try:
        with tempfile.TemporaryDirectory(prefix='offbridge-browser-independent-') as temp, sync_playwright() as pw:
            root=pathlib.Path(temp)
            a=Peer(args.binary.resolve(),root/'a','Desk studio')
            b=Peer(args.binary.resolve(),root/'b','Field tablet')
            browser=pw.chromium.launch(executable_path=str(args.chrome.resolve()),headless=True,args=['--no-sandbox','--disable-dev-shm-usage'])
            try:
                desktop=browser.new_context(viewport={'width':1440,'height':900},reduced_motion='reduce',color_scheme='light')
                mobile=browser.new_context(viewport={'width':393,'height':852},device_scale_factor=2,is_mobile=True,has_touch=True,reduced_motion='reduce',color_scheme='dark')
                A=desktop.new_page();B=mobile.new_page()
                for p,own in [(A,a),(B,b)]:
                    p.set_default_timeout(15000)
                    p.on('pageerror',lambda err:result['runtimeErrors'].append(type(err).__name__))
                    p.on('request',lambda r:result['outsideRequests'].append(re.sub(r'\?.*$','',r.url)) if not r.url.startswith(('http://127.0.0.1:','data:','blob:')) else None)
                    p.goto(new_ui_link(own));window(p,'Transfer desk')
                check('production launcher reopens two actual profile UI sessions')
                screenshot(A,'desktop-fresh.png');screenshot(B,'mobile-fresh.png')
                audit(A,'desktop-empty');audit(B,'android-sized-empty-dark')            
                responsive(A)
                # Desktop keyboard first: Tab uses visible focus, modal opens/closes without a pointer.
                opener=btn(A,'Pair a device')
                opener.focus();check('primary invite has actual focus and visible outline',opener.evaluate("e=>e===document.activeElement && getComputedStyle(e).outlineStyle!=='none' && getComputedStyle(e).outlineWidth!=='0px'"))
                A.keyboard.press('Enter')
                A.locator('#qr-code').wait_for()
                A.keyboard.press('Escape')
                expect(A.locator('dialog')).not_to_be_visible()
                # A small transition may release modal in a subsequent animation frame.
                check('Escape closes pairing modal keyboard-only',A.locator('dialog').count()==0 or not A.locator('dialog').is_visible())
                # Real invite from MOBILE. QR screenshot is in memory only.
                btn(B,'Pair a device').tap();B.locator('#qr-code').wait_for()
                qr=B.locator('#qr-code').screenshot(animations='disabled')
                btn(A,'Use an invitation').click()
                A.locator('#qr-input').set_input_files({'name':'invitation.png','mimeType':'image/png','buffer':qr})
                expect(A.locator('#join-payload')).to_have_value(re.compile('.+'))
                entered=json.loads(A.locator('#join-payload').input_value())
                check('real locally encoded QR decodes exact target identity',entered['device']['id']==b.id)
                btn(A,'Request pairing').click();window(A,'Check both devices')
                btn(B,'Review request').wait_for(timeout=20000);btn(B,'Review request').tap()
                check('trust button unavailable before confirmation',btn(B,'Trust device').is_disabled())
                B.locator('#confirm-fingerprint').check()
                btn(B,'Trust device').tap()
                A.get_by_text('Pairing complete. This device is now trusted.',exact=True).wait_for(timeout=20000)
                A.keyboard.press('Escape')
                A.get_by_text('Your devices, linked.',exact=True).wait_for()
                check('real two-profile trust through QR, touch and deliberate confirmation',bool(a.peer(b) and b.peer(a)))
                screenshot(A,'desktop-paired.png');screenshot(B,'mobile-paired.png')
                audit(A,'desktop-paired');audit(B,'mobile-paired')
                payload=b'Independent real browser text selected for transfer only\r\n' + bytes(range(256))*137
                Bbox=b.inbox/'notes-browser.txt'
                A.locator('#file-input').set_input_files([{'name':'notes-browser.txt','mimeType':'text/plain','buffer':payload},{'name':'zero-length.bin','mimeType':'application/octet-stream','buffer':b''}])
                expect(btn(A,'Send offer')).to_be_enabled()
                screenshot(A,'desktop-selected.png')
                btn(A,'Send offer').click()
                btn(B,'Review').first.wait_for(timeout=30000);btn(B,'Review').first.tap();window(B,'Review incoming files')
                check('actual file review shows selected names and no pre-accept final bytes',not Bbox.exists() and B.get_by_text('notes-browser.txt',exact=True).is_visible())
                screenshot(B,'mobile-review.png');audit(B,'mobile-confirm-receive')
                btn(B,'Accept files').tap()
                expect(B.locator('dialog')).not_to_be_visible()
                until=time.monotonic()+30
                while time.monotonic()<until:
                    if Bbox.exists() and (b.inbox/'zero-length.bin').exists():break
                    time.sleep(.075)
                check('browser-selected bytes and empty file arrive exactly',Bbox.exists() and Bbox.read_bytes()==payload and (b.inbox/'zero-length.bin').stat().st_size==0)
                nav(B,'Activity').tap();B.locator('.log-row').get_by_text('Completed',exact=True).first.wait_for(timeout=15000)
                screenshot(B,'mobile-complete-ledger.png');audit(B,'mobile-completed-activity')
                nav(A,'Activity').click();A.locator('.log-row').get_by_text('Completed',exact=True).first.wait_for(timeout=15000)
                screenshot(A,'desktop-complete-ledger.png');audit(A,'desktop-completed-activity')
                # Actual explicit decline should never publish the new file.
                nav(A,'Transfer desk').click();nav(B,'Transfer desk').tap()
                A.locator('#file-input').set_input_files({'name':'declined-browser.txt','mimeType':'text/plain','buffer':b'Do not publish'})
                btn(A,'Send offer').click()
                btn(B,'Review').first.wait_for(timeout=30000);btn(B,'Review').first.tap();window(B,'Review incoming files')
                # Use exact live control name recorded, not unsupported test fixture.
                decline=B.get_by_role('button',name=re.compile(r'^Decline(?: files| offer)?$'))
                if decline.count()==0:decline=B.get_by_role('button',name=re.compile(r'^Reject(?: files| offer)?$'))
                decline.first.tap()
                expect(B.locator('dialog')).not_to_be_visible()
                until=time.monotonic()+10
                while time.monotonic()<until:
                    if any(o['status']=='rejected' and any(f['path']=='declined-browser.txt' for f in o['files']) for o in b.state()['offers']):break
                    time.sleep(.1)
                check('touch-driven decline leaves receiver file absent', not (b.inbox/'declined-browser.txt').exists() and any(o['status']=='rejected' and any(f['path']=='declined-browser.txt' for f in o['files']) for o in b.state()['offers']))
                # Read-only responsive test again, after transfers; check real content, not empty welcome.
                responsive(B);B.set_viewport_size({'width':393,'height':852});screenshot(B,'mobile-after-decline.png')
                nav(A,'Folder links').click();screenshot(A,'desktop-empty-links.png');audit(A,'desktop-folder-link-empty')
                nav(B,'Folder links').tap();screenshot(B,'mobile-empty-links.png');audit(B,'mobile-folder-link-empty')
                btn(A,'Preferences').click();screenshot(A,'desktop-preferences.png');audit(A,'desktop-preferences')
                check('no browser script errors',not result['runtimeErrors'])
                check('no outside-network asset or API requests from tested runtime UI',not result['outsideRequests'])
                check('automated WCAG A/AA audit on actual screens found no violations',not any(x['violations'] for x in result['axe']) and bool(result['axe']))
            finally:
                browser.close()
                a.close();b.close()
    except Exception as err:
        # Preserve exact safe test stage; never persist raw launch or invitation URLs.
        if not any(x['status']=='FAIL' for x in result['checks']):
            result['checks'].append({'name':'browser harness or live UX failure','status':'FAIL','detail':type(err).__name__})
        print('FAIL',type(err).__name__,[(pathlib.Path(x.filename).name,x.lineno,x.name) for x in traceback.extract_tb(err.__traceback__)],flush=True)
    finally:
        if a:a.close()
        if b:b.close()
        result['elapsedSeconds']=round(time.monotonic()-start,3)
        result['counts']={s:sum(x['status']==s for x in result['checks']) for s in ['PASS','FAIL']}
        (args.output/'browser-report.json').write_text(json.dumps(result,indent=2),encoding='utf-8')
    return 1 if result['counts']['FAIL'] else 0

if __name__=='__main__':raise SystemExit(main())
