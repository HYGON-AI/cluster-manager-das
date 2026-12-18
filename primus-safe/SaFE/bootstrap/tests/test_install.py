#!/usr/bin/env python3
"""Offline regressions: fake Helm/SSH only. Never access a Kubernetes cluster."""
import copy
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

BOOTSTRAP = Path(__file__).resolve().parents[1]
SCRIPT = BOOTSTRAP / 'install.sh'
SPEC = importlib.util.spec_from_file_location('install_manifests', BOOTSTRAP / 'install-manifests.py')
M = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(M)

class ManifestTests(unittest.TestCase):
    def test_keep_existing_selector_and_pull_cache(self):
        doc = {'kind':'Deployment','spec':{'template':{'spec':{'nodeSelector':{'disk':'ssd'},'containers':[{'image':'app:v1','imagePullPolicy':'Always'}]}}}}
        result = M.transform(doc,'site','a')['spec']['template']['spec']
        self.assertEqual(result['nodeSelector'],{'disk':'ssd','site':'a'})
        self.assertEqual(result['containers'][0]['imagePullPolicy'],'IfNotPresent')

    def test_selector_conflict_stops(self):
        with self.assertRaises(ValueError):
            M.transform({'kind':'Pod','spec':{'nodeSelector':{'site':'other'}}},'site','a')

    def test_rbac_not_changed(self):
        obj = {'kind':'ClusterRole','metadata':{'name':'role'},'rules':[]}
        self.assertEqual(M.transform(copy.deepcopy(obj),'site','a'),obj)

    def test_pgo_all_affinity_or_terms_scoped(self):
        obj = {'kind':'PostgresCluster','spec':{'instances':[{'affinity':{'nodeAffinity':{'requiredDuringSchedulingIgnoredDuringExecution':{'nodeSelectorTerms':[{'matchExpressions':[{'key':'disk','operator':'Exists'}]},{}]}}}}]}}
        terms=M.transform(obj,'site','a')['spec']['instances'][0]['affinity']['nodeAffinity']['requiredDuringSchedulingIgnoredDuringExecution']['nodeSelectorTerms']
        for term in terms:
            self.assertIn({'key':'site','operator':'In','values':['a']},term['matchExpressions'])

    def test_operator_instance_scope(self):
        obj = {'kind':'OpenSearchCluster','spec':{'nodePools':[{}], 'dashboards':{'enable':True}}}
        spec=M.transform(obj,'site','a')['spec']
        for item in (spec['nodePools'][0],spec['bootstrap'],spec['dashboards']):
            self.assertEqual(item['nodeSelector'],{'site':'a'})

    def test_images_select_only_active_pgo_dependencies(self):
        related={k:{'image':k+':v1'} for k in ('postgres_17','postgres_17_gis_3.5','pgbackrest')}
        old=os.environ.get('INSTALL_PGO_IMAGES')
        try:
            os.environ['INSTALL_PGO_IMAGES']=json.dumps(related)
            refs=M.images({'kind':'PostgresCluster','spec':{'postgresVersion':17,'backups':{'pgbackrest':{'repos':[{}]}}}})
            self.assertEqual(refs,{'postgres_17:v1','pgbackrest:v1'})
        finally:
            if old is None:os.environ.pop('INSTALL_PGO_IMAGES',None)
            else:os.environ['INSTALL_PGO_IMAGES']=old

    def test_empty_pgo_monitoring_object_still_needs_exporter(self):
        old=os.environ.get('INSTALL_PGO_IMAGES')
        try:
            os.environ['INSTALL_PGO_IMAGES']=json.dumps({'pgexporter':{'image':'exporter:v1'}})
            refs=M.images({'kind':'PostgresCluster','spec':{'image':'postgres:v1','monitoring':{'pgmonitor':{}}}})
            self.assertEqual(refs,{'postgres:v1','exporter:v1'})
        finally:
            if old is None:os.environ.pop('INSTALL_PGO_IMAGES',None)
            else:os.environ['INSTALL_PGO_IMAGES']=old

    def test_vm_image_and_grafana_version(self):
        self.assertEqual(M.images({'kind':'VMCluster','spec':{'vmselect':{'image':{'repository':'vmselect','tag':'v1'}}}}),{'vmselect:v1'})
        self.assertEqual(M.images({'kind':'Grafana','spec':{'version':'12.1.0'}}),{'docker.io/grafana/grafana:12.1.0'})

