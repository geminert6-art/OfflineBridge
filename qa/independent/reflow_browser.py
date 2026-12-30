#!/usr/bin/env python3
"""Independent real Chromium: short/low-vision viewport, user spacing/forced colors, keyboard receipt."""
from __future__ import annotations
import argparse, datetime, json, time, tempfile
from pathlib import Path
from playwright.sync_api import expect, sync_playwright
from live_acceptance import peers,pairing,stage_send,wait
from fixtures import fingerprint,inventory
from browser_acceptance import new_ui_link

def main():
    p=argparse.ArgumentParser();p.add_argument('--binary',type=Path,required=True);p.add_argument('--expected-sha',required=True);p.add_argument('--chrome',type=Path,required=True);p.add_argument('--output',type=Path,required=True);args=p.parse_args()
    exe=args.binary.resolve();chrome=args.chrome.resolve();out=args.output.resolve();out.mkdir(parents=True,exist_ok=True)
    report={'method':'Actual Chromium production UI; CSS viewport equivalent, NOT real display zoom or physical screen reader','utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'binary':fingerprint(exe),'checks':[],'observations':{}}
    assert report['binary']['sha256']==args.expected_sha
    def save():
        report['counts']={s:sum(x['status']==s for x in report['checks']) for s in ('PASS','FAIL')}
        (out/'reflow-report.json').write_text(json.dumps(report,indent=2)+'\n')
    def check(label,value,detail=None):
        row={'name':label,'status':'PASS' if value else 'FAIL'}
        if detail is not None:row['evidence']=detail
        report['checks'].append(row);save();print(row,flush=True)
        if not value:raise AssertionError(label)
    def tabs(page,locator):
        for i in range(60):
            page.keyboard.press('Tab')
            if locator.evaluate('e=>e===document.activeElement'):return i+1
        raise RuntimeError('keyboard traversal did not reach target')
    def focus_stats(locator):
        return locator.evaluate("""e=>{
            const b=e.getBoundingClientRect();let l=Math.max(0,b.left),t=Math.max(0,b.top),r=Math.min(innerWidth,b.right),d=Math.min(innerHeight,b.bottom);
            for(let a=e.parentElement;a;a=a.parentElement){const c=getComputedStyle(a),v=a.getBoundingClientRect();
              if(['auto','scroll','hidden','clip'].includes(c.overflowX)){l=Math.max(l,v.left);r=Math.min(r,v.right)}
              if(['auto','scroll','hidden','clip'].includes(c.overflowY)){t=Math.max(t,v.top);d=Math.min(d,v.bottom)}}
            const x=(l+r)/2,y=(t+d)/2,h=document.elementFromPoint(x,y);
            const s=getComputedStyle(e);
            return {active:e===document.activeElement,focusVisible:e.matches(':focus-visible'),outline:s.outlineStyle,hit:!!h&&e.contains(h),
            visibleWidth:Math.round(Math.max(0,r-l)),visibleHeight:Math.round(Math.max(0,d-t)),width:Math.round(b.width),height:Math.round(b.height)} }""")
    def is_shown(locator,label):
        # Let ordinary keyboard scroll animations reach their final positions before testing hit target.
        end=time.monotonic()+2;v={}
        while time.monotonic()<end:
            v=focus_stats(locator)
            if v['hit'] and v['visibleHeight']>3:break
            time.sleep(.04)
        check(label,v['active'] and v['focusVisible'] and v['outline']!='none' and v['hit'] and v['visibleWidth']>5 and v['visibleHeight']>3,v)
    try:
        with tempfile.TemporaryDirectory(prefix='independent-reflow-') as temp:
            root=Path(temp);source=root/'source';source.mkdir()
            for i in range(9):(source/f'Chapter {i+1:02d}.txt').write_text('Fictional chapter '+str(i))
            n='Field notes December 2026.txt';(source/n).write_bytes(b'Kumusta, offline.');digest=fingerprint(source/n)['sha256']
            with peers(root,exe,'reflow') as (a,b),sync_playwright() as pw:
                pairing(a,b);jid,offer=stage_send(a,b,source)
                with pw.chromium.launch(executable_path=str(chrome),headless=True,args=['--no-sandbox','--disable-dev-shm-usage']) as browser:
                    p=browser.new_page(viewport={'width':320,'height':256},forced_colors='active',reduced_motion='reduce')
                    p.goto(new_ui_link(b));p.get_by_role('heading',name='Transfer desk',exact=True).wait_for()
                    # Test a user's common accessibility stylesheet, not product source.
                    p.add_style_tag(content='* {line-height:1.5!important;letter-spacing:.12em!important;word-spacing:.16em!important} p {margin-bottom:2em!important}')
                    actual=p.evaluate("({width:innerWidth,height:innerHeight,forced:matchMedia('(forced-colors: active)').matches,doc:document.documentElement.scrollWidth,shell:document.querySelector('.shell').scrollWidth,shellWidth:document.querySelector('.shell').clientWidth})")
                    check('actual CSS viewport 320 x 256 and forced colors active',actual['width']==320 and actual['height']==256 and actual['forced'],actual)
                    check('transfer desk without horizontal document or workspace scrolling, with added text spacing',actual['doc']<=321 and actual['shell']<=actual['shellWidth']+1,actual)
                    review=p.get_by_role('button',name='Review',exact=True).first;review.wait_for()
                    report['observations']['tabsToReview']=tabs(p,review);is_shown(review,'real Tab reveals and focuses incoming Review on short-height transfer desk')
                    p.keyboard.press('Enter');p.get_by_role('heading',name='Review incoming files',exact=True).wait_for()
                    pane=p.locator('dialog')
                    layout=pane.evaluate('e=>({visible:e.clientWidth,content:e.scrollWidth,viewportHeight:innerHeight,h:e.clientHeight,full:e.scrollHeight})')
                    check('receipt dialog needs only vertical scrolling after text reflow',layout['content']<=layout['visible']+1 and layout['h']<=256,layout)
                    search=pane.get_by_role('searchbox');tabs(p,search);is_shown(search,'actual Tab scrolls the receipt search field into view')
                    p.keyboard.type('December');expect(pane.locator('.manifest-file')).to_have_count(1)
                    row=pane.locator('.manifest-file summary');tabs(p,row);is_shown(row,'matching path row is visibly keyboard focused')
                    p.keyboard.press('Enter');expect(pane.locator('details[open]')).to_have_count(1)
                    check('exact path and independent SHA are present after keyboard expansion',row.get_attribute('aria-label').startswith('File: '+n) and pane.get_by_text(digest,exact=True).count()==1)
                    dims=pane.evaluate('e=>({w:e.clientWidth,sw:e.scrollWidth,dw:document.documentElement.scrollWidth})')
                    check('expanded full SHA and filename do not create horizontal dialog overflow',dims['sw']<=dims['w']+1 and dims['dw']<=321,dims)
                    decline=pane.get_by_role('button',name='Decline',exact=True);tabs(p,decline);is_shown(decline,'actual Tab reveals and focuses safe Decline despite short viewport and text spacing')
                    p.screenshot(path=str(out/'receipt-keyboard-forced-colors.png'),animations='disabled')
                    p.keyboard.press('Enter');expect(pane).not_to_be_visible()
                    wait(lambda:b.offer(offer['id']).get('status')=='rejected','receiver confirms decline')
                    check('keyboard Decline dismisses review and writes zero files',not inventory(b.inbox) and b.offer(offer['id'])['status']=='rejected')
    except Exception as e:
        if not any(x['status']=='FAIL' for x in report['checks']):report['checks'].append({'name':'fixture or runtime stopped before completing all gates','status':'FAIL','detail':type(e).__name__})
        print(type(e).__name__,flush=True)
    save();print('TOTAL',report['counts']);return bool(report['counts']['FAIL'])
if __name__=='__main__':raise SystemExit(main())
