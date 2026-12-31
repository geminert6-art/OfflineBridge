#!/usr/bin/env python3
"""End-to-end checks against the shipped app bundle. Use synthetic private data only."""
import http.cookiejar
import json
import pathlib
import select
import subprocess
import sys
import tempfile
import urllib.request
import urllib.parse


def launch(path, args):
    return subprocess.Popen([str(path), *args], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, close_fds=True)


def receipt(p):
    if not select.select([p.stdout], [], [], 40)[0]:
        raise AssertionError('timed out waiting for local service')
    line = p.stdout.readline(8193)
    if not line or len(line) > 8192:
        raise AssertionError('service did not return a bounded readiness record')
    r = json.loads(line)
    u = urllib.parse.urlsplit(r['url'])
    assert u.scheme == 'http' and u.hostname == '127.0.0.1' and u.port and u.path == '/' and not u.username
    return r


def core(app):
    helper = app / 'Contents/Helpers/offlinebridge-core'
    # Use the actual physical directory, not Darwin's /var -> /private/var spelling.
    with tempfile.TemporaryDirectory(prefix='OfflineBridge.Mac.smoke.') as base:
        root = pathlib.Path(base).resolve()
        private = root / 'State'; inbox = root / 'Inbox'
        args = ['--state-dir',str(private),'--inbox',str(inbox),'--disable-discovery',
                '--listen','127.0.0.1:0','--no-open','--ready-json','--parent-lease']
        p = launch(helper,args); secondary = None
        try:
            a = receipt(p); assert a['pid'] == p.pid and not a['reopened']
            secondary = launch(helper,args); b = receipt(secondary); secondary.stdin.close(); assert secondary.wait(10)==0
            assert b['reopened'] and b['pid']==p.pid and b['deviceId']==a['deviceId'] and b['url'] != a['url']
            # Keep all session tokens and cookies in process memory. No proxy or logs.
            client = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
            with client.open(b['url'],timeout=5) as r: assert r.status == 200 and b'OfflineBridge' in r.read()
            u = urllib.parse.urlsplit(b['url']); origin = 'http://' + u.netloc
            with client.open(origin + '/api/state',timeout=5) as r: s = json.load(r)
            assert s['capabilities']['platform']=='darwin' and s['capabilities']['nativeFolderPicker'] and s['capabilities']['openInbox']
            p.stdin.close()  # Native window closes/dies: no orphan, no PID signaling.
            assert p.wait(12)==0
            # A fresh process must recover the same Keychain-protected device.
            p = launch(helper,args); c=receipt(p); assert c['deviceId']==a['deviceId'] and not c['reopened']
            with client.open(c['url'],timeout=5) as r: assert r.status==200
            u=urllib.parse.urlsplit(c['url']); origin='http://'+u.netloc
            req=urllib.request.Request(origin+'/api/action',data=b'{"action":"quit"}',headers={'Origin':origin,'Content-Type':'application/json'})
            with client.open(req,timeout=5) as r: assert r.status==200
            assert p.wait(12)==0
            assert not (private/'.offlinebridge-desktop-session-v1').exists()
        finally:
            for q in (p,secondary):
                if q is None: continue
                if q.stdin and not q.stdin.closed: q.stdin.close()
                if q.poll() is None:
                    q.terminate()
                    try: q.wait(8)
                    except subprocess.TimeoutExpired: q.kill(); q.wait(3)
                if q.stdout and not q.stdout.closed: q.stdout.close()


if __name__=='__main__':
    app=pathlib.Path(sys.argv[1]); core(app)
    print('Universal app: ownership, authenticated UI, re-open, parent lease, identity restart and quit PASS',flush=True)
    subprocess.run([str(app/'Contents/MacOS/OfflineBridge'),'--smoke'],check=True,timeout=110)