class EffectiveChartSettingsTests(unittest.TestCase):
    def cluster(self, version='2.11.0'):
        return {'kind':'OpenSearchCluster','spec':{'general':{'version':version},'nodePools':[
            {'component':'nodes','replicas':3,'roles':['cluster_manager','data','ingest'],
             'diskSize':'100Gi','jvm':'-Xms2g -Xmx2g','resources':{'requests':{'memory':'4Gi'}},
             'persistence':{'pvc':{'storageClass':'site-nfs'}}}]}}

    def test_effective_version_and_complete_pool_preserved(self):
        settings=M.opensearch_settings([self.cluster()],2)
        self.assertEqual(settings['image'],'docker.io/opensearchproject/opensearch:2.11.0')
        pool=settings['pools'][0]
        self.assertEqual(pool['replicas'],2)
        self.assertEqual(pool['name'],'nodes')
        self.assertEqual(pool['diskSize'],'100Gi')
        self.assertEqual(pool['resources'],{'requests':{'memory':'4Gi'}})
        self.assertNotIn('persistence',pool)

    def test_rendered_parent_version_or_image_override_honored(self):
        self.assertEqual(M.opensearch_settings([self.cluster('9.8.7')],1)['image'],'docker.io/opensearchproject/opensearch:9.8.7')
        cluster=self.cluster();cluster['spec']['general']['image']='internal/os:custom'
        self.assertEqual(M.opensearch_settings([cluster],1)['image'],'internal/os:custom')

    def test_bad_or_ambiguous_rendered_pool_stops(self):
        for docs in ([],[self.cluster(),self.cluster()]):
            with self.assertRaises(ValueError):M.opensearch_settings(docs,2)
        cluster=self.cluster();del cluster['spec']['nodePools'][0]['resources']
        with self.assertRaisesRegex(ValueError,'resources'):M.opensearch_settings([cluster],2)

    def test_yaml_read_error_names_file_and_required_key(self):
        with tempfile.TemporaryDirectory() as tmp:
            path=Path(tmp)/'values.yaml';path.write_text('logs: {opensearch: {}}')
            with self.assertRaisesRegex(ValueError,'logs.opensearch.version'):
                M.yaml_value(path,'logs.opensearch.version')

class NodeFileTests(unittest.TestCase):
    def parse(self, text):
        with tempfile.TemporaryDirectory() as tmp:
            path=Path(tmp)/'hostfile';path.write_bytes(text.encode('utf-8'))
            return M.read_node_file(path)

    def test_bom_crlf_comments_and_order(self):
        self.assertEqual(self.parse('\ufeff# nodes\r\nnode-b # first\r\n\r\nnode-a\r\n'),['node-b','node-a'])

    def test_thousand_node_file(self):
        nodes=[f'node-{n:04d}' for n in range(1000)]
        self.assertEqual(self.parse('\n'.join(nodes)),nodes)

    def test_bad_empty_duplicate_and_slots_fail(self):
        for text in ('# none\n','node-a\nnode-a','node-a slots=8','node-a,node-b','node..bad'):
            with self.assertRaises(ValueError):self.parse(text)

