import argparse
import copy
import io
import json
from pathlib import Path
import sys
import types
import unittest
from unittest.mock import Mock, patch

import yaml


def load_script():
    source = (Path(__file__).resolve().parents[1] / 'uninstall.sh').read_text()
    code = source.split("<<'PRIMUS_UNINSTALL_PY'\n", 1)[1].split('\nPRIMUS_UNINSTALL_PY\n', 1)[0]
    code = code.split('\ntry:\n    sys.exit(main()', 1)[0]
    module = types.ModuleType('uninstall_operators_under_test')
    exec(compile(code, 'uninstall-embedded', 'exec'), module.__dict__)
    return module


def obj(kind, name, namespace=None, **fields):
    metadata = {'name': name, 'uid': 'uid-' + name}
    if namespace:
        metadata['namespace'] = namespace
    return dict(kind=kind, metadata=metadata, **fields)


class OperatorUninstallTests(unittest.TestCase):
    def setUp(self):
        self.module = load_script()
        # Any accidental real subprocess is a test failure, including read-only calls.
        self.no_process = patch.object(self.module.subprocess, 'run', side_effect=AssertionError('Real command prohibited in tests'))
        self.no_process.start()
        self.addCleanup(self.no_process.stop)
        self.shared_root = str(Path(__file__).resolve().parents[2])
        self.training_overlay = '/checkout/3rdparty/training-operator/manifests/overlays/standalone'
        self.paths_reader = patch.object(self.module, 'read_install_paths',
                                         return_value=(self.shared_root, self.training_overlay))
        self.paths_reader.start()
        self.addCleanup(self.paths_reader.stop)
        self.output = patch('sys.stdout', new_callable=io.StringIO)
        self.output.start()
        self.addCleanup(self.output.stop)

    def app(self, components=()):
        app = self.module.Uninstall.__new__(self.module.Uninstall)
        app.base = Path('/site')
        app.args = argparse.Namespace(timeout=30, training_operator_overlay=self.training_overlay)
        app.context = 'test-context'
        app.remove_operators = set(components)
        app.operator_plans = []
        app.operator_cleanup_plans = []
        app.releases = []
        app.check_context = Mock()
        app.get = Mock(return_value=None)
        app.call = Mock()
        return app

    def training(self):
        deployment = obj('Deployment', 'training-operator', 'kubeflow',
            spec={'template': {'spec': {'containers': [{'image': 'ghcr.io/kubeflow/training-v1/training-operator:v1'}]}}})
        webhook = obj('ValidatingWebhookConfiguration', 'validator.training-operator.kubeflow.org',
            webhooks=[{'clientConfig': {'service': {'name': 'training-operator', 'namespace': 'kubeflow'}}}])
        binding = obj('ClusterRoleBinding', 'training-operator',
            subjects=[{'kind': 'ServiceAccount', 'name': 'training-operator', 'namespace': 'kubeflow'}])
        documents = [obj('Namespace', 'kubeflow'), obj('CustomResourceDefinition', 'pytorchjobs.kubeflow.org'),
            deployment, webhook, binding, obj('Service', 'training-operator', 'kubeflow'),
            obj('ServiceAccount', 'training-operator', 'kubeflow'), obj('ClusterRole', 'training-operator'),
            obj('Secret', 'training-operator-webhook-cert', 'kubeflow')]
        app = self.app(['training'])
        live = {(x['kind'].lower(), x['metadata']['name'], x['metadata'].get('namespace')): copy.deepcopy(x)
                for x in documents if x['kind'] not in ('Namespace', 'CustomResourceDefinition')}
        app.get.side_effect = lambda kind, name=None, namespace=None: live.get((kind.lower(), name, namespace))
        app.call.return_value = yaml.safe_dump_all(documents)
        return app, live

    def kuberay(self):
        app = self.app(['kuberay'])
        deployment = obj('Deployment', 'kuberay-operator', 'ray-system', spec={'template': {'spec': {
            'containers': [{'image': 'quay.io/kuberay/operator:v1.4.2'}]}}})
        deployment['metadata']['annotations'] = {'meta.helm.sh/release-name': 'kuberay-operator',
            'meta.helm.sh/release-namespace': 'ray-system'}
        rel = {'name': 'kuberay-operator', 'namespace': 'ray-system', 'chart': 'kuberay-operator-1.4.2', 'revision': '1'}
        app.releases = [rel]
        app.get.return_value = deployment
        app.call.return_value = yaml.safe_dump_all([deployment, obj('ServiceAccount', 'kuberay-operator', 'ray-system')])
        return app, deployment, rel

    def main_with_answers(self, answers, argv=()):
        app = types.SimpleNamespace(remove_operators=set(), preflight=Mock(), plan=Mock(),
            ask=self.module.Uninstall.ask, prepare_operator_removals=Mock(), prepare_operator_cleanup=Mock(), execute=Mock(return_value=0))
        with patch.object(self.module, 'Uninstall', return_value=app) as factory, \
             patch.object(self.module.shutil, 'which', return_value='/mock/tool'), \
             patch.object(sys, 'argv', ['uninstall.sh', *argv]), \
             patch('builtins.input', side_effect=answers) as prompt:
            result = self.module.main()
        app.args = factory.call_args.args[0]
        return app, prompt, result

    def test_interactive_defaults_use_install_paths(self):
        app, _, _ = self.main_with_answers(['y', 'y', 'y', 'y', 'y'])
        self.assertEqual(app.remove_operators, {'training', 'kuberay'})
        self.assertEqual(app.args.base, self.shared_root)
        self.assertEqual(app.args.training_operator_overlay, self.training_overlay)
        app.execute.assert_called_once()

    def test_base_override_does_not_change_training_source(self):
        app, _, _ = self.main_with_answers([], ['--base', '/another/runtime', '--dry-run'])
        self.assertEqual(app.args.base, '/another/runtime')
        self.assertEqual(app.args.training_operator_overlay, self.training_overlay)

    def test_empty_answers_preserve_both_controllers(self):
        app, prompt, _ = self.main_with_answers(['y', '', '', '', ''])
        self.assertEqual(app.remove_operators, set())
        self.assertEqual(prompt.call_count, 5)
        app.execute.assert_called_once()

    def test_choices_are_independent(self):
        for answers, selected in [(['y', 'n', 'n', 'y', 'n'], {'training'}),
                                  (['y', 'n', 'n', 'n', 'Y'], {'kuberay'}),
                                  (['y', 'n', 'n', 'yes', 'yes'], {'training', 'kuberay'})]:
            with self.subTest(selected=selected):
                app, _, _ = self.main_with_answers(answers)
                self.assertEqual(app.remove_operators, selected)

    def test_invalid_choice_reprompts(self):
        app, prompt, _ = self.main_with_answers(['y', 'n', 'n', 'maybe', '', 'n'])
        self.assertEqual(app.remove_operators, set())
        self.assertEqual(prompt.call_count, 6)

    def test_cancel_does_not_reach_operator_choices(self):
        app, prompt, _ = self.main_with_answers(['n'])
        self.assertEqual(prompt.call_count, 1)
        app.execute.assert_not_called()
        app.prepare_operator_removals.assert_not_called()

    def test_dry_run_never_prompts_or_executes(self):
        app, prompt, _ = self.main_with_answers([], ['--dry-run'])
        prompt.assert_not_called()
        app.prepare_operator_removals.assert_not_called()
        app.prepare_operator_cleanup.assert_not_called()
        app.execute.assert_not_called()

    def test_eof_before_all_choices_performs_no_teardown(self):
        app = types.SimpleNamespace(remove_operators=set(), preflight=Mock(), plan=Mock(),
            ask=self.module.Uninstall.ask, execute=Mock())
        with patch.object(self.module, 'Uninstall', return_value=app), \
             patch.object(self.module.shutil, 'which', return_value='/mock/tool'), \
             patch.object(sys, 'argv', ['uninstall.sh']), \
             patch('builtins.input', side_effect=['y', 'n', 'n', EOFError()]):
            with self.assertRaises(self.module.Stop):
                self.module.main()
        app.execute.assert_not_called()

    def test_default_retention_adds_no_extra_operator_queries(self):
        app = self.app()
        app.prepare_operator_removals()
        app.remove_optional_operators()
        app.get.assert_not_called()
        app.call.assert_not_called()

    def test_absent_operators_are_skipped(self):
        app = self.app(['training', 'kuberay'])
        app.call.return_value = yaml.safe_dump_all([obj('Deployment', 'training-operator', 'kubeflow')])
        app.prepare_operator_removals()
        self.assertEqual(app.operator_plans, [])
        self.assertEqual(app.call.call_count, 1)

    def test_training_renders_the_overlay_selected_by_installer(self):
        app, _ = self.training()
        app.prepare_operator_removals()
        app.call.assert_called_once_with(['kubectl', '--context', 'test-context', 'kustomize',
                                          self.training_overlay])

    def test_standalone_partial_cleanup_can_resume_without_deployment(self):
        app, live = self.training()
        live.pop(('deployment', 'training-operator', 'kubeflow'))
        app.prepare_operator_removals()
        deleted = []
        def delete(kind, value):
            key = (kind.lower(), value['metadata']['name'], value['metadata'].get('namespace'))
            deleted.append(key)
            live.pop(key)
        app.delete = delete
        app.remove_optional_operators()
        self.assertEqual(len(deleted), 6)
        self.assertFalse(live)

    def test_standalone_controller_phase_leaves_apis_for_separate_cleanup(self):
        app, live = self.training()
        app.prepare_operator_removals()
        deleted = []
        def delete(kind, value):
            key = (kind.lower(), value['metadata']['name'], value['metadata'].get('namespace'))
            deleted.append(key)
            live.pop(key)
        app.delete = delete
        app.remove_optional_operators()
        self.assertEqual(len(deleted), 7)
        self.assertEqual(deleted[0][0], 'validatingwebhookconfiguration')
        self.assertEqual(deleted[1][0], 'deployment')
        self.assertFalse(any(kind in {'customresourcedefinition', 'namespace', 'pytorchjob', 'rayjob'} for kind, _, _ in deleted))

    def test_shared_training_webhook_is_not_removed(self):
        app, live = self.training()
        live[('validatingwebhookconfiguration', 'validator.training-operator.kubeflow.org', None)]['webhooks'].append(
            {'clientConfig': {'service': {'name': 'other', 'namespace': 'shared'}}})
        with self.assertRaisesRegex(self.module.Stop, 'Shared Training admission'):
            app.prepare_operator_removals()

    def test_shared_training_binding_is_not_removed(self):
        app, live = self.training()
        live[('clusterrolebinding', 'training-operator', None)]['subjects'].append(
            {'kind': 'ServiceAccount', 'name': 'other', 'namespace': 'shared'})
        with self.assertRaisesRegex(self.module.Stop, 'Shared Training RBAC'):
            app.prepare_operator_removals()

    def test_unexpected_source_namespace_is_blocked(self):
        app, _ = self.training()
        documents = list(yaml.safe_load_all(app.call.return_value))
        documents.append(obj('Service', 'other', 'another-namespace'))
        app.call.return_value = yaml.safe_dump_all(documents)
        with self.assertRaisesRegex(self.module.Stop, 'another namespace'):
            app.prepare_operator_removals()

    def test_helm_plan_refuses_crds_namespace_and_jobs(self):
        for kind in ('CustomResourceDefinition', 'Namespace', 'RayJob', 'PersistentVolumeClaim'):
            with self.subTest(kind=kind):
                app, deployment, _ = self.kuberay()
                app.call.return_value = yaml.safe_dump_all([deployment, obj(kind, 'must-retain')])
                with self.assertRaisesRegex(self.module.Stop, 'owns data/API/namespace'):
                    app.prepare_operator_removals()

    def test_helm_ownership_mismatch_is_blocked(self):
        app, deployment, _ = self.kuberay()
        deployment['metadata']['annotations']['meta.helm.sh/release-name'] = 'unrelated'
        with self.assertRaisesRegex(self.module.Stop, 'ownership'):
            app.prepare_operator_removals()

    def test_ambiguous_operator_releases_are_blocked(self):
        app, _, rel = self.kuberay()
        app.releases.append(dict(rel, name='another'))
        with self.assertRaisesRegex(self.module.Stop, 'Ambiguous'):
            app.prepare_operator_removals()

    def test_controller_uid_change_blocks_removal(self):
        app, live = self.training()
        app.prepare_operator_removals()
        live[('deployment', 'training-operator', 'kubeflow')] = copy.deepcopy(live[('deployment', 'training-operator', 'kubeflow')])
        live[('deployment', 'training-operator', 'kubeflow')]['metadata']['uid'] = 'replacement'
        app.delete = Mock()
        with self.assertRaisesRegex(self.module.Stop, 'controller changed'):
            app.remove_optional_operators()
        app.delete.assert_not_called()

    def test_helm_revision_change_blocks_uninstall(self):
        app, _, rel = self.kuberay()
        app.prepare_operator_removals()
        app.call.reset_mock()
        app.call.return_value = json.dumps([dict(rel, revision='2')])
        with self.assertRaisesRegex(self.module.Stop, 'release changed'):
            app.remove_optional_operators()
        self.assertFalse(any('uninstall' in c.args[0] for c in app.call.call_args_list))

    def test_kuberay_uninstalls_only_the_confirmed_release_without_hooks(self):
        app, deployment, rel = self.kuberay()
        app.prepare_operator_removals()
        removed = []
        def command(argv, timeout=60):
            if 'uninstall' in argv:
                removed.append(argv)
                return ''
            return json.dumps([] if removed else [rel])
        app.call.side_effect = command
        app.get.side_effect = lambda *args: None if removed else deployment
        app.remove_optional_operators()
        self.assertEqual(len(removed), 1)
        self.assertIn('--no-hooks', removed[0])
        self.assertEqual(removed[0][4:7], ['kuberay-operator', '-n', 'ray-system'])

    def test_operator_groups_are_not_added_to_platform_teardown(self):
        self.assertNotIn('kubeflow.org', self.module.GROUPS)
        self.assertNotIn('ray.io', self.module.GROUPS)
        self.assertNotIn('kubeflow', self.module.RELEASES.values())
        self.assertNotIn('ray-system', self.module.RELEASES.values())
        self.assertIn('kubeflow', self.module.PROTECTED_NAMESPACES)
        self.assertIn('ray-system', self.module.PROTECTED_NAMESPACES)

    def test_optional_removal_waits_until_platform_custom_resources_are_drained(self):
        app = self.app()
        events = []
        for method in ('snapshot', 'protect_volumes', 'detach_builtin_addons', 'remove_webhooks',
                       'drain_custom_resources', 'drain_optional_operator_resources', 'remove_optional_operators',
                       'remove_optional_operator_apis', 'cleanup_rbac',
                       'remove_volume_objects', 'clean_nodes', 'archive_runtime'):
            setattr(app, method, lambda name=method: events.append(name))
        app.uninstall_release = lambda release: events.append('release:' + release)
        app.get.return_value = None
        app.agent_pods = lambda: []
        app.items = lambda kind: []
        app.call.return_value = '[]'
        app.crds, app.external, app.namespaces = [], [], set()
        app.problems, app.archive = [], Path('/mock/archive')
        app.delete_data = app.delete_files = True
        app.save = Mock()
        self.assertEqual(app.execute(), 0)
        self.assertLess(events.index('drain_custom_resources'), events.index('drain_optional_operator_resources'))
        self.assertLess(events.index('drain_optional_operator_resources'), events.index('remove_optional_operators'))
        self.assertLess(events.index('remove_optional_operators'), events.index('remove_optional_operator_apis'))
        self.assertLess(events.index('remove_optional_operators'), events.index('release:primus-safe'))



