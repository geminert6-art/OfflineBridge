#!/usr/bin/env python3
"""Focused independent QC: real recovered CLI, literal path consent + revoked link & keyboard."""
from __future__ import annotations
import argparse, datetime, json, pathlib, re, tempfile, time, traceback
from playwright.sync_api import sync_playwright, expect
from live_acceptance import Peer, pairing, fingerprint
from browser_acceptance import new_ui_link
P=pathlib.Path

def main():
    ap=argparse.ArgumentParser()
    ap.add_argument('--binary',type=P,required=True);ap.add_argument('--chrome',type=P,required=True);ap.add_argument('--output',type=P,required=True);ap.add_argument('--axe',type=P,required=True);ap.add_argument('--expected-sha',default='5d162bdbdb34dbb0825edc99747faf2358f59e382f54d457e6dd9d74dc515a68');ap.add_argument('--check-scroll',action='store_true')
    ns=ap.parse_args();ns.output.mkdir(parents=True,exist_ok=True)
    report={'kind':'Independent exact candidate production CLI + actual Chromium (two synthetic local peers)','binary':fingerprint(ns.binary),'utc':datetime.datetime.now(datetime.timezone.utc).isoformat(),'checks':[],'axe':[],'pathEvidence':{},'runtimeErrors':[],'outsideRequests':[]}
    assert report['binary']['sha256']==ns.expected_sha
    st=time.monotonic();a=b=None
    def save():
        report['elapsedSeconds']=round(time.monotonic()-st,3)
        report['counts']={s:sum(x['status']==s for x in report['checks']) for s in ['PASS','FAIL']}
        (ns.output/'r8-browser-report.json').write_text(json.dumps(report,indent=2,ensure_ascii=False))
    def ok(label,v=True,detail=None):
        row={'name':label,'status':'PASS' if v else 'FAIL'}
        if detail is not None:row['detail']=detail
        report['checks'].append(row);print(row['status'],label,detail or '',flush=True);save()
        if not v:raise AssertionError(label)
    def button(p,t):return p.get_by_role('button',name=t,exact=True)
    def heading(p,t):p.get_by_role('heading',name=t,exact=True).wait_for(timeout=20000)
    def nav(p,t):p.get_by_role('navigation',name='Workspace').get_by_role('button',name=t,exact=True).click()
    def close(p):
        if p.locator('dialog').is_visible():p.keyboard.press('Escape');expect(p.locator('dialog')).not_to_be_visible()
    def snap(p,t):p.screenshot(path=str(ns.output/(t+'.png')),animations='disabled',full_page=False)
    def axe(p,t):
        p.evaluate(ns.axe.read_text())
        values=p.evaluate("""async()=> (await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa']}})).violations.map(v=>({id:v.id,impact:v.impact,nodes:v.nodes.map(n=>n.target)}))""")
        report['axe'].append({'view':t,'violations':values});save();print('AXE',t,values,flush=True)
    expected_notes={' history.txt':'leading 1 space','history.txt':'','\u00a0':'whitespace-only: 1 NBSP','\u00a0\u00a0':'whitespace-only: 2 NBSP'}
    def labels(p,query,key):
        rows=p.locator(query).evaluate_all("""es=>es.map(e=>({raw:e.textContent,rendered:e.innerText,title:e.title,note:e.dataset.pathSpace||'',marker:getComputedStyle(e,'::before').content,style:getComputedStyle(e).whiteSpace,markerVisible:getComputedStyle(e,'::before').display!=='none'&&getComputedStyle(e,'::before').visibility!=='hidden',aria:e.parentElement.getAttribute('aria-label')||''}))""")
        report['pathEvidence'][key]=rows;save()
        ok(key+' exact raw labels and actual rendered four distinct markers', 
            {x['raw'] for x in rows}==set(expected_notes) and all(x['note']==expected_notes[x['raw']] and x['style']=='pre-wrap' and x['raw'] in x['title'] and (not x['note'] or (x['note'] in x['marker'] and x['markerVisible'])) for x in rows))
        if key.startswith('inventory'):
            ok(key+' accessible inventory labels disambiguate whitespace and distinguish one/two NBSP',
                all(x['aria'] and (not x['note'] or x['note'] in x['aria']) for x in rows) and len({x['aria'] for x in rows})==4)
        return rows
    try:
      with tempfile.TemporaryDirectory(prefix='independent-r8-path-') as t,sync_playwright() as pw:
        root=P(t);a=Peer(ns.binary.resolve(),root/'peer-a','QC Desk');b=Peer(ns.binary.resolve(),root/'peer-b','QC Tablet')
        pairing(a,b)
        ar=root/'work-a ';br=root/'work-b ';ar.mkdir();br.mkdir()
        sibling=root/'work-b';sibling.mkdir();(sibling/'sentinel.txt').write_bytes(b'ordinary sibling')
        originals={k:('exact original #'+str(i)).encode() for i,k in enumerate(expected_notes,1)}
        revisions={k:('independent revised #'+str(i)).encode() for i,k in enumerate(expected_notes,1)}
        for path,content in originals.items():
            (ar/path).write_bytes(content);(br/path).write_bytes(content)
        pa=a.action('addProfile',peerId=b.id,name='Exact names',root=str(ar))['id']
        pb=b.action('addProfile',peerId=a.id,name='Exact names',root=str(br))['id']
        bv=a.action('previewSync',id=pa)
        assert not bv['actions']
        for path,content in revisions.items():(ar/path).write_bytes(content)
        browser=pw.chromium.launch(executable_path=str(ns.chrome.resolve()),headless=True,args=['--no-sandbox','--disable-dev-shm-usage'])
        try:
            A=browser.new_context(viewport={'width':393,'height':852},has_touch=True,reduced_motion='reduce').new_page()
            B=browser.new_context(viewport={'width':1280,'height':800},reduced_motion='reduce',color_scheme='dark').new_page()
            for p,dev in [(A,a),(B,b)]:
                p.set_default_timeout(15000)
                p.on('pageerror',lambda e:report['runtimeErrors'].append(type(e).__name__))
                p.on('request',lambda r:report['outsideRequests'].append(re.sub(r'\?.*$','',r.url)) if not r.url.startswith(('http://127.0.0.1:','blob:','data:')) else None)
                p.goto(new_ui_link(dev));heading(p,'Transfer desk')
            ok('actual production binary and two live loopback peers with independent four-file contents')
            nav(A,'Folder links');button(A,'Preview').tap();heading(A,'Review folder changes')
            labels(A,'dialog .plan-line .row-title','preview mobile')
            snap(A,'01-preview-literal-names-mobile');axe(A,'preview literal mobile')
            A.set_viewport_size({'width':1280,'height':800});labels(A,'dialog .plan-line .row-title','preview desktop');snap(A,'02-preview-literal-names-desktop');axe(A,'preview literal desktop')
            A.set_viewport_size({'width':393,'height':852})
            if A.locator('#confirm-plan').count():A.locator('#confirm-plan').check()
            button(A,'Apply preview').tap();heading(A,'Changes queued for review');button(A,'Done').tap()
            nav(B,'Transfer desk');button(B,'Review').first.wait_for(timeout=30000);button(B,'Review').first.click();heading(B,'Review incoming files')
            # Every actual offered path still represented literally; no final file changed before receiving and applying.
            ok('no replacement before explicit incoming review, exact originals intact',all((br/k).read_bytes()==v for k,v in originals.items()))
            snap(B,'03-incoming-review-desktop');axe(B,'incoming review desktop')
            button(B,'Accept files').click();expect(B.locator('dialog')).not_to_be_visible()
            nav(B,'Folder links');button(B,'Review update').first.wait_for(timeout=30000);button(B,'Review update').first.click();heading(B,'Apply received files?')
            # All reviewed names must be distinguishable and replacements still not applied.
            ok('staged bytes not yet published to any of four exact-name targets',all((br/k).read_bytes()==v for k,v in originals.items()))
            snap(B,'04-replacement-review-desktop');axe(B,'replacement review desktop')
            if ns.check_scroll:
                region=B.locator('dialog .plan-list')
                dims=region.evaluate("e=>({h:e.clientHeight,full:e.scrollHeight,label:e.getAttribute('aria-label'),role:e.getAttribute('role'),top:e.scrollTop})")
                ok('actual replacement list contains clipped rows and meaningful accessible region name',dims['full']>dims['h'] and dims['label'] and dims['role']=='region',dims)
                for j in range(20):
                    B.keyboard.press('Tab')
                    if region.evaluate('e=>e===document.activeElement'):break
                ok('actual keyboard Tab reaches replacement scroll region with visible focus',region.evaluate("e=>e===document.activeElement && e.matches(':focus-visible') && getComputedStyle(e).outlineStyle!=='none'"),{'tabs':j+1})
                B.keyboard.press('PageDown')
                end=time.monotonic()+3
                while time.monotonic()<end and region.evaluate('e=>e.scrollTop')<=0:time.sleep(.05)
                last=region.locator('.plan-line').last
                visible=last.evaluate("e=>{const a=e.getBoundingClientRect(),b=e.closest('.plan-list').getBoundingClientRect();return a.top<b.bottom&&a.bottom>b.top}")
                ok('keyboard PageDown actually scrolls inside the replacement review and reveals previously clipped final row',region.evaluate('e=>e.scrollTop')>0 and visible)
                snap(B,'04b-keyboard-replacement-scroll-desktop')
            if B.locator('#confirm-commit').count():B.locator('#confirm-commit').check()
            button(B,'Apply received update').click();heading(B,'Folder update applied');button(B,'Done').click()
            ok('all four distinct valid names including one/two NBSP get exactly their own revised bytes',all((br/k).read_bytes()==v for k,v in revisions.items()) and all(len(b.action('listVersions',profileId=pb,path=k))==1 for k in originals))
            # Enable Safe locally; revoke with actual inactive record retained.
            b.action('setAutoMode',profileId=pb,autoMode='safe',confirmAuto=True)
            B.reload();heading(B,'Folder links')
            expect(button(B,'Policy: Apply safe changes')).to_be_visible()
            # Open profile version UI prior to actual revoke to ensure stale button handling with real UI state.
            button(B,'Versions').click();heading(B,'Version recovery')
            B.locator('.inventory-path').first.wait_for()
            labels(B,'dialog .inventory-path .row-title','inventory active desktop');snap(B,'05-inventory-active-desktop');axe(B,'inventory active desktop')
            b.action('revoke',peerId=a.id)
            # User may have an old open dialog with a version selection; it must not reauthorize.
            B.locator('.inventory-path').filter(has=B.locator('[data-path-space="leading 1 space"]')).first.click()
            expect(B.locator('dialog .form-error')).not_to_be_empty()
            ok('open linked inventory cannot continue a version lookup once peer revoked')
            close(B)
            B.reload();heading(B,'Folder links')
            ok('inactive grant metadata remains but Preview disabled, Policy and linked Versions absent; no Safe-active headline',
                len(b.state()['profiles'])==1 and b.state()['profiles'][0]['enabled'] is False and
                button(B,'Preview').is_disabled() and B.get_by_role('button',name=re.compile('^Policy:')).count()==0 and button(B,'Versions').count()==0 and B.get_by_text('Preview first. Apply second.',exact=True).is_visible())
            button(B,'Scope').click();heading(B,'Sharing scope')
            expect(B.locator('dialog')).to_contain_text('disabled and grants no network access')
            snap(B,'06-revoked-scope-desktop');axe(B,'revoked scope desktop')
            close(B);B.set_viewport_size({'width':393,'height':852})
            snap(B,'07-revoked-station-mobile');axe(B,'revoked folder page mobile')
            # Real keyboard Tab traversal after pointer activity. No programmatic focus.
            c=button(B,'Recover versions from a folder')
            reached=False
            for i in range(45):
                B.keyboard.press('Tab')
                if c.evaluate('e=>e===document.activeElement'):
                    reached=True;break
            ok('actual keyboard Tab reaches standalone recovery control with visible focus ring', reached and c.evaluate("e=>e.matches(':focus-visible') && getComputedStyle(e).outlineStyle!=='none' && parseFloat(getComputedStyle(e).outlineWidth)>0"), {'tabs':i+1})
            snap(B,'08-keyboard-focus-mobile')
            B.keyboard.press('Enter');heading(B,'Recover versions from a folder')
            B.keyboard.press('Escape');expect(B.locator('dialog')).not_to_be_visible()
            ok('keyboard Enter opens the selected control; Escape returns focus to originating control',c.evaluate('e=>e===document.activeElement'))
            B.keyboard.press('Enter');heading(B,'Recover versions from a folder')
            B.locator('#recovery-root').fill(str(br));expect(button(B,'Browse local versions')).to_be_disabled()
            B.locator('#recovery-consent').check()
            with B.expect_response(lambda r:r.url.endswith('/api/action') and (r.request.post_data_json or {}).get('action')=='startLocalRecovery') as response:
                button(B,'Browse local versions').click()
            g=response.value.json();heading(B,'Version recovery')
            B.locator('.inventory-path').first.wait_for()
            ok('separately selected literal local root after revoke has no network-linked or Safe overlap',g['folder']==str(br) and not g['linkedFolder'] and not g['autoMayShare'])
            labels(B,'dialog .inventory-path .row-title','inventory revoked mobile')
            snap(B,'09-revoked-local-inventory-mobile');axe(B,'revoked local inventory mobile')
            # Choose one NBSP-only path via accessible marker label; payload must remain exact NBSP.
            B.get_by_role('button',name=re.compile(r'Show versions of.*whitespace-only: 1 NBSP$')).click();heading(B,'Retained versions')
            button(B,'Recover…').click();heading(B,'Recover a separate copy')
            ok('no stale Safe checkbox after disabling peer grant',B.locator('#confirm-linked-restore').count()==0)
            B.locator('#restore-target').fill(' recovered NBSP-one.bin')
            with B.expect_response(lambda r:r.url.endswith('/api/action') and (r.request.post_data_json or {}).get('action')=='restoreVersion') as restored:
                button(B,'Recover copy').click()
            exact=restored.value.request.post_data_json
            expect(B.locator('dialog')).not_to_be_visible()
            ok('marker-based one-NBSP selection restored correct original and exact target wire values, no other file changed',
                restored.value.ok and exact['path']=='\u00a0' and exact['targetPath']==' recovered NBSP-one.bin' and (br/' recovered NBSP-one.bin').read_bytes()==originals['\u00a0'] and all((br/k).read_bytes()==revisions[k] for k in originals) and not (sibling/' recovered NBSP-one.bin').exists() and not (ar/' recovered NBSP-one.bin').exists())
            end=time.monotonic()+5
            while time.monotonic()<end:
                code,_=b.request('/api/action','POST',{'action':'historyPaths','recoveryId':g['id']})
                if code==400:break
                time.sleep(.04)
            ok('successful recovery closes temporary authorization and preserves revoked status',code==400 and not b.state()['peers'] and b.state()['profiles'][0]['enabled'] is False)
            ok('actual runtime keeps all rendered requests local and generates no browser script errors',not report['runtimeErrors'] and not report['outsideRequests'])
            ok('all six+ real-screen automated WCAG A/AA audits pass',len(report['axe'])>=7 and not any(x['violations'] for x in report['axe']))
        finally:browser.close();a.close();b.close()
    except Exception as e:
        if not any(x['status']=='FAIL' for x in report['checks']):report['checks'].append({'name':'actual browser workflow/harness exception','status':'FAIL','detail':type(e).__name__})
        print('FAIL',type(e).__name__,[(P(x.filename).name,x.lineno,x.name) for x in traceback.extract_tb(e.__traceback__)],flush=True)
    finally:
        if a:a.close()
        if b:b.close()
        save();print('TOTAL',report['counts'],flush=True)
    return bool(report['counts']['FAIL'])
if __name__=='__main__':raise SystemExit(main())
