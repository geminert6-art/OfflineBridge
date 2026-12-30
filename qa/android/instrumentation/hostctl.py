#!/usr/bin/env python3
"""Disposable Android emulator synthetic host peer only; never reads user folders."""
import sys,json,os,http.cookiejar,urllib.request,urllib.parse,pathlib,re
RUN=pathlib.Path(os.environ['OB_HOST_RUN']).resolve()
if not (RUN/'.offlinebridge-qa').is_file():raise SystemExit('Refusing unmarked non-QA host state')
cookies=http.cookiejar.MozillaCookieJar(str(RUN/'ui-cookies.txt'))
if (RUN/'ui-cookies.txt').exists():cookies.load(ignore_discard=True,ignore_expires=False)
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),urllib.request.HTTPCookieProcessor(cookies))
ready=json.loads((RUN/'ready.json').read_text());origin=ready['url'].split('/?',1)[0].rstrip('/')
assert re.fullmatch(r'http://127\.0\.0\.1:[0-9]{1,5}',origin),'unexpected synthetic host UI origin'
def get(path):return json.loads(opener.open(origin+path,timeout=20).read())
def action(action_name,**data):
 req=urllib.request.Request(origin+'/api/action',data=json.dumps({'action':action_name,**data}).encode(),headers={'Content-Type':'application/json','Origin':origin});return json.loads(opener.open(req,timeout=60).read())
def stage(path):
 b=path.read_bytes();q=urllib.parse.urlencode({'name':path.name,'size':len(b),'group':'android-virtual-test'});req=urllib.request.Request(origin+'/api/stage?'+q,data=b,headers={'Content-Type':'application/octet-stream','Origin':origin});return json.loads(opener.open(req,timeout=60).read())
def main():
 mode=sys.argv[1]
 if mode=='init':
  opener.open(ready['url'],timeout=20).read();cookies.save(ignore_discard=True);os.chmod(RUN/'ui-cookies.txt',0o600);print('HOST_UI_AUTHENTICATED',ready['deviceId'],ready['peerAddress'])
 elif mode=='invite':
  v=action('createInvite')['invitation'];v['address']='10.0.2.2:'+ready['peerAddress'].rsplit(':',1)[1];(RUN/'invite.json').write_text(json.dumps(v,separators=(',',':'),ensure_ascii=False));os.chmod(RUN/'invite.json',0o600);print('INVITATION_CREATED_FOR_EMULATOR',v['device']['id'],v['address'],v['expiresAt'])
 elif mode=='pair-file':
  v=json.loads(pathlib.Path(sys.argv[2]).read_text());v['address']=sys.argv[3];print(action('pair',invitation=v))
 elif mode=='state':
  s=get('/api/state');print(json.dumps({k:s.get(k) for k in ('self','peers','pairRequests','offers','transfers','profiles','auto')},indent=2))
 elif mode=='approve':
  peer=sys.argv[2];s=get('/api/state');p=[x for x in s['pairRequests'] if x['id']==peer and x['status']=='pending' and x['direction']=='incoming'];assert len(p)==1;print(action('approvePair',id=peer))
 elif mode=='update':print(action('updateAddress',peerId=sys.argv[2],address=sys.argv[3]))
 elif mode=='accept':
  oid=sys.argv[2];s=get('/api/state');assert len([x for x in s['offers'] if x['id']==oid and x['status']=='pending'])==1;print(action('accept',id=oid))
 elif mode=='link':print(action('addProfile',peerId=sys.argv[2],name='Native sync smoke',root=sys.argv[3]))
 elif mode=='profile-add':print(action('addProfile',peerId=sys.argv[2],root=sys.argv[3],name=sys.argv[4],exclusions=sys.argv[5:]))
 elif mode=='preview':print(json.dumps(action('previewSync',id=sys.argv[2]),indent=2))
 elif mode=='apply':print(action('applySync',id=sys.argv[2],planId=sys.argv[3]))
 elif mode=='policy':
  policy=sys.argv[3];assert policy in ('off','review','safe');print(action('setAutoMode',profileId=sys.argv[2],autoMode=policy,confirmAuto=policy=='safe'))
 elif mode=='check-now':print(action('checkAuto',profileId=sys.argv[2]))
 elif mode=='review-commit':
  oid,name,expected=sys.argv[2:5];review=action('reviewIncoming',id=oid);rows=review.get('incoming',[]);assert len(rows)==1;f=rows[0].get('file',{});assert rows[0].get('target')==name and f.get('sha256')==expected;print(action('commitIncoming',profileId=review['profileId'],planId=review['planId']))
 elif mode=='send':
  peer=sys.argv[2];path=pathlib.Path(sys.argv[3]);st=stage(path);print('STAGED',st['path'],st['size'],st['sha256']);print(action('send',peerId=peer,files=[st['id']]))
 else:raise SystemExit('unknown mode')
if __name__=='__main__':main()