class OperatorAPICleanupTests(unittest.TestCase):
    setUp = OperatorUninstallTests.setUp
    app = OperatorUninstallTests.app

    def fixture(self, components=('kuberay',)):
        app = self.app(components)
        ns = self.module.OPTIONAL_OPERATORS['kuberay']['namespace']
        namespace = obj('Namespace', ns)
        crds = {name: obj('CustomResourceDefinition', name, spec={'group': 'ray.io'})
                for name in self.module.OPTIONAL_OPERATORS['kuberay']['crds']}
        resources = {name: [] for name in crds}
        resources['rayjobs.ray.io'] = [obj('RayJob', 'completed-test', 'default')]
        state = {'namespace': namespace, 'deployment': None}
        inventory = {'configmaps': [obj('ConfigMap', 'kube-root-ca.crt', ns)],
                     'serviceaccounts': [obj('ServiceAccount', 'default', ns)]}
        app.items = Mock(side_effect=lambda kind: [] if kind == 'deployments' else resources.get(kind, []))
        def get(kind, name=None, namespace=None):
            if kind == 'crd': return crds.get(name)
            if kind == 'namespace': return state['namespace'] if name == ns else None
            if kind == 'deployment': return state['deployment']
            return None
        app.get.side_effect = get
        app.operator_namespace_inventory = Mock(side_effect=lambda namespace: copy.deepcopy(inventory))
        events = []
        def delete(kind, value):
            events.append((kind, value['metadata']['name']))
            if kind == 'crd': crds.pop(value['metadata']['name'], None)
            elif kind == 'namespace': state['namespace'] = None
            else: resources[kind] = [x for x in resources[kind] if x['metadata']['uid'] != value['metadata']['uid']]
        app.delete = Mock(side_effect=delete)
        return app, state, crds, resources, inventory, events

    def test_unselected_apis_require_no_queries_or_mutations(self):
        app = self.app()
        app.prepare_operator_cleanup()
        app.drain_optional_operator_resources()
        app.remove_optional_operator_apis()
        app.get.assert_not_called()
        app.call.assert_not_called()

    def test_selected_scope_and_cross_namespace_instances_are_recorded(self):
        app, _, _, _, _, _ = self.fixture()
        app.prepare_operator_cleanup()
        plan, = app.operator_cleanup_plans
        self.assertEqual(plan['component'], 'kuberay')
        self.assertEqual(len(plan['crds']), 3)
        self.assertEqual(plan['instances']['rayjobs.ray.io'][0]['metadata']['namespace'], 'default')
        self.assertFalse(any(name.endswith('kubeflow.org') for name in plan['instances']))

    def test_crs_then_apis_then_namespace_and_repeat_is_safe(self):
        app, _, _, _, _, events = self.fixture()
        app.prepare_operator_cleanup()
        app.drain_optional_operator_resources()
        events.append(('controller', 'removed'))
        app.remove_optional_operator_apis()
        self.assertLess(events.index(('rayjobs.ray.io', 'completed-test')), events.index(('controller', 'removed')))
        self.assertLess(events.index(('controller', 'removed')), events.index(('crd', 'rayjobs.ray.io')))
        self.assertEqual(events[-1], ('namespace', 'ray-system'))
        before = list(events)
        app.drain_optional_operator_resources()
        app.remove_optional_operator_apis()
        self.assertEqual(events, before)

    def test_absent_controllers_still_remove_remaining_apis_and_namespace(self):
        app, state, crds, resources, _, events = self.fixture()
        resources['rayjobs.ray.io'] = []
        app.prepare_operator_cleanup()
        self.assertIsNone(state['deployment'])
        app.drain_optional_operator_resources()
        app.remove_optional_operator_apis()
        self.assertEqual(crds, {})
        self.assertIsNone(state['namespace'])
        self.assertEqual(len(events), 4)

    def test_training_and_ray_choices_remain_independent(self):
        app, _, _, _, _, events = self.fixture(('training',))
        app.prepare_operator_cleanup()
        app.drain_optional_operator_resources()
        app.remove_optional_operator_apis()
        self.assertFalse(events)
        self.assertEqual([p['component'] for p in app.operator_cleanup_plans], ['training'])

    def test_new_cr_after_confirmation_blocks_before_deletion(self):
        app, _, _, resources, _, events = self.fixture()
        app.prepare_operator_cleanup()
        resources['rayjobs.ray.io'].append(obj('RayJob', 'new-job', 'another-team'))
        with self.assertRaisesRegex(self.module.Stop, 'New Operator CR'):
            app.drain_optional_operator_resources()
        self.assertFalse(events)

    def test_existing_cr_blocks_crd_deletion(self):
        app, _, _, _, _, events = self.fixture()
        app.prepare_operator_cleanup()
        with self.assertRaisesRegex(self.module.Stop, 'still has instances'):
            app.remove_optional_operator_apis()
        self.assertFalse(any(kind == 'namespace' for kind, _ in events))

    def test_controller_reappearing_blocks_api_deletion(self):
        app, state, _, _, _, events = self.fixture()
        app.prepare_operator_cleanup()
        state['deployment'] = obj('Deployment', 'kuberay-operator', 'ray-system')
        with self.assertRaisesRegex(self.module.Stop, 'Controller reappeared'):
            app.remove_optional_operator_apis()
        self.assertFalse(events)

    def test_other_controller_sharing_apis_blocks_planning(self):
        app, _, _, _, _, events = self.fixture()
        foreign = obj('Deployment', 'other-ray', 'another-team', spec={'template': {'spec': {
            'containers': [{'image': 'quay.io/kuberay/operator:v1.4.2'}]}}})
        app.items.side_effect = lambda kind: [foreign] if kind == 'deployments' else []
        with self.assertRaisesRegex(self.module.Stop, 'Another Operator shares'):
            app.prepare_operator_cleanup()
        self.assertFalse(events)

    def test_unrelated_workload_or_storage_in_namespace_blocks_planning(self):
        for kind in ['Deployment', 'StatefulSet', 'DaemonSet', 'CronJob', 'PersistentVolumeClaim']:
            with self.subTest(kind=kind):
                app, _, _, _, inventory, events = self.fixture()
                inventory['foreign'] = [obj(kind, 'unrelated', 'ray-system')]
                with self.assertRaisesRegex(self.module.Stop, 'Shared Operator namespace'):
                    app.prepare_operator_cleanup()
                self.assertFalse(events)

    def test_new_namespace_resource_blocks_namespace_deletion(self):
        app, _, _, _, inventory, events = self.fixture()
        app.prepare_operator_cleanup()
        app.drain_optional_operator_resources()
        inventory['secrets'] = [obj('Secret', 'new-team-secret', 'ray-system')]
        with self.assertRaisesRegex(self.module.Stop, 'New resource in Operator namespace'):
            app.remove_optional_operator_apis()
        self.assertFalse(any(kind == 'namespace' for kind, _ in events))

    def test_protected_namespace_is_never_deleted(self):
        app = self.app(['kuberay']); app.items = Mock(return_value=[])
        with patch.dict(self.module.OPTIONAL_OPERATORS['kuberay'], namespace='kube-system'):
            with self.assertRaisesRegex(self.module.Stop, 'dedicated namespace'):
                app.prepare_operator_cleanup()
        app.get.assert_not_called()

    def test_orphan_cluster_objects_are_selected_by_exact_service_account(self):
        app = self.app(['kuberay'])
        binding = obj('ClusterRoleBinding', 'old-ray-binding', subjects=[
            {'kind': 'ServiceAccount', 'name': 'kuberay-operator', 'namespace': 'ray-system'}],
            roleRef={'kind': 'ClusterRole', 'name': 'old-ray-role'})
        foreign = obj('ClusterRoleBinding', 'foreign', subjects=[
            {'kind': 'ServiceAccount', 'name': 'other', 'namespace': 'other'}],
            roleRef={'kind': 'ClusterRole', 'name': 'other-role'})
        role = obj('ClusterRole', 'old-ray-role')
        app.items = lambda kind: [binding, foreign] if kind == 'clusterrolebindings' else []
        app.get.side_effect = lambda kind, name: role if name == 'old-ray-role' else None
        result = app.operator_cluster_objects('ray-system', 'kuberay-operator')
        self.assertEqual([(x['kind'], x['object']['metadata']['name']) for x in result],
                         [('clusterrolebindings', 'old-ray-binding'), ('clusterroles', 'old-ray-role')])

    def test_shared_orphan_cluster_binding_is_blocked(self):
        app = self.app(['kuberay'])
        binding = obj('ClusterRoleBinding', 'shared', subjects=[
            {'kind': 'ServiceAccount', 'name': 'kuberay-operator', 'namespace': 'ray-system'},
            {'kind': 'ServiceAccount', 'name': 'other', 'namespace': 'other'}])
        app.items = lambda kind: [binding] if kind == 'clusterrolebindings' else []
        with self.assertRaisesRegex(self.module.Stop, 'Shared Operator RBAC'):
            app.operator_cluster_objects('ray-system', 'kuberay-operator')

    def test_namespace_inventory_excludes_metrics_api_without_querying_it(self):
        app = self.app()
        app.k = Mock(return_value='pods\npods.metrics.k8s.io\n')
        app.get.return_value = {'items': [obj('Pod', 'controller-pod', 'kubeflow')]}
        result = app.operator_namespace_inventory('kubeflow')
        self.assertEqual(set(result), {'pods'})
        app.get.assert_called_once_with('pods', namespace='kubeflow')
        self.assertIn('--verbs=list,delete', app.k.call_args.args)

    def test_legacy_and_current_metrics_without_uid_do_not_block_cleanup(self):
        app, state, _, _, inventory, _ = self.fixture()
        inventory['pods.metrics.k8s.io'] = [{
            'kind': 'PodMetrics', 'metadata': {'name': 'old-controller', 'namespace': 'ray-system'}}]
        app.prepare_operator_cleanup()
        app.drain_optional_operator_resources()
        app.remove_optional_operator_apis()
        self.assertIsNone(state['namespace'])

    def test_missing_uid_on_persistent_object_blocks_before_teardown(self):
        app, _, _, _, inventory, events = self.fixture()
        inventory['configmaps'][0]['metadata'].pop('uid')
        with self.assertRaisesRegex(self.module.Stop, 'Missing metadata.uid.*configmaps'):
            app.prepare_operator_cleanup()
        self.assertFalse(events)

    def test_missing_uid_after_confirmation_blocks_namespace_deletion(self):
        app, _, _, _, inventory, events = self.fixture()
        app.prepare_operator_cleanup()
        app.drain_optional_operator_resources()
        inventory['secrets'] = [{'kind': 'Secret', 'metadata': {'name': 'malformed'}}]
        with self.assertRaisesRegex(self.module.Stop, 'Missing metadata.uid.*secrets'):
            app.remove_optional_operator_apis()
        self.assertFalse(any(kind == 'namespace' for kind, _ in events))

    def test_ray_api_order_drains_parents_before_clusters(self):
        names = self.module.OPTIONAL_OPERATORS['kuberay']['crds']
        self.assertLess(names.index('rayservices.ray.io'), names.index('rayjobs.ray.io'))
        self.assertLess(names.index('rayjobs.ray.io'), names.index('rayclusters.ray.io'))

if __name__ == '__main__':
    unittest.main()
