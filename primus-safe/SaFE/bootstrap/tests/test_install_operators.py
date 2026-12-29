#!/usr/bin/env python3
"""Offline Operator discovery/render and shell ordering regressions; no live writes."""
import base64
import copy
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('install_operators', ROOT / 'install-operators.py')
M = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(M)


def deployment(component='training'):
    ns, name = ('kubeflow', 'training-operator') if component == 'training' else ('ray-system', 'kuberay-operator')
    image = 'ghcr.io/kubeflow/training-v1/training-operator:v1-test' if component == 'training' else 'quay.io/kuberay/operator:v1.4.2'
    return {'kind': 'Deployment', 'metadata': {'name': name, 'namespace': ns, 'uid': 'keep-me', 'generation': 2},
            'spec': {'replicas': 1, 'template': {'metadata': {'labels': {'app': name}}, 'spec': {
                'containers': [{'name': name, 'image': image, 'volumeMounts': [{'name': 'cert', 'mountPath': '/tmp/serving-certs'}]}],
                'volumes': [{'name': 'cert', 'secret': {'secretName': 'tls'}}]}}},
            'status': {'observedGeneration': 2, 'updatedReplicas': 1, 'readyReplicas': 1, 'availableReplicas': 1}}


def crd(name, kind):
    return {'kind': 'CustomResourceDefinition', 'metadata': {'name': name}, 'spec': {
        'names': {'kind': kind}, 'versions': [{'name': 'v1', 'served': True, 'storage': True}]},
        'status': {'conditions': [{'type': 'Established', 'status': 'True'}]}}


class FakeReader:
    def __init__(self, component='training'):
        self.ds = [deployment(component)]
        self.rs = []
        self.objects = {('crd', name): crd(name, kind) for name, kind in M.REQUIRED[component].items()}
        encoded = base64.b64encode(b'test-certificate').decode()
        self.objects.update({('validatingwebhookconfigurations', None): {'items': [{'webhooks': [{
            'clientConfig': {'caBundle': encoded, 'service': {'name': 'webhook', 'namespace': 'kubeflow'}},
            'rules': [{'apiGroups': ['kubeflow.org'], 'resources': ['pytorchjobs']}]}]},]},
            ('service', 'webhook'): {'spec': {'selector': {'app': 'training-operator'}}},
            ('endpoints', 'webhook'): {'subsets': [{'addresses': [{'ip': '10.0.0.2'}]}]},
            ('secret', 'tls'): {'data': {'tls.crt': encoded, 'tls.key': encoded}}})

    def get(self, resource, name=None, namespace=None):
        if resource == 'deployments':
            return {'items': self.ds}
        return self.objects.get((resource, name))

    def releases(self):
        return self.rs


def inspect(reader, component='training'):
    ns, name = ('kubeflow', 'training-operator') if component == 'training' else ('ray-system', 'kuberay-operator')
    return M.inspect(reader, component, ns, name, name)


