import copy
import importlib.util
import pathlib
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('rollout_image', ROOT/'node-agent/hack/verify_rollout_image.py')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)

class RolloutProofTests(unittest.TestCase):
    def setUp(self):
        self.proof = {'schemaVersion':'primus-safe.node-agent.runtime-image-proof/v1','targetNodes':['n1','n2'],
            'runtimeImageIDs':{'n1':'docker://sha256:abc','n2':'docker://sha256:def'},'immutableImage':'agent:sha256-abcdef123456'}
        self.pods = {'items':[{'metadata':{'name':'pod-'+n},'spec':{'nodeName':n,'containers':[{'name':'node-agent','image':self.proof['immutableImage']}]},
            'status':{'containerStatuses':[{'name':'node-agent','imageID':self.proof['runtimeImageIDs'][n],'ready':True,'state':{'running':{'startedAt':'now'}}}]}}
            for n in self.proof['targetNodes']]}

    def test_ready_image_ids_match_actual_binary_probes(self):
        self.assertEqual(module.verify(self.proof,self.pods),['n1','n2'])

    def test_verified_version_tag_is_accepted(self):
        self.proof['lookupImage'] = 'primus-safe/node-agent:v1.0.0'
        for pod in self.pods['items']:
            pod['spec']['containers'][0]['image'] = self.proof['lookupImage']
        self.assertEqual(module.verify(self.proof,self.pods),['n1','n2'])

    def test_reject_mismatched_running_image_or_reference(self):
        for field in ('imageID','image'):
            pods=copy.deepcopy(self.pods)
            target=pods['items'][0]['status']['containerStatuses'][0] if field=='imageID' else pods['items'][0]['spec']['containers'][0]
            target[field]='other-image'
            with self.assertRaises(ValueError):module.verify(self.proof,pods)

    def test_reject_missing_duplicate_or_terminating_pods(self):
        cases=[{'items':self.pods['items'][:1]}, {'items':[self.pods['items'][0],self.pods['items'][0]]}]
        pods=copy.deepcopy(self.pods);pods['items'][0]['metadata']['deletionTimestamp']='now';cases.append(pods)
        for pods in cases:
            with self.assertRaises(ValueError):module.verify(self.proof,pods)

    def test_reject_unready_or_nonrunning_container(self):
        for change in ({'ready':False},{'state':{'waiting':{}}}):
            pods=copy.deepcopy(self.pods);pods['items'][0]['status']['containerStatuses'][0].update(change)
            with self.assertRaises(ValueError):module.verify(self.proof,pods)

    def test_existing_verification_has_no_helm_or_lock_mutations(self):
        source=(ROOT/'node-agent/deploy/integrated/install.sh').read_text()
        branch=source[source.index('  verify-existing)'):source.index('  preflight)',source.index('  verify-existing)'))]
        self.assertIn('verify_agent_rollout',branch)
        self.assertIn('mode_lock_assert_targets',branch)
        self.assertNotIn('helm ',branch)
        self.assertNotIn('acquire_mode_lock',branch)

if __name__=='__main__':unittest.main()
