"""Offline tests: render the Chart, execute Hook shell against a fake kubectl.
No Kubernetes writes. Requires Python/PyYAML, bash, jq and ssh-keygen on the test host.
"""
import base64,json,os,pathlib,subprocess,tempfile,unittest,yaml
ROOT=pathlib.Path(__file__).resolve().parents[2]
CHART=ROOT/'charts/primus-safe'
render=subprocess.check_output(['helm','template','primus-safe',str(CHART),'-n','primus-safe'],text=True)
JOBS={d['metadata']['name']:d for d in yaml.safe_load_all(render) if d and d.get('kind')=='Job'}
MOCK=r'''#!/usr/bin/env python3
import sys,json,os,pathlib
args=sys.argv[1:];p=pathlib.Path(os.environ['MOCK_STATE']);state=json.loads(p.read_text());ns='default'
if '-n' in args:
 i=args.index('-n');ns=args[i+1];del args[i:i+2]
if args[:2]==['get','secret']:
 name=args[2]
 if state.get('forbidden'):
  print('Forbidden',file=sys.stderr);sys.exit(1)
 value=state['secrets'].get(ns+'/'+name)
 if value is None:
  if '--ignore-not-found' in args:sys.exit(0)
  print('NotFound',file=sys.stderr);sys.exit(1)
 print(json.dumps(value));sys.exit(0)
if args[:3]==['create','secret','generic']:
 data={}
 import base64
 for a in args:
  if a.startswith('--from-file='):
   key,path=a[len('--from-file='):].split('=',1);data[key]=base64.b64encode(pathlib.Path(path).read_bytes()).decode()
 print(json.dumps({'apiVersion':'v1','kind':'Secret','metadata':{'name':args[3],'namespace':ns},'type':'Opaque','data':data}));sys.exit(0)
if args[:3]==['create','-f','-']:
 value=json.load(sys.stdin);m=value['metadata'];key=m['namespace']+'/'+m['name']
 if key in state['secrets']:sys.exit(1)
 state['secrets'][key]=value;state['creates']+=1;p.write_text(json.dumps(state));print('secret created');sys.exit(0)
raise RuntimeError(args)
'''
class Tests(unittest.TestCase):
 def setUp(self):
  self.tmp=tempfile.TemporaryDirectory();self.root=pathlib.Path(self.tmp.name);self.state=self.root/'state.json'
  self.state.write_text(json.dumps({'secrets':{},'creates':0}));bin=self.root/'kubectl';bin.write_text(MOCK);bin.chmod(0o755)
 def tearDown(self):self.tmp.cleanup()
 def load(self):return json.loads(self.state.read_text())
 def save(self,value):self.state.write_text(json.dumps(value))
 def run_hook(self,name,ok=True):
  job=JOBS[name];code=job['spec']['template']['spec']['containers'][0]['command'][-1].replace('/tmp/',str(self.root)+'/')
  subprocess.run(['bash','-n'],input=code,text=True,check=True)
  env=dict(os.environ,MOCK_STATE=str(self.state),PATH=str(self.root)+':'+os.environ['PATH'])
  result=subprocess.run(['bash','-c',code],env=env,text=True,capture_output=True)
  if ok:self.assertEqual(result.returncode,0,result.stderr)
  else:self.assertNotEqual(result.returncode,0)
 def source(self):
  return {'apiVersion':'v1','kind':'Secret','metadata':{'name':'source','uid':'old','ownerReferences':[{'uid':'old-owner'}],'annotations':{'helm.sh/hook':'pre-install','helm.sh/hook-delete-policy':'hook-succeeded'}},'data':{'username':'YWRtaW4=','password':'cGFzc3dvcmQ=','unrelated':'c2VjcmV0'}}
 def test_ssh_generation_and_upgrade_preserves_keys(self):
  self.run_hook('generate-ssh-secret');before=self.load();v=before['secrets']['primus-safe/primus-safe-ssh-proxy'];m=v['metadata']
  self.assertNotIn('helm.sh/hook',m['annotations']);self.assertNotIn('ownerReferences',m)
  key=self.root/'verify';key.write_bytes(base64.b64decode(v['data']['id_rsa']));key.chmod(0o600)
  pub=subprocess.check_output(['ssh-keygen','-y','-f',str(key)],text=True).split()[:2]
  self.assertEqual(pub,base64.b64decode(v['data']['id_rsa.pub']).decode().split()[:2])
  self.run_hook('generate-ssh-secret');self.assertEqual(self.load(),before)
 def test_copy_drops_hook_metadata_and_other_credentials(self):
  state=self.load();state['secrets']['primus-robust/primus-robust-logs-admin-password']=self.source();self.save(state)
  self.run_hook('copy-opensearch-secret');value=self.load()['secrets']['primus-safe/primus-safe-opensearch']
  self.assertEqual(set(value['data']),{'username','password'});self.assertNotIn('ownerReferences',value['metadata']);self.assertNotIn('uid',value['metadata'])
  self.assertFalse(any(k.startswith('helm.sh/') for k in value['metadata']['annotations']))
  before=self.load();self.run_hook('copy-opensearch-secret');self.assertEqual(self.load(),before)
 def test_missing_source_fails_without_creating(self):
  self.run_hook('copy-opensearch-secret',False);self.assertEqual(self.load()['creates'],0)
 def test_invalid_source_fails(self):
  state=self.load();v=self.source();del v['data']['password'];state['secrets']['primus-robust/primus-robust-logs-admin-password']=v;self.save(state)
  self.run_hook('copy-opensearch-secret',False);self.assertEqual(self.load()['creates'],0)
 def test_existing_target_preserved_without_source(self):
  state=self.load();state['secrets']['primus-safe/primus-safe-opensearch']=self.source();self.save(state);self.run_hook('copy-opensearch-secret');self.assertEqual(self.load(),state)
 def test_forbidden_stops_no_generation(self):
  state=self.load();state['forbidden']=True;self.save(state)
  self.run_hook('generate-ssh-secret',False);self.run_hook('copy-opensearch-secret',False);self.assertEqual(self.load()['creates'],0)
 def test_hook_order(self):
  for name,weight in [('copy-opensearch-secret','-2'),('generate-ssh-secret','-1')]:
   a=JOBS[name]['metadata']['annotations'];self.assertEqual(a['helm.sh/hook-weight'],weight);self.assertEqual(a['helm.sh/hook'],'pre-install,pre-upgrade')
if __name__=='__main__':unittest.main(verbosity=2)

