#!/usr/bin/env python3
"""Read-only deployment verification for both generated user manuals."""
import argparse,hashlib,json,re,subprocess,sys
from pathlib import Path
p=argparse.ArgumentParser(description=__doc__);p.add_argument('--context');p.add_argument('--namespace',default='primus-safe');p.add_argument('--deployment',default='primus-safe-web');p.add_argument('--manifest',type=Path,default=Path(__file__).resolve().parents[2]/'Web/apps/safe/src/pages/Manuals/user-manual-version.json');a=p.parse_args()
try:
 manifest=json.loads(a.manifest.read_text());revision=manifest['revision'];assert re.fullmatch('[A-Za-z0-9-]+',revision)
 k=['kubectl']+(['--context',a.context] if a.context else [])+['-n',a.namespace]
 def run(args):return subprocess.run(k+args,capture_output=True,timeout=60,check=True)
 run(['rollout','status','deployment/'+a.deployment,'--timeout=45s'])
 dep=json.loads(run(['get','deployment',a.deployment,'-o','json']).stdout)
 selector=','.join(key+'='+value for key,value in sorted(dep['spec']['selector']['matchLabels'].items()))
 pods=json.loads(run(['get','pods','-l',selector,'-o','json']).stdout)['items'];pods=[pod for pod in pods if not pod['metadata'].get('deletionTimestamp')]
 assert len(pods)>=dep['spec'].get('replicas',1)>0,'No serving Web replicas'
 results=[]
 for pod in pods:
  assert all(s.get('ready') for s in pod['status'].get('containerStatuses',[])) and pod['status'].get('containerStatuses'),'Web Pod is not ready'
  for name in ['index.html','index.en.html']:
   response=run(['exec',pod['metadata']['name'],'--','wget','-S','-O','-','http://127.0.0.1/manuals/user/'+name])
   headers=response.stderr.decode(errors='replace');body=response.stdout;digest=hashlib.sha256(body).hexdigest()
   statuses=re.findall(r'HTTP/[\d.]+\s+(\d+)',headers);assert statuses and statuses[-1]=='200','Manual HTTP failed: '+name
   assert re.search(r'cache-control:\s*no-store, no-cache, must-revalidate',headers,re.I),'Missing no-store cache policy: '+name
   assert not re.search(r'\betag:',headers,re.I),'Unexpected HTML ETag: '+name
   assert digest==manifest['html'][name],'Serving stale/mixed manual: '+name
   assert ('name="primus-user-manual-version" content="'+revision+'"').encode() in body,'Wrong manual version: '+name
   results.append({'pod':pod['metadata']['name'],'file':name,'http':200,'revision':revision,'sha256':digest,'cache_policy_verified':True})
  response=run(['exec',pod['metadata']['name'],'--','wget','-S','-O','-','http://127.0.0.1/help/user'])
  headers=response.stderr.decode(errors='replace');statuses=re.findall(r'HTTP/[\d.]+\s+(\d+)',headers)
  assert statuses and statuses[-1]=='200' and b'<script' in response.stdout,'Invalid application HTML entry'
  assert re.search(r'cache-control:\s*no-store, no-cache, must-revalidate',headers,re.I),'Missing SPA HTML cache policy'
  assert not re.search(r'\betag:',headers,re.I),'Unexpected SPA HTML ETag'
  results.append({'pod':pod['metadata']['name'],'route':'/help/user','http':200,'cache_policy_verified':True})
 print(json.dumps({'passed':True,'namespace':a.namespace,'deployment':a.deployment,'revision':revision,'checks':results},ensure_ascii=False,indent=2))
except Exception as error:
 print('WEB_MANUAL_DEPLOY_CHECK_FAILED: '+str(error)+'; rebuild/load the matching Web image, upgrade its Helm value, then rerun verification.',file=sys.stderr);sys.exit(1)
