#!/usr/bin/env python3
"""Read-only Operator discovery and local Training Operator manifest rendering.

All cluster commands in this helper are reads. install.sh owns installation,
confirmation, image loading and retry order; this helper never applies resources.
"""
import argparse
import base64
import copy
import importlib.util
import json
import subprocess
import sys
from pathlib import Path

import yaml

REQUIRED = {
    'training': {'pytorchjobs.kubeflow.org': 'PyTorchJob'},
    'kuberay': {'rayjobs.ray.io': 'RayJob', 'rayclusters.ray.io': 'RayCluster',
                'rayservices.ray.io': 'RayService'},
}


class Reader:
    def __init__(self, context):
        self.context = context

    def command(self, args):
        q = subprocess.run(args, capture_output=True, text=True, timeout=40)
        if q.returncode:
            raise ValueError('Read failed: ' + ' '.join(args[:8]) + ': ' + q.stderr.strip()[:1000])
        return json.loads(q.stdout) if q.stdout.strip() else None

    def get(self, resource, name=None, namespace=None):
        args = ['kubectl', '--context', self.context, '--request-timeout=25s', 'get', resource]
        if name:
            args += [name, '--ignore-not-found']
        if namespace:
            args += ['-n', namespace]
        elif resource == 'deployments':
            args += ['-A']
        return self.command(args + ['-o', 'json'])

    def releases(self):
        return self.command(['helm', '--kube-context', self.context, 'list', '-A', '--all', '-o', 'json']) or []


def items(obj):
    return (obj or {}).get('items', [])


def deployment_matches(obj, component, namespace, name):
    meta = obj['metadata']
    if meta.get('namespace') == namespace and meta.get('name') == name:
        return True
    labels = meta.get('labels', {})
    containers = obj.get('spec', {}).get('template', {}).get('spec', {}).get('containers', [])
    if component == 'training':
        return (labels.get('control-plane') == 'kubeflow-training-operator' or
                any(c.get('image', '').split('@')[0].rsplit(':', 1)[0].endswith('/training-operator')
                    for c in containers))
    return (labels.get('app.kubernetes.io/name') == 'kuberay-operator' or
            any(c.get('name') == 'kuberay-operator' or '/kuberay/operator:' in c.get('image', '')
                for c in containers))


def deployment_ready(obj):
    spec, status = obj.get('spec', {}), obj.get('status', {})
    desired = spec.get('replicas', 1)
    return (not obj['metadata'].get('deletionTimestamp') and desired > 0 and
            status.get('observedGeneration', 0) >= obj['metadata'].get('generation', 1) and
            status.get('updatedReplicas', 0) == desired and
            status.get('readyReplicas', 0) == desired and
            status.get('availableReplicas', 0) >= desired)


def api_ready(crd, kind):
    return bool(crd and not crd['metadata'].get('deletionTimestamp') and
                crd.get('spec', {}).get('names', {}).get('kind') == kind and
                any(v.get('name') == 'v1' and v.get('served') for v in crd['spec'].get('versions', [])) and
                any(c.get('type') == 'Established' and c.get('status') == 'True'
                    for c in crd.get('status', {}).get('conditions', [])))


def has_bytes(value):
    try:
        return bool(base64.b64decode(value or '', validate=True))
    except (ValueError, TypeError):
        return False


def training_webhook_ready(reader, deployment):
    namespace = deployment['metadata']['namespace']
    labels = deployment['spec']['template']['metadata'].get('labels', {})
    hooks = []
    for config in items(reader.get('validatingwebhookconfigurations')):
        for hook in config.get('webhooks', []):
            if any('kubeflow.org' in r.get('apiGroups', []) and
                   any(x in r.get('resources', []) for x in ['pytorchjobs', 'pytorchjobs/*', '*'])
                   for r in hook.get('rules', [])):
                service = hook.get('clientConfig', {}).get('service', {})
                if service.get('namespace') == namespace:
                    hooks.append(hook)
    if not hooks:
        return 'PyTorchJob validating webhook is absent in the controller namespace'
    for hook in hooks:
        client = hook.get('clientConfig', {})
        if not has_bytes(client.get('caBundle')):
            return 'PyTorchJob webhook CA is not initialized'
        ref = client.get('service', {})
        service = reader.get('service', ref.get('name'), namespace)
        selector = (service or {}).get('spec', {}).get('selector', {})
        if not selector or not all(labels.get(k) == v for k, v in selector.items()):
            return 'PyTorchJob webhook Service does not select the existing controller'
        endpoints = reader.get('endpoints', ref['name'], namespace)
        if not any(s.get('addresses') for s in (endpoints or {}).get('subsets', [])):
            return 'PyTorchJob webhook Service has no ready endpoint'
    pod = deployment['spec']['template']['spec']
    cert_volumes = {m['name'] for c in pod.get('containers', []) for m in c.get('volumeMounts', [])
                    if 'serving-certs' in m.get('mountPath', '') or 'webhook' in m.get('mountPath', '')}
    for volume in pod.get('volumes', []):
        if volume['name'] in cert_volumes and volume.get('secret', {}).get('secretName'):
            secret = reader.get('secret', volume['secret']['secretName'], namespace)
            data = (secret or {}).get('data', {})
            if not all(has_bytes(data.get(k)) for k in ['tls.crt', 'tls.key']):
                return 'Training Operator mounted TLS Secret is not initialized'
    return None


