import contextlib,copy,io,json,pathlib,tempfile,types,unittest
from unittest.mock import patch
r=pathlib.Path(__file__).parent;scope={'__name__':'uninstall_test'}
script = r/'uninstall.sh' if (r/'uninstall.sh').exists() else r.parent/'uninstall.sh'
code=script.read_text(encoding='utf-8').split("<<'PRIMUS_UNINSTALL_PY'\n",1)[1].rsplit('\nPRIMUS_UNINSTALL_PY\n',1)[0]
exec(compile(code.split('\ntry:\n    main()')[0], 'embedded', 'exec'),scope)
U=scope['Uninstall'];Stop=scope['Stop']
def obj(kind,name,ns=None,**fields):
 meta={'name':name,'uid':kind+'-'+name,'resourceVersion':'1'}
 if ns:meta['namespace']=ns
 return {'apiVersion':'v1','kind':kind,'metadata':meta,**fields}
def crd(name,group):return obj('CustomResourceDefinition',name,spec={'group':group})
class Fake(U):
 def __init__(self,args):
  self.args=args;self.base=pathlib.Path(args.base).resolve();self.context='test-context';self.cluster_uid='cluster-uid'
  self.namespaces=set(scope['RELEASES'].values());self.crds=[];self.crs={};self.pvcs=[];self.pvs=[];self.problems=[];self.archive=None;self.events=[];self.forced_failure=None
  self.releases=[{'name':k,'namespace':v} for k,v in scope['RELEASES'].items()]
  self.releases += [{'name':'kuberay-operator','namespace':'ray-system'}]
  groups={'opsjobs.hygon.com':'hygon.com','workloads.hygon.com':'hygon.com','workspaces.hygon.com':'hygon.com','clusters.hygon.com':'hygon.com','nodes.hygon.com':'hygon.com','users.hygon.com':'hygon.com','postgresclusters.postgres-operator.crunchydata.com':'postgres-operator.crunchydata.com','grafanas.grafana.integreatly.org':'grafana.integreatly.org','rayjobs.ray.io':'ray.io'}
  self.db={'crd':[crd(k,v) for k,v in groups.items()],
   'namespace':[obj('Namespace',n) for n in ['primus-safe','primus-robust','training-notification-system','k8s-k8s','kube-system','ray-system']],
   'opsjobs.hygon.com':[obj('OpsJob','bench')], 'workloads.hygon.com':[obj('Workload','train')],
   'workspaces.hygon.com':[obj('Workspace','k8s-k8s')],
   'clusters.hygon.com':[obj('Cluster','k8s',spec={'managementMode':'Imported','importPolicy':{'manageAddons':False}})],
   'nodes.hygon.com':[obj('Node','node1')], 'users.hygon.com':[obj('User','root')],
   'postgresclusters.postgres-operator.crunchydata.com':[obj('PostgresCluster','safe-db','primus-safe')],
   'grafanas.grafana.integreatly.org':[obj('Grafana','grafana','primus-safe')],
   'pvc':[obj('PersistentVolumeClaim','data','primus-safe')],
   'pv':[obj('PersistentVolume','pv-safe',spec={'claimRef':{'namespace':'primus-safe','name':'data'},'persistentVolumeReclaimPolicy':'Delete'})],
   'nodes':[obj('Node','node1',spec={'taints':[{'key':'primus-safe/fault'},{'key':'node.kubernetes.io/disk-pressure'}]},status={'conditions':[{'type':'Ready'},{'type':'primus-safe/check'}]})],
   'pods':[], 'daemonset':[], 'deployment':[],
   'clusterroles':[obj('ClusterRole','fluent-operator-fluent-bit'),obj('ClusterRole','cluster-admin')],
   'clusterrolebindings':[obj('ClusterRoleBinding','fb',subjects=[{'kind':'ServiceAccount','namespace':'primus-robust','name':'fluent-bit'}],roleRef={'kind':'ClusterRole','name':'fluent-operator-fluent-bit'}),obj('ClusterRoleBinding','ours-admin',subjects=[{'kind':'ServiceAccount','namespace':'primus-safe','name':'root'}],roleRef={'kind':'ClusterRole','name':'cluster-admin'})]}
  self.db['pv'][0]['metadata']['annotations']={'pv.kubernetes.io/provisioned-by':'test-driver'}
  self.db['nodes'][0]['metadata']['labels']={'primus-safe.cluster.id':'k8s','hygon.com/hcu':'true'}
  self.db['nodes'][0]['metadata']['annotations']={'primus-safe.node-agent/lock-token':'old-token'}
 def get(self,kind,name=None,namespace=None):
  if kind=='namespace' and name=='kube-system':return obj('Namespace','kube-system')|{'metadata':{'name':'kube-system','uid':'cluster-uid'}}
  if kind=='node':kind='nodes'
  values=copy.deepcopy(self.db.get(kind,[]))
  if name:return next((x for x in values if x['metadata']['name']==name and (namespace is None or x['metadata'].get('namespace')==namespace)),None)
  return {'items':values}
 def call(self,argv,timeout=60):
  if argv[0]=='helm':return json.dumps(self.releases)
  raise AssertionError('Unexpected real command '+repr(argv))
 def mutate(self,*args,timeout=60):
  self.events.append(('mutate',args))
  return ''
 def delete(self,kind,value):
  name=value['metadata']['name'];self.events.append(('delete',kind,name))
  if kind==self.forced_failure:raise Stop('Injected blocked finalizer')
  self.db[kind]=[x for x in self.db.get(kind,[]) if x['metadata']['uid']!=value['metadata']['uid']]
 def wait_absent(self,kind,meta,namespace=None):
  if kind!='pv':raise AssertionError('Unexpected mock wait')
  self.events.append(('reclaim','pv',meta['name']));self.db['pv']=[x for x in self.db['pv'] if x['metadata']['uid']!=meta['uid']]
 def uninstall_release(self,name):
  self.events.append(('uninstall',name));self.releases=[x for x in self.releases if x['name']!=name]
 def clean_nodes(self):
  # Exercise real patch builder while keeping mock API objects in memory.
  return super().clean_nodes()

