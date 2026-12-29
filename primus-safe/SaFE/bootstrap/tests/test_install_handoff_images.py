"""Real API-shaped fixtures and mocked runtime operations; no cluster writes."""
import copy
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]


def module(name, filename):
    spec = importlib.util.spec_from_file_location(name, ROOT / filename)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


I = module('images', 'install-images.py')
O = module('opensearch', 'install-opensearch.py')


class ImageTests(unittest.TestCase):
    def archive(self, root, name='images.tar', refs=('site/app:v1',), config=b'{"architecture":"ppc64le"}'):
        path = Path(root) / name
        with tarfile.open(path, 'w:gz' if name.endswith('.gz') else 'w') as t:
            for name, data in [('config.json', config), ('manifest.json', json.dumps([{'Config': 'config.json', 'RepoTags': list(refs), 'Layers': []}]).encode())]:
                info = tarfile.TarInfo(name); info.size = len(data)
                t.addfile(info, io.BytesIO(data))
        return path

    def test_skip_only_when_config_identity_matches(self):
        with tempfile.TemporaryDirectory() as root:
            plan = I.inventory([self.archive(root)])
            with patch.object(I, 'cached_id', return_value=plan[0]['images'][0]['id']), patch.object(I.subprocess, 'run') as run:
                I.process(plan, ['site/app:v1'], 'docker', '', 'docker', 'ctr', 'crictl', True)
                run.assert_not_called()

    def test_same_tag_old_identity_imports_and_verifies(self):
        with tempfile.TemporaryDirectory() as root:
            plan = I.inventory([self.archive(root)])
            with patch.object(I, 'cached_id', side_effect=['sha256:old', plan[0]['images'][0]['id'], plan[0]['images'][0]['id']]), patch.object(I.subprocess, 'run') as run:
                I.process(plan, ['site/app:v1'], 'docker', '', 'docker', 'ctr', 'crictl', True)
                self.assertEqual(run.call_args.args[0][:3], ['docker', 'load', '-i'])

    def test_multi_image_archive_loads_if_any_image_missing(self):
        with tempfile.TemporaryDirectory() as root:
            plan = I.inventory([self.archive(root, refs=('site/app:v1', 'site/b:v1'))])
            digest = plan[0]['images'][0]['id']
            with patch.object(I, 'cached_id', side_effect=[digest, None, digest, digest]), patch.object(I.subprocess, 'run') as run:
                I.process(plan, [], 'containerd', 'unix:///run/cri.sock', 'docker', 'ctr', 'crictl', True)
                self.assertEqual(run.call_args.args[0][:5], ['ctr', '--address', '/run/cri.sock', '--namespace', 'k8s.io'])

    def test_missing_required_image_stops_before_import(self):
        with tempfile.TemporaryDirectory() as root:
            plan = I.inventory([self.archive(root)])
            with patch.object(I, 'cached_id', return_value=None), patch.object(I.subprocess, 'run') as run:
                with self.assertRaisesRegex(ValueError, 'absent from both'):
                    I.process(plan, ['missing:v1'], 'docker', '', 'docker', 'ctr', 'crictl', True)
                run.assert_not_called()

    def test_conflicting_archives_are_rejected(self):
        with tempfile.TemporaryDirectory() as root:
            a = self.archive(root)
            b = self.archive(root, 'other.tar.gz', config=b'{}')
            with self.assertRaisesRegex(ValueError, 'Conflicting'):
                I.inventory([a, b])

    def test_not_an_image_archive_rejected(self):
        with tempfile.TemporaryDirectory() as root:
            p = Path(root) / 'not-image.tar'
            with tarfile.open(p, 'w'): pass
            with self.assertRaisesRegex(ValueError, 'not a Docker'):
                I.inventory([p])

    def test_empty_directory_works_with_all_required_images_cached(self):
        with patch.object(I, 'cached_id', return_value='sha256:cached'), patch.object(I.subprocess, 'run') as run:
            I.process([], ['app:v1'], 'docker', '', 'docker', 'ctr', 'crictl', True)
            run.assert_not_called()

    def test_dry_check_never_loads(self):
        with tempfile.TemporaryDirectory() as root:
            plan = I.inventory([self.archive(root)])
            with patch.object(I, 'cached_id', return_value=None), patch.object(I.subprocess, 'run') as run:
                I.process(plan, ['site/app:v1'], 'docker', '', 'docker', 'ctr', 'crictl', False)
                run.assert_not_called()

    def test_docker_hub_alias(self):
        self.assertEqual(I.canonical('busybox:1'), I.canonical('docker.io/library/busybox:1'))
        self.assertEqual(I.canonical('team/app:1'), I.canonical('docker.io/team/app:1'))