def inspect(reader, component, namespace, name, release):
    deployments = [d for d in items(reader.get('deployments'))
                   if deployment_matches(d, component, namespace, name)]
    chart_prefix = 'training-operator-' if component == 'training' else 'kuberay-operator-'
    releases = [r for r in reader.releases() if r.get('chart', '').startswith(chart_prefix) or
                r.get('name') == release and r.get('namespace') == namespace]
    result = {'component': component, 'namespace': namespace, 'deployment': name}

    def state(value, reason):
        return dict(result, state=value, reason=reason)

    if len(deployments) > 1:
        return state('blocked', 'Multiple controller Deployments exist; refusing a duplicate installation')
    if not deployments:
        if releases:
            return state('blocked', 'Helm release exists without its controller; inspect/repair it before retrying')
        return state('absent', 'No existing controller or Operator Helm release found')
    deployment = deployments[0]
    meta = deployment['metadata']
    result.update(namespace=meta['namespace'], deployment=meta['name'], uid=meta['uid'],
                  images=[c['image'] for c in deployment['spec']['template']['spec']['containers']])
    if not deployment_ready(deployment):
        return state('blocked', 'Existing controller is scaled down, terminating or not fully rolled out/Ready; no automatic overwrite')
    for crd, kind in REQUIRED[component].items():
        if not api_ready(reader.get('crd', crd), kind):
            return state('blocked', crd + ' is missing, not Established or does not serve the required v1 API')
    if any(r.get('status') != 'deployed' for r in releases):
        return state('blocked', 'An existing Operator Helm release is not deployed; no automatic upgrade/rollback')
    if component == 'training':
        reason = training_webhook_ready(reader, deployment)
        if reason:
            return state('blocked', reason)
    return state('healthy', 'Existing v1 APIs and controller are ready; preserve its release, image and configuration')


def render_training(docs, image, selector, namespace, deployment_name):
    docs = copy.deepcopy(docs)
    required = REQUIRED['training']
    crds = {d['metadata']['name']: d for d in docs if d.get('kind') == 'CustomResourceDefinition'}
    for name, kind in required.items():
        crd = crds.get(name)
        if not crd or crd['spec'].get('names', {}).get('kind') != kind or not any(
                v.get('name') == 'v1' and v.get('served') for v in crd['spec'].get('versions', [])):
            raise ValueError('Use the v1 standalone overlay containing PyTorchJob/v1, not manifests/v2')
    deployments = [d for d in docs if d.get('kind') == 'Deployment']
    if len(deployments) != 1:
        raise ValueError('Training Operator source must render exactly one controller Deployment')
    deployment = deployments[0]
    if deployment['metadata'].get('namespace') != namespace or deployment['metadata']['name'] != deployment_name:
        raise ValueError('Training source namespace/deployment differs from SITE CONFIG; use a matching overlay')
    if not any(d.get('kind') == 'Namespace' and d['metadata']['name'] == namespace for d in docs):
        raise ValueError('Training source must include its standalone Namespace')
    if any(d['metadata'].get('namespace') not in (None, namespace) for d in docs):
        raise ValueError('Training source unexpectedly contains another namespace')
    containers = deployment['spec']['template']['spec']['containers']
    if len(containers) != 1:
        raise ValueError('Expected one Training Operator controller container; review custom sidecars explicitly')
    containers[0]['image'] = image
    spec = importlib.util.spec_from_file_location('install_manifests', Path(__file__).with_name('install-manifests.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    key, value = selector.split('=', 1)
    return [module.transform(d, key, value) for d in docs]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='mode', required=True)
    check = commands.add_parser('inspect')
    check.add_argument('--context', required=True)
    check.add_argument('--component', choices=REQUIRED, required=True)
    check.add_argument('--namespace', required=True)
    check.add_argument('--deployment', required=True)
    check.add_argument('--release', required=True)
    render = commands.add_parser('render-training')
    render.add_argument('--image', required=True)
    render.add_argument('--selector', required=True)
    render.add_argument('--namespace', required=True)
    render.add_argument('--deployment', required=True)
    args = parser.parse_args()
    if args.mode == 'inspect':
        print(json.dumps(inspect(Reader(args.context), args.component, args.namespace, args.deployment, args.release)))
    else:
        docs = [d for d in yaml.safe_load_all(sys.stdin) if d]
        yaml.safe_dump_all(render_training(docs, args.image, args.selector, args.namespace, args.deployment),
                           sys.stdout, sort_keys=False)


if __name__ == '__main__':
    try:
        main()
    except (ValueError, KeyError, subprocess.TimeoutExpired) as exc:
        print('Operator prerequisite check failed: ' + str(exc), file=sys.stderr)
        raise SystemExit(1)