class DiscoveryTests(unittest.TestCase):
    def test_absent_controllers_allow_fresh_install_even_with_crds(self):
        for component in M.REQUIRED:
            reader = FakeReader(component); reader.ds = []
            self.assertEqual(inspect(reader, component)['state'], 'absent')

    def test_healthy_controller_preserves_identity_and_image(self):
        for component in M.REQUIRED:
            reader = FakeReader(component); original = copy.deepcopy(reader.ds)
            result = inspect(reader, component)
            self.assertEqual(result['state'], 'healthy', result)
            self.assertEqual(result['uid'], 'keep-me')
            self.assertEqual(reader.ds, original)

    def test_existing_controller_found_under_other_name_and_namespace(self):
        reader = FakeReader('kuberay')
        reader.ds[0]['metadata'].update(name='site-ray', namespace='custom')
        result = inspect(reader, 'kuberay')
        self.assertEqual((result['state'], result['namespace']), ('healthy', 'custom'))

    def test_multiple_controllers_block(self):
        reader = FakeReader(); reader.ds *= 2
        self.assertEqual(inspect(reader)['state'], 'blocked')

    def test_rollout_incomplete_scaled_zero_and_deleting_block(self):
        for change in ('lag', 'zero', 'deleting', 'unavailable'):
            reader = FakeReader(); d = reader.ds[0]
            if change == 'lag': d['status']['observedGeneration'] = 1
            if change == 'zero': d['spec']['replicas'] = 0
            if change == 'deleting': d['metadata']['deletionTimestamp'] = 'now'
            if change == 'unavailable': d['status']['availableReplicas'] = 0
            self.assertEqual(inspect(reader)['state'], 'blocked', change)

    def test_release_without_controller_and_pending_release_block(self):
        reader = FakeReader('kuberay')
        reader.rs = [{'name': 'kuberay-operator', 'namespace': 'ray-system', 'status': 'pending-install'}]
        self.assertEqual(inspect(reader, 'kuberay')['state'], 'blocked')
        reader.ds = []
        self.assertEqual(inspect(reader, 'kuberay')['state'], 'blocked')

    def test_missing_v1_api_or_crd_establishment_blocks(self):
        for broken in (None, {'kind': 'CustomResourceDefinition', 'metadata': {}, 'spec': {'names': {'kind': 'PyTorchJob'}, 'versions': []}}):
            reader = FakeReader(); reader.objects['crd', 'pytorchjobs.kubeflow.org'] = broken
            self.assertEqual(inspect(reader)['state'], 'blocked')

    def test_training_webhook_must_have_ca_endpoint_and_tls_secret(self):
        for key in [('validatingwebhookconfigurations', None), ('endpoints', 'webhook'), ('secret', 'tls')]:
            reader = FakeReader(); reader.objects[key] = None
            self.assertEqual(inspect(reader)['state'], 'blocked', key)
        reader = FakeReader()
        reader.objects['validatingwebhookconfigurations', None]['items'][0]['webhooks'][0]['clientConfig']['caBundle'] = ''
        self.assertEqual(inspect(reader)['state'], 'blocked')

    def test_read_failure_is_not_absence(self):
        reader = FakeReader()
        reader.get = lambda *args: (_ for _ in ()).throw(ValueError('Forbidden'))
        with self.assertRaisesRegex(ValueError, 'Forbidden'): inspect(reader)

    def test_reader_only_uses_get_and_helm_list(self):
        calls = []
        def run(args, **kwargs):
            calls.append(args)
            return subprocess.CompletedProcess(args, 0, '{}', '')
        with patch.object(M.subprocess, 'run', side_effect=run):
            reader = M.Reader('site'); reader.get('deployments'); reader.get('crd', 'pytorchjobs.kubeflow.org'); reader.releases()
        self.assertTrue(all('get' in c or 'list' in c for c in calls))
        self.assertFalse(any(any(v in c for v in ['apply', 'install', 'upgrade', 'delete', 'patch']) for c in calls))


class RenderTests(unittest.TestCase):
    def docs(self):
        return [{'kind': 'Namespace', 'metadata': {'name': 'kubeflow'}}, deployment(), crd('pytorchjobs.kubeflow.org', 'PyTorchJob')]

    def test_pin_image_scope_deployment_and_keep_crd_unchanged(self):
        original = self.docs(); rendered = M.render_training(original, 'site/training:v1', 'site=chosen', 'kubeflow', 'training-operator')
        pod = rendered[1]['spec']['template']['spec']
        self.assertEqual(pod['containers'][0]['image'], 'site/training:v1')
        self.assertEqual(pod['containers'][0]['imagePullPolicy'], 'IfNotPresent')
        self.assertEqual(pod['nodeSelector'], {'site': 'chosen'})
        self.assertEqual(pod['volumes'], original[1]['spec']['template']['spec']['volumes'])
        self.assertEqual(rendered[2], original[2])
        self.assertNotEqual(rendered[1], original[1])

    def test_v2_and_wrong_namespace_rejected(self):
        docs = self.docs(); docs[-1]['spec']['versions'][0]['name'] = 'v2'
        with self.assertRaisesRegex(ValueError, 'v1 standalone'): M.render_training(docs, 'x:v1', 'site=a', 'kubeflow', 'training-operator')
        with self.assertRaisesRegex(ValueError, 'namespace/deployment'): M.render_training(self.docs(), 'x:v1', 'site=a', 'other', 'training-operator')