def state(count, bootstrap=False):
    nodes = {'id' + str(i): {'name': O.CLUSTER + '-nodes-' + str(i), 'roles': ['cluster_manager', 'data', 'ingest']} for i in range(count)}
    voters = list(nodes)
    if count > 2 and count % 2 == 0:
        voters = voters[:-1]
    if bootstrap:
        voters.append('boot')
    return {'cluster_uuid': 'fixture-uuid', 'master_node': 'id0', 'nodes': nodes, 'metadata': {'cluster_coordination': {'last_committed_config': voters, 'last_accepted_config': list(voters), 'voting_config_exclusions': []}}}


class HandoffTests(unittest.TestCase):
    def installer(self, count):
        from types import SimpleNamespace
        obj = O.Installer(SimpleNamespace(context='test', replicas=count, timeout=10, audit_root='/unused', mode='verify'))
        from unittest.mock import Mock
        obj.write_read_probe = Mock()
        return obj

    def test_supported_pool_sizes(self):
        for count in (1, 2, 3, 4, 5, 6, 10):
            with self.subTest(count=count):
                s = state(count)
                self.assertTrue(O.M.valid_voting_state(s, count))
                self.assertTrue(self.installer(count).expected_nodes(s))

    def test_real_cluster_state_without_roles_merged_from_nodes_info(self):
        s = state(2); info = {'nodes': copy.deepcopy(s['nodes'])}
        for n in s['nodes'].values(): n.pop('roles')
        obj = self.installer(2)
        with patch.object(obj, 'http', side_effect=[s, info, {'status': 'green'}]):
            merged, _ = obj.snapshot()
        self.assertTrue(O.M.valid_voting_state(merged, 2))

    def test_bootstrap_exclusion_uses_recorded_id_only(self):
        obj = self.installer(2); obj.ids = {'boot'}
        with patch.object(obj, 'save'), patch.object(obj, 'http', return_value={}) as http:
            self.assertFalse(obj.reconcile(state(2, True), {'discovered_cluster_manager': True, 'status': 'yellow'}))
            self.assertIn('node_ids=boot', http.call_args.args[0])
            self.assertEqual(http.call_args.args[1], 'POST')

    def test_unknown_departed_voter_never_excluded(self):
        obj = self.installer(2)
        with patch.object(obj, 'capture_bootstrap_id'), patch.object(obj, 'http') as http:
            with self.assertRaisesRegex(ValueError, 'Unknown departed'):
                obj.reconcile(state(2, True), {'discovered_cluster_manager': True})
            http.assert_not_called()

    def test_unrelated_exclusions_never_cleared(self):
        obj = self.installer(2); s = state(2)
        s['metadata']['cluster_coordination']['voting_config_exclusions'] = [{'node_id': 'admin-maintenance'}]
        with patch.object(obj, 'capture_bootstrap_id'), patch.object(obj, 'http') as http:
            with self.assertRaisesRegex(ValueError, 'Unrelated'):
                obj.reconcile(s, {'discovered_cluster_manager': True})
            http.assert_not_called()

    def test_guard_can_handoff_from_bootstrap_manager_with_one_formal_node(self):
        obj = self.installer(1); s = state(1)
        s['nodes']['boot'] = {'name': O.BOOTSTRAP, 'roles': ['cluster_manager']}
        s['master_node'] = 'boot'
        s['metadata']['cluster_coordination']['last_committed_config'] = ['boot']
        s['metadata']['cluster_coordination']['last_accepted_config'] = ['boot']
        with patch.object(obj, 'save'), patch.object(obj, 'http', return_value={}) as http:
            obj.reconcile(s, {'discovered_cluster_manager': True})
            self.assertIn('node_ids=boot', http.call_args.args[0])

    def test_final_check_all_sizes_and_no_repeat_exclusion(self):
        for count in (1, 2, 3, 4, 6):
            obj = self.installer(count)
            with patch.object(obj, 'save'), patch.object(obj, 'capture_bootstrap_id'), patch.object(obj, 'http') as http:
                self.assertTrue(obj.reconcile(state(count), {'discovered_cluster_manager': True, 'status': 'yellow', 'timed_out': False, 'number_of_nodes': count}))
                http.assert_not_called()

    def test_two_joined_nodes_with_one_formal_voter_is_valid(self):
        obj = self.installer(2); s = state(2)
        for field in ('last_committed_config', 'last_accepted_config'):
            s['metadata']['cluster_coordination'][field] = ['id0']
        with patch.object(obj, 'save'), patch.object(obj, 'capture_bootstrap_id'), patch.object(obj, 'http') as http:
            self.assertTrue(obj.reconcile(s, {'discovered_cluster_manager': True, 'status': 'yellow'}))
            http.assert_not_called()

    def test_missing_node_is_not_hidden_by_green_status(self):
        obj = self.installer(3)
        with patch.object(obj, 'http') as http:
            self.assertFalse(obj.reconcile(state(2), {'discovered_cluster_manager': True, 'status': 'green'}))
            http.assert_not_called()

    def test_pause_and_restore_keep_operator_original_replica_count(self):
        obj = self.installer(1)
        cr = {'metadata': {'uid': 'fresh'}, 'status': {}}
        deployment = {'metadata': {'resourceVersion': '1', 'annotations': {'keep': 'yes'}}, 'spec': {'replicas': 2, 'selector': {'matchLabels': {'app': 'operator'}}}}
        def get(kind, name=None):
            if kind == 'opensearchcluster': return cr
            if kind == 'pod': return {'metadata': {'ownerReferences': [{'uid': 'fresh'}]}}
            if kind == 'deployment': return deployment
            return {}
        def command(args, **kwargs):
            if '-A' in args: return json.dumps({'items': [cr]})
            if args[0] == 'patch':
                ops = json.loads(args[-1])
                for op in ops:
                    if op['path'] == '/metadata/annotations' and op['op'] == 'add': deployment['metadata']['annotations'] = op['value']
                    if op['path'] == '/spec/replicas' and op['op'] == 'replace': deployment['spec']['replicas'] = op['value']
                return '{}'
            return ''
        with patch.object(obj, 'get', side_effect=get), patch.object(obj, 'command', side_effect=command), patch.object(obj, 'save'):
            self.assertTrue(obj.pause_new_cluster())
            self.assertEqual(deployment['spec']['replicas'], 0)
            obj.restore_operator()
            self.assertEqual(deployment['spec']['replicas'], 2)

    def test_failure_restores_paused_operator(self):
        obj = self.installer(1)
        with patch.object(obj, 'snapshot', side_effect=ValueError('fixture failure')), patch.object(obj, 'restore_operator') as restore:
            with self.assertRaisesRegex(ValueError, 'fixture failure'): obj.run()
            restore.assert_called_once()

    def test_current_pod_log_proves_departed_bootstrap_id(self):
        obj = self.installer(2)
        with patch.object(obj, 'command', return_value='{primus-robust-logs-bootstrap-0}{provenID}{other}'):
            obj.capture_bootstrap_id(state(2))
        self.assertEqual(obj.ids, {'provenID'})


if __name__ == '__main__':
    unittest.main()
