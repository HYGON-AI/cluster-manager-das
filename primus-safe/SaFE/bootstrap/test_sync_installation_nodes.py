import copy,json,unittest
from sync_installation_nodes import sync_membership

class MembershipTest(unittest.TestCase):
 def fixture(self):
  def node(name,value=None):return {'metadata':{'name':name,'uid':name+'-uid','resourceVersion':'1','labels':{'keep':'yes',**({'primus-safe.install.cluster':value} if value else {})}},'status':{'untouched':True}}
  nodes={'old':node('old','one'),'new':node('new'),'outside':node('outside','other')};calls=[]
  def run(args):
   calls.append(args)
   if args[:2]==['get','nodes']:return {'items':[copy.deepcopy(n) for n in nodes.values() if n['metadata']['labels'].get('primus-safe.install.cluster')=='one']}
   if args[:2]==['get','node']:return copy.deepcopy(nodes[args[2]])
   self.assertEqual(args[:2],['patch','node']);target=nodes[args[2]]
   for op in json.loads(args[-1]):
    if op['op']=='test':continue
    if op['op']=='remove':target['metadata']['labels'].pop('primus-safe.install.cluster')
    else:target['metadata']['labels']=op['value']
   return {}
  return nodes,calls,run
 def test_replace_preserves_nonmembership_metadata_and_status(self):
  nodes,calls,run=self.fixture();outside=copy.deepcopy(nodes['outside']);sync_membership(run,'primus-safe.install.cluster=one',['new'])
  self.assertNotIn('primus-safe.install.cluster',nodes['old']['metadata']['labels']);self.assertEqual(nodes['new']['metadata']['labels']['primus-safe.install.cluster'],'one');self.assertEqual(nodes['outside'],outside)
  self.assertEqual(nodes['new']['status'],{'untouched':True});self.assertEqual(nodes['old']['metadata']['labels']['keep'],'yes')
  calls.clear();sync_membership(run,'primus-safe.install.cluster=one',['new']);self.assertFalse(any(c[0]=='patch' for c in calls))
 def test_no_stealing_other_installation(self):
  nodes,calls,run=self.fixture()
  with self.assertRaises(ValueError):sync_membership(run,'primus-safe.install.cluster=one',['outside'])
  self.assertFalse(any(c[0]=='patch' for c in calls))
 def test_invalid_or_broad_scope_is_rejected_before_writes(self):
  for selector,names in [('hygon.com/hcu=true',['new']),('x=y',['new']),('primus-safe.install.cluster=one',[]),('primus-safe.install.cluster=one',['--raw=bad'])]:
   nodes,calls,run=self.fixture()
   with self.assertRaises(ValueError):sync_membership(run,selector,names)
   self.assertFalse(any(c[0]=='patch' for c in calls))

if __name__=='__main__':unittest.main(verbosity=2)