class ShellTests(unittest.TestCase):
    def run_shell(self, body):
        with tempfile.TemporaryDirectory() as tmp:
            functions = Path(tmp) / 'functions.sh'
            functions.write_text((ROOT / 'install.sh').read_text().rsplit('\npreflight\n', 1)[0])
            return subprocess.run(['bash', '-c', 'functions=$1; shift; source "$functions"\n' + body, 'test', str(functions)], capture_output=True, text=True)

    def test_existing_healthy_needs_no_sources_and_performs_no_writes(self):
        q = self.run_shell('''operator_read() { printf '{"state":"healthy","reason":"ready","namespace":"n","deployment":"d"}'; }
TRAINING_OPERATOR_SRC=/does-not-exist; KUBERAY_CHART=/does-not-exist
operator_archive() { echo UNEXPECTED; return 90; }
k() { echo UNEXPECTED; return 90; }; h() { echo UNEXPECTED; return 90; }
prepare_operators
operators
''')
        self.assertEqual(q.returncode, 0, q.stderr)
        self.assertNotIn('UNEXPECTED', q.stdout)

    def test_partial_install_stops_before_writes(self):
        q = self.run_shell('''operator_read() { printf '{"state":"blocked","reason":"not Ready"}'; }
k() { echo UNEXPECTED; }; h() { echo UNEXPECTED; }
prepare_operators
''')
        self.assertNotEqual(q.returncode, 0)
        self.assertIn('not Ready', q.stderr)
        self.assertNotIn('UNEXPECTED', q.stdout)

    def test_fresh_order_and_retry_prerequisites(self):
        text = (ROOT / 'install.sh').read_text()
        main = text.rsplit('\npreflight\n', 1)[1]
        self.assertLess(main.index('if [[ "$DRY_RUN"'), main.index('\nimages\n'))
        self.assertLess(main.index('\nnodes\n'), main.index('\noperators\n'))
        self.assertLess(main.index('\noperators\n'), main.index('started=false'))
        self.assertIn('images nodes operators foundation', text)
        self.assertNotIn('k get crd pytorchjobs.kubeflow.org rayjobs.ray.io', text)

    def test_fresh_missing_manifest_stops_no_write(self):
        q = self.run_shell('''operator_read() { printf '{"state":"absent","reason":"missing"}'; }
TRAINING_OPERATOR_PLAN='{"state":"healthy"}'
k() { echo UNEXPECTED; }; h() { echo UNEXPECTED; }
operators
''')
        self.assertNotEqual(q.returncode, 0)
        self.assertIn('disappeared after preflight', q.stderr)
        self.assertNotIn('UNEXPECTED', q.stdout)

    def test_fresh_training_crds_before_controller_then_ray(self):
        q = self.run_shell('''operator_read() { printf '{"state":"absent","reason":"missing"}'; }
TRAINING_OPERATOR_PLAN='{"state":"absent"}'; KUBERAY_PLAN='{"state":"absent"}'
TRAINING_OPERATOR_MANIFEST='kind: Namespace'; KUBERAY_MANIFEST='kind: Deployment'
verify_manifest_images() { echo CHECK; }; apply_operator_crds() { echo CRDS; }
ensure_namespace() { echo "NAMESPACE:$1"; }
k() { if [[ "$1" == wait ]]; then echo "NAMESPACE_READY:$2"; else cat >/dev/null; echo APPLY; fi; }; h() { echo HELM_INSTALL; }
wait_deploy() { echo ROLLOUT; }; wait_operator_ready() { echo READY; }
operators
''')
        self.assertEqual(q.returncode, 0, q.stderr)
        self.assertEqual(q.stdout.split(), ['CHECK','NAMESPACE:kubeflow','NAMESPACE_READY:namespace/kubeflow','CRDS','APPLY','ROLLOUT','READY','CHECK','NAMESPACE:ray-system','NAMESPACE_READY:namespace/ray-system','CRDS','HELM_INSTALL','READY'])

    def test_chart_options_keep_current_semantics(self):
        q = self.run_shell('prepare_kuberay_args; printf "%s\\n" "${KUBERAY_HELM_ARGS[@]}"')
        self.assertEqual(q.returncode, 0, q.stderr)
        for value in ['env[0].value=false', 'leaderElectionEnabled=true', 'singleNamespaceInstall=false', 'image.repository=primus-safe-kuberay-operator', 'image.tag=v1.0.0', 'resources.requests.memory=4Gi']:
            self.assertIn(value, q.stdout)


if __name__ == '__main__':
    unittest.main(verbosity=2)
