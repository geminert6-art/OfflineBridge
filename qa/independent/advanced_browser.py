#!/usr/bin/env python3
"""Independent production-browser checks for R4 policy, CTA, rates and partial results."""
import argparse
import datetime
import json
import pathlib
import re
import tempfile
import time
import traceback
from playwright.sync_api import sync_playwright, expect
from browser_acceptance import new_ui_link
from live_acceptance import peers, pairing, fingerprint, wait, current_pending
from advanced_acceptance import finish_manual

def main():
    par=argparse.ArgumentParser();par.add_argument('--binary',type=pathlib.Path,required=True);par.add_argument('--chrome',type=pathlib.Path,required=True);par.add_argument('--axe',type=pathlib.Path,required=True);par.add_argument('--output',type=pathlib.Path,required=True);args=par.parse_args()
    args.output.mkdir(parents=True,exist_ok=True)
    res={'utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'binary':fingerprint(args.binary),'kind':'Actual Linux production CLI with responsive Chromium desktop and touch viewport. Native Android controls not substituted.','checks':[],'axe':[],'errors':[],'outsideRequests':[]}
    def yes(name,val=True,detail=None):
        row={'name':name,'status':'PASS' if val else 'FAIL'}
        if detail is not None:row['detail']=detail
        res['checks'].append(row);print(row['status'],name,detail or '',flush=True)
        if not val:raise AssertionError(name)
    def btn(p,label):return p.get_by_role('button',name=label,exact=True)
    def heading(p,label):p.get_by_role('heading',name=label,exact=True).wait_for(timeout=22000)
    def nav(p,label):p.get_by_role('navigation',name='Workspace').get_by_role('button',name=label,exact=True).click()
    def snap(p,name):p.screenshot(path=str(args.output/name),animations='disabled',full_page=False)
    def axe(p,label):
        p.evaluate(args.axe.read_text())
        v=p.evaluate("""async()=> (await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(x=>({id:x.id,impact:x.impact,targets:x.nodes.map(n=>n.target)}))""")
        res['axe'].append({'view':label,'violations':v})
        print('AXE',label,v,flush=True)
    def policy(p,mode):
        btn(p,'Policy: Manual only').click()
        heading(p,'Background policy')
    start=time.monotonic()
    try:
        with tempfile.TemporaryDirectory(prefix='offlinebridge-advanced-ui-') as tmp,sync_playwright() as pw:
            base=pathlib.Path(tmp)
            with peers(base,args.binary.resolve(),'policy') as (a,b):
                # Real service setup; no state or simulated platform injection.
                pairing(a,b)
                ar=base/'workspace-a';br=base/'workspace-b';ar.mkdir();br.mkdir()
                (ar/'story.txt').write_bytes(b'Common version');(br/'story.txt').write_bytes(b'Common version')
                pa=a.action('addProfile',peerId=b.id,name='Studio',root=str(ar))['id']
                pb=b.action('addProfile',peerId=a.id,name='Studio',root=str(br))['id']
                browser=pw.chromium.launch(executable_path=str(args.chrome.resolve()),headless=True,args=['--no-sandbox','--disable-dev-shm-usage'])
                try:
                    desktop=browser.new_context(viewport={'width':1440,'height':900},color_scheme='light',reduced_motion='reduce')
                    touch=browser.new_context(viewport={'width':393,'height':852},device_scale_factor=2,is_mobile=True,has_touch=True,color_scheme='dark',reduced_motion='reduce')
                    A=desktop.new_page();B=touch.new_page()
                    for p,own in [(A,a),(B,b)]:
                        p.set_default_timeout(15000)
                        p.on('pageerror',lambda e:res['errors'].append(type(e).__name__))
                        p.on('request',lambda r:res['outsideRequests'].append(re.sub(r'\?.*','',r.url)) if not r.url.startswith(('http://127.0.0.1:','data:','blob:')) else None)
                        p.goto(new_ui_link(own));heading(p,'Transfer desk')
                    # Fresh selected link only permits manual operations.
                    nav(B,'Folder links');policy(B,'off')
                    yes('Safe option disabled before matching grant preview', B.locator('input[value=safe]').is_disabled())
                    snap(B,'mobile-policy-unbound.png');axe(B,'mobile-unbound-policy')
                    B.keyboard.press('Escape')
                    a.action('previewSync',id=pa);b.action('previewSync',id=pb)
                    btn(B,'Policy: Manual only').click();heading(B,'Background policy')
                    expect(B.locator('input[value=safe]')).to_be_enabled()
                    B.locator('input[value=safe]').check()
                    yes('Safe selection exposes warning and requires deliberate consent before Save',B.locator('#auto-warning').is_visible() and btn(B,'Save policy').is_disabled())
                    snap(B,'mobile-safe-consent.png');axe(B,'mobile-safe-consent')
                    B.locator('#auto-consent').check();yes('explicit checkbox unlocks Save',btn(B,'Save policy').is_enabled())
                    btn(B,'Save policy').tap()
                    btn(B,'Policy: Apply safe changes').wait_for()
                    yes('actual UI selected Safe mode persists through service',next(x for x in b.state()['profiles'] if x['id']==pb)['autoMode']=='safe')
                    # Turn Off via real UI; preserve manual test behavior.
                    btn(B,'Policy: Apply safe changes').tap();heading(B,'Background policy')
                    B.locator('input[value=off]').check();btn(B,'Save policy').tap()
                    btn(B,'Policy: Manual only').wait_for()
                    yes('switching back to Manual stops safe standing permission',next(x for x in b.state()['profiles'] if x['id']==pb)['autoMode']=='off')

                    # Actual phone-sized sender. Full file picker production path.
                    nav(B,'Transfer desk');B.evaluate("window.scrollTo(0,0)")
                    payload=bytes(range(256))*8192
                    B.locator('#file-input').set_input_files({'name':'timed-browser.bin','mimeType':'application/octet-stream','buffer':payload})
                    expect(btn(B,'Send offer')).to_be_enabled()
                    # Browser automation should not silently scroll while taking this measurement.
                    B.evaluate("window.scrollTo(0,0)")
                    size=B.locator('[data-action=send]').evaluate("e=>{const r=e.getBoundingClientRect();return {top:Math.round(r.top),bottom:Math.round(r.bottom),viewport:innerHeight,visualViewport:Math.round(visualViewport.height),width:Math.round(r.width)}}")
                    yes('phone-sized selected-file primary CTA within initial viewport',0<=size['top'] and size['bottom']<=size['viewport']-56,size)
                    snap(B,'mobile-selected-cta.png');axe(B,'mobile-selected-cta')
                    # Configure rate via actual preferences and verify not fictional.
                    btn(B,'Preferences').tap();heading(B,'Preferences')
                    B.locator('#pref-limit').fill('128');btn(B,'Save preferences').tap()
                    expect(B.locator('dialog')).not_to_be_visible()
                    yes('outbound rate selected in actual preferences',b.state()['settings']['sendLimitKiB']==128)
                    btn(B,'Send offer').tap();btn(A,'Review').first.wait_for(timeout=22000);btn(A,'Review').first.click();heading(A,'Review incoming files')
                    btn(A,'Accept files').click();nav(B,'Activity')
                    # Progress is from committed offsets only; look for actual observed marker.
                    rate=B.locator('.log-row').get_by_text(re.compile('/s observed'))
                    rate.first.wait_for(timeout=13000)
                    rtext=rate.first.inner_text()
                    yes('running production transfer displays observed rate after acknowledged bytes','observed' in rtext and re.search(r'(KiB|MiB|B)/s',rtext) is not None,rtext)
                    snap(B,'mobile-real-speed.png');axe(B,'mobile-active-rate')
                    row=B.locator('.log-row').get_by_text('Completed',exact=True)
                    row.first.wait_for(timeout=30000)
                    yes('rate-capped transfer really publishes 2 MiB exact bytes',(a.inbox/'timed-browser.bin').read_bytes()==payload)
                    yes('completed row no longer displays an invented ongoing rate',B.locator('.log-row').get_by_text(re.compile('/s observed')).count()==0)
                    # Reset to unlimited.
                    b.action('settings',sendLimitKiB=0)
                    # Actual conflicted incoming review via user controls.
                    (ar/'story.txt').write_bytes(b'Desktop edit');(br/'story.txt').write_bytes(b'Touch edit')
                    p=a.action('previewSync',id=pa);a.action('applySync',id=pa,planId=p['planId'])
                    oB,rB=finish_manual(b,pb)[0]
                    nav(B,'Folder links');btn(B,'Review update').first.wait_for(timeout=20000);btn(B,'Review update').first.tap();heading(B,'Apply received files?')
                    choice=B.locator('select[data-resolution-index]').first
                    yes('default conflict behavior is explicitly Keep both',choice.input_value()=='keep-both')
                    B.locator('#confirm-commit').check();yes('default reviewed consent enables Apply',btn(B,'Apply received update').is_enabled())
                    choice.select_option('use-peer')
                    yes('changing conflict choice revokes previous base confirmation',not B.locator('#confirm-commit').is_checked() and btn(B,'Apply received update').is_disabled())
                    B.locator('#confirm-commit').check();yes('off-default primary choice requires second explicit checkbox',btn(B,'Apply received update').is_disabled() and B.locator('#confirm-override').is_visible())
                    snap(B,'mobile-conflict-choice.png');axe(B,'mobile-conflict-choice')
                    B.locator('#confirm-override').check();btn(B,'Apply received update').tap();heading(B,'Folder update applied')
                    yes('actual UI explicit primary resolution commits intended bytes',(br/'story.txt').read_bytes()==b'Desktop edit')
                    btn(B,'Done').tap()
                    # The first plan also queued reverse transfer; remove it by
                    # explicit cancellation to avoid mixing with partial scenario.
                    for o in a.state()['offers']:
                        if o['status'] in ('pending','approved'):a.action('cancel',id=o['id'])
                    for j in b.state()['transfers']:
                        if j['status'] not in ('completed','cancelled','rejected'):b.action('cancel',id=j['id'])
                    # Separate root for partial update; new profile unrelated.
                    cr=base/'partial-workspace-a';dr=base/'partial-workspace-b';cr.mkdir();dr.mkdir()
                    (cr/'a-first.txt').write_bytes(b'First batch payload');(cr/'z-second.txt').write_bytes(b'Second batch payload')
                    pc=a.action('addProfile',peerId=b.id,name='Partial UI',root=str(cr))['id'];pd=b.action('addProfile',peerId=a.id,name='Partial UI',root=str(dr))['id']
                    p=a.action('previewSync',id=pc);a.action('applySync',id=pc,planId=p['planId'])
                    oD,rD=finish_manual(b,pd)[0]
                    nav(B,'Folder links')
                    btn(B,'Review update').first.wait_for(timeout=20000);btn(B,'Review update').first.tap();heading(B,'Apply received files?')
                    # Programmatically mutate synthetic local destination AFTER actual user review.
                    second=rD['incoming'][1]['target'];first=rD['incoming'][0]['target']
                    (dr/second).write_bytes(b'Another local edit')
                    btn(B,'Apply received update').tap();heading(B,'Not all changes completed')
                    yes('partial UI warns prior confirmed changes may already exist',B.get_by_text(re.compile('Previously confirmed changes may already exist')).is_visible())
                    yes('actual partial receipt reports one confirmed applied file, not batch completion',B.get_by_text(re.compile('1 file applied')).is_visible() and (dr/first).read_bytes()==(cr/first).read_bytes() and (dr/second).read_bytes()==b'Another local edit')
                    snap(B,'mobile-partial-result.png');axe(B,'mobile-partial-result')
                    btn(B,'Review remaining changes').tap();heading(B,'Apply received files?')
                    yes('partial recovery reopens actual remaining reviewed file decision',B.get_by_text('already-applied',exact=True).is_visible())
                    B.keyboard.press('Escape')
                    yes('all actual advanced UI audits have no WCAG automated findings',not any(x['violations'] for x in res['axe']))
                    yes('no runtime exceptions or outside-network requests',not res['errors'] and not res['outsideRequests'])
                finally:browser.close()
    except Exception as err:
        if not any(x['status']=='FAIL' for x in res['checks']):res['checks'].append({'name':'advanced browser harness or app flow error','status':'FAIL','detail':type(err).__name__})
        print('FAIL',type(err).__name__,[(pathlib.Path(x.filename).name,x.lineno,x.name) for x in traceback.extract_tb(err.__traceback__)],flush=True)
    res['elapsedSeconds']=round(time.monotonic()-start,3);res['counts']={s:sum(x['status']==s for x in res['checks']) for s in ('PASS','FAIL')}
    (args.output/'advanced-browser-report.json').write_text(json.dumps(res,indent=2),encoding='utf-8')
    return int(bool(res['counts']['FAIL']))

if __name__=='__main__':raise SystemExit(main())