class VotingTests(unittest.TestCase):
    def state(self, count):
        ids=[f'id{n}' for n in range(count)]
        return {'master_node':ids[0],'nodes':{i:{'name':'permanent-'+i,'roles':['cluster_manager','data']} for i in ids},
                'metadata':{'cluster_coordination':{'last_committed_config':ids,'last_accepted_config':list(reversed(ids))}}}

    def test_single_and_two_node_configurations(self):
        for count in (1,2):self.assertTrue(M.valid_voting_state(self.state(count),count))

    def test_even_pool_can_have_fewer_voters(self):
        self.assertTrue(M.valid_voting_state(self.state(3),4))
        self.assertTrue(M.valid_voting_state(self.state(1),2))

    def test_bootstrap_stale_or_insufficient_voters_rejected(self):
        self.assertFalse(M.valid_voting_state(self.state(1),3))
        self.assertFalse(M.valid_voting_state(self.state(2),3))
        state=self.state(2);state['nodes']['id1']['name']='logs-bootstrap-0'
        self.assertFalse(M.valid_voting_state(state,2))
        state=self.state(2);state['metadata']['cluster_coordination']['last_accepted_config']=['old']
        self.assertFalse(M.valid_voting_state(state,2))

class ShellTests(unittest.TestCase):
    def run_shell(self, body, args=()):
        with tempfile.TemporaryDirectory() as temp:
            root=Path(temp)
            functions=SCRIPT.read_text().rsplit('\npreflight\n',1)[0]
            (root/'functions.sh').write_text(functions)
            code='functions=$1; shift; source "$functions"\n'+body
            return subprocess.run(['bash','-c',code,'test',str(root/'functions.sh'),*args],text=True,capture_output=True)

    def test_help_and_default_phases(self):
        result=subprocess.run(['bash',str(SCRIPT),'--list-steps'],text=True,capture_output=True)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertEqual(result.stdout.split(),['images','nodes','operators','foundation','devices','secrets','safe','cluster','ssh','robust','addons','verify'])
        self.assertNotIn('node_agent() {',SCRIPT.read_text())
        self.assertNotIn('\nanalysis() {',SCRIPT.read_text())

    def test_deployed_release_never_upgraded(self):
        result=self.run_shell('''h() { if [[ "$1" == list ]]; then echo '[{"name":"existing","status":"deployed"}]'; else echo UNEXPECTED; return 77; fi; }
ensure_release existing primus-safe fake-chart
''')
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertNotIn('UNEXPECTED',result.stdout)

    def test_pending_release_stops(self):
        result=self.run_shell('''h() { echo '[{"name":"existing","status":"pending-install"}]'; }
ensure_release existing primus-safe fake-chart
''')
        self.assertNotEqual(result.returncode,0)
        self.assertIn('resolve the pending operation',result.stderr)

    def test_image_failure_prevents_helm_install(self):
        result=self.run_shell('''h() { case "$1" in list) echo '[]';; template) echo 'kind: Pod';; *) echo SHOULD_NOT_INSTALL;; esac; }
verify_manifest_images() { return 44; }
ensure_release new primus-safe fake-chart
''')
        self.assertNotEqual(result.returncode,0)
        self.assertNotIn('SHOULD_NOT_INSTALL',result.stdout)

    def test_each_target_gets_archive_loading(self):
        result=self.run_shell('''IMAGE_ARCHIVE_DIR=/shared/images
INSTALL_NODES=(node-a node-b)
NODE_RUNTIMES[node-a]=docker; NODE_RUNTIMES[node-b]=containerd
IMAGE_ARCHIVES=(/shared/images/one.tar /shared/images/two.tar.gz)
SRC=/shared/safe; ROBUST_SRC=/shared/robust
OPENSEARCH_IMAGE=os:v1; PRIMUSBENCH_IMAGE=bench:v1
remote() { printf 'IMPORT %s %s\\n' "$1" "$5"; cat >/dev/null; }
verify_image_refs() { :; }
verify_manifest_images() { :; }
h() { echo 'kind: ConfigMap'; }
images
''')
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertIn('IMPORT node-a docker',result.stdout)
        self.assertIn('IMPORT node-b containerd',result.stdout)

    def test_image_commands_use_shared_helper_and_actual_runtime(self):
        result=self.run_shell("""IMAGE_ARCHIVE_DIR=/shared/images
INSTALL_NODES=(node-a node-b)
NODE_RUNTIMES[node-a]=docker; NODE_RUNTIMES[node-b]=containerd
IMAGE_PLAN=encoded; REQUIRED_IMAGES=(app:v1)
IMAGE_HELPER=/shared/safe/SaFE/bootstrap/install-images.py
remote() { printf 'CHECK %s\\n' "$*"; cat >/dev/null; }
image_action node-a check
image_action node-b load
""")
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertIn('/shared/safe/SaFE/bootstrap/install-images.py check encoded docker',result.stdout)
        self.assertIn('/shared/safe/SaFE/bootstrap/install-images.py load encoded containerd',result.stdout)

    def test_missing_site_config_fails_before_cluster_access(self):
        result=self.run_shell('SRC=; preflight')
        self.assertNotEqual(result.returncode,0)
        self.assertIn('Fill SITE CONFIG: SRC',result.stderr)

    def test_preflight_image_helpers_are_callable(self):
        result=self.run_shell('type prepare_image_plan >/dev/null; type verify_manifest_images >/dev/null; type image_action >/dev/null')
        self.assertEqual(result.returncode,0,result.stderr)

    def test_opensearch_auto_sizes(self):
        for count,expected in [(1,1),(2,2),(1000,3)]:
            result=self.run_shell(f'OPENSEARCH_REPLICAS=auto; resolve_opensearch_replicas {count}; echo REPLICAS=$OPENSEARCH_REPLICAS')
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertIn(f'REPLICAS={expected}',result.stdout)

    def test_explicit_even_replica_sizes_allowed(self):
        for count in (1,2,4):
            result=self.run_shell(f'OPENSEARCH_REPLICAS={count}; resolve_opensearch_replicas {count}')
            self.assertEqual(result.returncode,0,result.stderr)

    def test_bad_replica_sizes_blocked(self):
        for value in ('0','-1','two','03','4'):
            result=self.run_shell(f'OPENSEARCH_REPLICAS={value}; resolve_opensearch_replicas 2')
            self.assertNotEqual(result.returncode,0,value)

    def test_dry_run_main_never_enters_install_phases(self):
        main=SCRIPT.read_text().rsplit('\npreflight\n',1)[1]
        result=self.run_shell('preflight() { :; }; images() { echo BAD_IMAGE_LOAD; return 77; }; DRY_RUN=true; preflight\n'+main)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertIn('DRY RUN:',result.stdout)
        self.assertNotIn('BAD_IMAGE_LOAD',result.stdout)

    def test_preflight_failure_resume_phase_is_valid(self):
        result=self.run_shell('failure() { return 42; }; failure')
        self.assertNotEqual(result.returncode,0)
        self.assertIn('--from images',result.stderr)
        self.assertNotIn('--from preflight',result.stderr)

    def test_resume_still_loads_images_and_no_optional_installs(self):
        main=SCRIPT.read_text().rsplit('\npreflight\n',1)[1]
        body='''preflight() { :; }
check_identity() { :; }
images() { echo CALL_IMAGES; }
nodes() { echo CALL_NODES; }
operators() { echo CALL_OPERATORS; }
foundation() { echo CALL_FOUNDATION; }
devices() { echo CALL_DEVICES; }
secrets() { echo CALL_SECRETS; }
safe() { echo CALL_SAFE; }
cluster() { echo CALL_CLUSTER; }
authorize_ssh() { echo CALL_SSH; }
robust() { echo CALL_ROBUST; }
addons() { echo CALL_ADDONS; }
verify() { echo CALL_VERIFY; }
FROM=robust; ASSUME_YES=true
preflight
'''+main
        result=self.run_shell(body)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertEqual([line for line in result.stdout.splitlines() if line.startswith('CALL_')],['CALL_IMAGES','CALL_NODES','CALL_OPERATORS','CALL_ROBUST','CALL_ADDONS','CALL_VERIFY'])

if __name__ == '__main__':
    unittest.main()