class Tests(unittest.TestCase):
 def setUp(self):
  self.tmp=tempfile.TemporaryDirectory();self.base=pathlib.Path(self.tmp.name);self.args=types.SimpleNamespace(base=str(self.base),timeout=1,dry_run=False)
 def tearDown(self):self.tmp.cleanup()
 def app(self):
  app=Fake(self.args);app.preflight();return app
 def test_namespace_self_delete_purge_error(self):
  a=self.app();calls=[]
  def helm(argv,timeout=60):
   calls.append(argv)
   if 'uninstall' in argv:
    raise Stop('uninstallation completed with 1 error(s): uninstall: Failed to purge the release: release: not found')
   return json.dumps([{'name':'training-notification'}] if len(calls)==1 else [])
  a.call=helm
  a.db['namespace']=[x for x in a.db['namespace'] if x['metadata']['name']!='training-notification-system']
  with contextlib.redirect_stdout(io.StringIO()):U.uninstall_release(a,'training-notification')
 def test_purge_error_with_namespace_remaining_stops(self):
  a=self.app();calls=[]
  def helm(argv,timeout=60):
   calls.append(argv)
   if 'uninstall' in argv:
    raise Stop('uninstallation completed with 1 error(s): uninstall: Failed to purge the release: release: not found')
   return json.dumps([{'name':'training-notification'}] if len(calls)==1 else [])
  a.call=helm
  with self.assertRaises(Stop):U.uninstall_release(a,'training-notification')
 def test_other_helm_error_stops(self):
  a=self.app()
  def helm(argv,timeout=60):
   if 'uninstall' in argv:raise Stop('forbidden')
   return json.dumps([{'name':'training-notification'}])
  a.call=helm
  with self.assertRaisesRegex(Stop,'forbidden'):U.uninstall_release(a,'training-notification')
 def test_order_and_delete_yes(self):
  a=self.app();a.delete_data=True;a.delete_files=True
  for p in a.paths[:3]:p.mkdir(parents=True);(p/'record').write_text('old')
  with contextlib.redirect_stdout(io.StringIO()):a.execute()
  es=a.events;last_cr=max(i for i,e in enumerate(es) if e[0]=='delete' and e[1] in a.crs)
  for name in ['primus-safe','primus-robust','primus-pgo','grafana-operator']:
   self.assertGreater(es.index(('uninstall',name)),last_cr)
  first_crd=min(i for i,e in enumerate(es) if e[:2]==('delete','crd'))
  self.assertGreater(first_crd,es.index(('uninstall','primus-pgo')))
  first_cr=min(i for i,e in enumerate(es) if e[0]=='delete' and e[1] in a.crs)
  retain=next(i for i,e in enumerate(es) if e[0]=='mutate' and e[1][:2]==('patch','pv') and 'Retain' in e[1][-1]);self.assertLess(retain,first_cr)
  self.assertIn(('reclaim','pv','pv-safe'),es)
  self.assertIn(('delete','clusterroles','fluent-operator-fluent-bit'),es)
  self.assertNotIn(('delete','clusterroles','cluster-admin'),es)
  self.assertEqual([x['metadata']['name'] for x in a.db['crd']],['rayjobs.ray.io'])
  self.assertFalse(any(e[:2]==('uninstall','kuberay-operator') for e in es))
  self.assertFalse((a.archive/'secrets.json').exists());self.assertFalse((a.archive/'custom-resources.json').exists())
  self.assertFalse(any(a.archive.glob('runtime-*')))
  patches=[e[1] for e in es if e[0]=='mutate' and e[1][:2]==('patch','node')]
  self.assertTrue(patches);self.assertNotIn('hygon.com',json.dumps(patches));self.assertNotIn('"type": "Ready"',json.dumps(patches))
 def test_keep_no_archives_and_retains_pv(self):
  a=self.app();a.delete_data=False;a.delete_files=False
  a.paths[1].mkdir(parents=True);(a.paths[1]/'wal').write_text('retain transition')
  with contextlib.redirect_stdout(io.StringIO()):a.execute()
  self.assertNotIn(('delete','pv','pv-safe'),a.events)
  self.assertTrue((a.archive/'secrets.json').exists());self.assertTrue((a.archive/'custom-resources.json').exists())
  self.assertFalse(a.paths[1].exists());self.assertEqual(next(a.archive.glob('runtime-*')) .joinpath('wal').read_text(),'retain transition')
 def test_foreign_cr_blocks_before_mutation(self):
  a=Fake(self.args);a.db['grafanas.grafana.integreatly.org'].append(obj('Grafana','other','monitoring'))
  with self.assertRaisesRegex(Stop,'external'):a.preflight()
  self.assertEqual(a.events,[])
 def test_addon_owner_cannot_uninstall_controllers_early(self):
  a=Fake(self.args);a.db['crd'].append(crd('addons.hygon.com','hygon.com'));a.db['addons.hygon.com']=[obj('Addon','primus-robust')]
  with self.assertRaisesRegex(Stop,'Addon-managed'):a.preflight()
  self.assertEqual(a.events,[])
 def test_provisioned_cluster_blocks(self):
  a=Fake(self.args);a.db['clusters.hygon.com'][0]['spec']['managementMode']='Provisioned'
  with self.assertRaisesRegex(Stop,'Provisioned'):a.preflight()
  self.assertEqual(a.events,[])
 def test_protected_namespace_blocks(self):
  a=Fake(self.args);a.db['workspaces.hygon.com'][0]['metadata']['name']='kube-system'
  with self.assertRaisesRegex(Stop,'Protected namespace'):a.preflight()
 def test_finalizer_failure_preserves_controllers(self):
  a=self.app();a.delete_data=False;a.delete_files=False;a.forced_failure='workloads.hygon.com'
  with contextlib.redirect_stdout(io.StringIO()),self.assertRaises(Stop):a.execute()
  self.assertNotIn(('uninstall','primus-safe'),a.events);self.assertNotIn(('uninstall','primus-pgo'),a.events)
  self.assertFalse(any(e[:2]==('delete','crd') for e in a.events))
 def test_static_volume_not_erased(self):
  a=self.app();a.delete_data=True;a.delete_files=True;a.pvs[0]['metadata']['annotations']={};a.db['pv'][0]['metadata']['annotations']={}
  with contextlib.redirect_stdout(io.StringIO()):a.execute()
  self.assertNotIn(('delete','pv','pv-safe'),a.events)
 def test_active_hostpath_prevents_runtime_move(self):
  a=self.app();a.delete_files=True;a.archive=self.base/'archive';a.archive.mkdir();a.paths[0].mkdir(parents=True)
  a.db['pods']=[obj('Pod','foreign','other',spec={'volumes':[{'hostPath':{'path':str(a.paths[0])}}]},status={'phase':'Running'})]
  with self.assertRaisesRegex(Stop,'active Pod'):a.archive_runtime()
  self.assertTrue(a.paths[0].exists())
 def test_uid_change_prevents_delete(self):
  a=self.app();a.delete_data=False;a.delete_files=False;a.pvs[0]['metadata']['uid']='old-uid'
  with self.assertRaisesRegex(Stop,'UID changed'):a.protect_volumes()
  self.assertEqual(a.events,[])
 def test_prompts_default_no(self):
  with patch('builtins.input',return_value=''):self.assertFalse(U.ask('test'))
  with patch('builtins.input',side_effect=['invalid','y']),contextlib.redirect_stdout(io.StringIO()):self.assertTrue(U.ask('test'))
 def test_agent_must_stop_before_cr_or_fence_cleanup(self):
  a=self.app();a.delete_data=False;a.delete_files=False;a.args.timeout=0.01
  a.db['pods']=[obj('Pod','agent','primus-safe',spec={'serviceAccountName':'primus-safe-node-agent'},status={'phase':'Running'})]
  with patch('time.sleep',return_value=None),contextlib.redirect_stdout(io.StringIO()),self.assertRaisesRegex(Stop,'did not stop'):a.execute()
  self.assertFalse(any(e[0]=='delete' and e[1] in a.crs for e in a.events))
  self.assertFalse(any(e[0]=='mutate' and e[1][:2]==('patch','node') for e in a.events))
 def test_unrecognized_agent_hostpath_blocks_preflight(self):
  a=Fake(self.args);a.db['pods']=[obj('Pod','agent','primus-safe',spec={'serviceAccountName':'primus-safe-node-agent','volumes':[{'name':'node-agent-state','hostPath':{'path':'/outside/unknown-state'}}]},status={'phase':'Running'})]
  with self.assertRaisesRegex(Stop,'Unknown live Agent state'):a.preflight()
  self.assertEqual(a.events,[])
 def test_cli_dry_run_and_cancel_no_writes(self):
  # Exercise the actual CLI branch with all cluster access replaced by an in-memory API.
  for flags,answer in [(['--dry-run'],None),([], 'n')]:
   created=[]
   def make(args):
    a=Fake(args);created.append(a);return a
   with patch.dict(scope,{'Uninstall':make}),patch('sys.argv',['uninstall.sh','--base',str(self.base)]+flags),patch('shutil.which',return_value='/mock/tool'),patch('builtins.input',return_value=answer),contextlib.redirect_stdout(io.StringIO()):scope['main']()
   self.assertEqual(created[0].events,[]);self.assertIsNone(created[0].archive)

if __name__=='__main__':unittest.main(verbosity=2)
