#!/usr/bin/env bash
# Modified by Hygon Information Technology Co., Ltd., 2026.

# Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.

# Interactive teardown for the existing-Kubernetes installation in INSTALL_SOURCE.md.
# Requires ordinary-account python3/kubectl/helm with delegated cluster permissions.
# Never invoke this script as part of validation except with --help or --dry-run.
set -euo pipefail
command -v python3 >/dev/null || { echo "python3 is required" >&2; exit 1; }
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
PRIMUS_SAFE_BOOTSTRAP_DIR="$SCRIPT_DIR" exec python3 -c "$(cat <<'PRIMUS_UNINSTALL_PY'
"""Self-contained implementation embedded in bootstrap/uninstall.sh.
No host root/sudo, no blanket finalizer removal, no deletion of physical Nodes.
"""
import argparse
import base64
import tempfile
import datetime as dt
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import time

RELEASES = {
    'primus-safe': 'primus-safe', 'primus-safe-cr': 'primus-safe',
    'primus-robust': 'primus-robust', 'training-analysis': 'primus-safe',
    'training-notification': 'training-notification-system',
    'node-agent': 'primus-safe', 'primus-pgo': 'primus-safe',
    'grafana-operator': 'primus-safe',
    'primus-safe-platform-addons': 'primus-safe',
}
# Keep optional operators outside the default platform teardown. Selecting one
# explicitly opts into its controller, CR instances, CRDs and dedicated namespace.
OPTIONAL_OPERATORS = {
    'training': {'label': 'Training Operator',
        'namespace': os.environ.get('TRAINING_OPERATOR_NAMESPACE', 'kubeflow'),
        'deployment': os.environ.get('TRAINING_OPERATOR_DEPLOYMENT', 'training-operator'),
        'chart_prefix': 'training-operator-',
        'crds': ('jaxjobs.kubeflow.org', 'mpijobs.kubeflow.org', 'paddlejobs.kubeflow.org',
                 'pytorchjobs.kubeflow.org', 'tfjobs.kubeflow.org', 'xgboostjobs.kubeflow.org')},
    'kuberay': {'label': 'KubeRay',
        'namespace': os.environ.get('KUBERAY_NAMESPACE', 'ray-system'),
        'deployment': os.environ.get('KUBERAY_DEPLOYMENT', 'kuberay-operator'),
        'chart_prefix': 'kuberay-operator-',
        'crds': ('rayservices.ray.io', 'rayjobs.ray.io', 'rayclusters.ray.io')},
}
BUILTINS = {
    'node-agent': ('primus-safe', 'node-agent.0.2.0', '0.2.0'),
    'training-analysis': ('primus-safe', 'training-analysis.0.1.0', '0.1.0'),
    'training-notification': ('training-notification-system', 'training-notification.0.1.0', '0.1.0'),
}

def builtin_identity(obj):
    h = obj.get('spec', {}).get('addonSource', {}).get('helm') or {}
    component = h.get('releaseName')
    expected = BUILTINS.get(component)
    return bool(expected and h.get('url') == 'builtin://' + component and
                (h.get('namespace') or 'default') == expected[0] and
                (h.get('template') or {}).get('name') == expected[1] and
                h.get('chartVersion') == expected[2])

GROUPS = {
    'hygon.com', 'analysis.primus-safe.io', 'notifications.primus-safe.io',
    'grafana.integreatly.org', 'postgres-operator.crunchydata.com',
    'operator.victoriametrics.com', 'opensearch.opster.io',
    'fluentbit.fluent.io', 'fluentd.fluent.io',
}
PROTECTED_NAMESPACES = {'default', 'kube-system', 'kube-public', 'kube-node-lease',
    'kubeflow', 'ray-system', 'cert-manager', 'network-operator', 'ingress-nginx', 'volcano-system', 'monitoring'}
PREFIX = re.compile(r'^(primus-safe|primus-robust)[./]')
ORDER = [
    'opsjobs.hygon.com', 'workloads.hygon.com', 'tensorboardsessions.hygon.com',
    'trainingnotificationsubscriptions.notifications.primus-safe.io',
    'traininganalysissessions.analysis.primus-safe.io',
    'traininganalysisshards.analysis.primus-safe.io',
    'traininganalysisevents.analysis.primus-safe.io',
    'workspaces.hygon.com', 'addons.hygon.com', 'clusters.hygon.com',
    'nodes.hygon.com', 'faults.hygon.com',
]

class Stop(RuntimeError):
    pass

class Uninstall:
    def __init__(self, args):
        self.args = args
        self.base = Path(args.base).resolve()
        self.context = self.call(['kubectl', 'config', 'current-context']).strip()
        if not self.context:
            raise Stop('kubectl current-context is empty')
        self.cluster_uid = self.get('namespace', 'kube-system')['metadata']['uid']
        self.namespaces = set(RELEASES.values())
        self.crds = []
        self.crs = {}
        self.pvcs = []
        self.pvs = []
        self.problems = []
        self.archive = None
        self.remove_operators = set()
        self.operator_plans = []
        self.operator_cleanup_plans = []

    @staticmethod
    def call(argv, timeout=60):
        result = subprocess.run(argv, text=True, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, timeout=timeout)
        if result.returncode:
            raise Stop('Command failed: ' + ' '.join(argv[:8]) + '\n' + result.stderr.strip())
        return result.stdout

    def k(self, *argv, timeout=60):
        return self.call(['kubectl', '--context', self.context, *argv], timeout)

    def get(self, kind, name=None, namespace=None):
        argv = ['get', kind]
        if name:
            argv += [name, '--ignore-not-found']
        if namespace:
            argv += ['-n', namespace]
        elif not name:
            argv += ['-A']
        argv += ['-o', 'json', '--request-timeout=30s']
        text = self.k(*argv)
        return json.loads(text) if text.strip() else None

    def items(self, kind):
        return self.get(kind)['items']

    def owned(self, obj):
        ann = obj.get('metadata', {}).get('annotations', {})
        release = ann.get('meta.helm.sh/release-name')
        return release in RELEASES and ann.get('meta.helm.sh/release-namespace') == RELEASES[release]

    def check_context(self):
        if self.get('namespace', 'kube-system')['metadata']['uid'] != self.cluster_uid:
            raise Stop('Target cluster UID changed. Stopping before the next phase.')

    def preflight(self):
        all_crds = self.items('crd')
        self.crds = [x for x in all_crds if x['spec']['group'] in GROUPS]
        for crd in self.crds:
            name = crd['metadata']['name']
            self.crs[name] = self.items(name)
        for obj in self.crs.get('workspaces.hygon.com', []):
            self.namespaces.add(obj['metadata']['name'])
        for ns in self.items('namespace'):
            labels = ns['metadata'].get('labels', {})
            if any(k in labels for k in ['primus-safe.workspace.id', 'primus-safe.workload.workspace']):
                self.namespaces.add(ns['metadata']['name'])
        if self.namespaces & PROTECTED_NAMESPACES:
            raise Stop('Protected namespace cannot be a SaFE workspace: ' + ', '.join(sorted(self.namespaces & PROTECTED_NAMESPACES)))
        for obj in self.crs.get('clusters.hygon.com', []):
            spec = obj.get('spec', {})
            if spec.get('managementMode') != 'Imported':
                raise Stop('Provisioned Cluster detected: ' + obj['metadata']['name'] +
                           '. Detach it deliberately first; this script must never trigger Kubespray reset.')
            if spec.get('importPolicy', {}).get('manageAddons'):
                raise Stop('Imported Cluster manages Addons: ' + obj['metadata']['name'] +
                           '. Review its addon ownership before uninstalling.')
        self.builtin_addons = self.crs.get('addons.hygon.com', [])
        checked_clusters = set()
        for addon in self.builtin_addons:
            if not builtin_identity(addon):
                raise Stop('Unsupported/shared Addon; review ownership before uninstalling: ' + addon['metadata']['name'])
            cluster_name = (addon.get('spec', {}).get('cluster') or {}).get('name')
            if not cluster_name:
                raise Stop('Builtin Addon has no target cluster: ' + addon['metadata']['name'])
            if cluster_name not in checked_clusters:
                self.verify_builtin_target(cluster_name)
                checked_clusters.add(cluster_name)
        for crd in self.crds:
            if crd['spec']['group'] == 'hygon.com':
                continue
            for obj in self.crs[crd['metadata']['name']]:
                ns = obj['metadata'].get('namespace')
                if ns not in self.namespaces and not self.owned(obj):
                    raise Stop('Shared operator has an external custom resource; refusing global CRD deletion: ' +
                               crd['metadata']['name'] + '/' + (ns + '/' if ns else '') + obj['metadata']['name'])
        self.releases = json.loads(self.call(['helm', '--kube-context', self.context,
                                              'list', '-A', '--all', '-o', 'json']))
        for rel in self.releases:
            if rel['namespace'] in self.namespaces and rel['name'] not in RELEASES:
                raise Stop('Another Helm release uses a target namespace: ' + rel['namespace'] + '/' + rel['name'])
            if rel['name'] in RELEASES and rel['namespace'] != RELEASES[rel['name']]:
                raise Stop('Target release uses an unexpected namespace: ' + rel['name'])
        self.pvcs = [x for x in self.items('pvc') if x['metadata']['namespace'] in self.namespaces]
        self.pvs = [x for x in self.items('pv') if x.get('spec', {}).get('claimRef', {}).get('namespace') in self.namespaces]
        for kind in ['validatingwebhookconfigurations', 'mutatingwebhookconfigurations']:
            for obj in self.items(kind):
                services = [w.get('clientConfig', {}).get('service', {}).get('namespace') for w in obj.get('webhooks', [])]
                if any(ns in self.namespaces for ns in services) and any(ns not in self.namespaces for ns in services):
                    raise Stop('Mixed shared webhook configuration: ' + obj['metadata']['name'])
        agents = self.agent_pods()
        for pod in agents:
            if pod['metadata']['namespace'] != 'primus-safe':
                raise Stop('Another Node Agent exists outside primus-safe: ' + pod['metadata']['name'])
            if any(e.get('name') == 'DEPLOYMENT_MODE' and e.get('value') == 'standalone'
                   for c in pod['spec'].get('containers', []) for e in c.get('env', [])):
                raise Stop('A standalone Node Agent is active; do not remove its shared fences with this script.')
        self.generated_cluster_roles = set()
        for binding in self.items('clusterrolebindings'):
            subjects = binding.get('subjects', [])
            if self.owned(binding) or (subjects and all(s.get('kind') == 'ServiceAccount' and s.get('namespace') in self.namespaces for s in subjects)):
                self.generated_cluster_roles.add(binding.get('roleRef', {}).get('name'))
        owned_uids = {x['metadata']['uid'] for values in self.crs.values() for x in values}
        cluster_ids = {x['metadata']['name'] for x in self.crs.get('clusters.hygon.com', [])}
        self.external = []
        for kind in ['secrets', 'configmaps', 'rolebindings', 'serviceaccounts']:
            for obj in self.items(kind):
                meta = obj['metadata']
                if meta.get('namespace') in self.namespaces:
                    continue
                child = any(ref.get('uid') in owned_uids for ref in meta.get('ownerReferences', []))
                image_copy = (kind == 'secrets' and meta.get('labels', {}).get('primus-safe.secret.type') == 'image' and
                              meta['name'] in {c + '-primus-safe-image' for c in cluster_ids})
                if self.owned(obj) or child or image_copy:
                    self.external.append((kind, obj))
        self.paths = [
            self.base / 'primusbench-results', self.base / 'node-agent/state',
            self.base / 'node-agent/journal',
            self.base / 'code/primus-safe/SaFE/node-agent/runtime-integrated',
            self.base / 'code/primus-safe/SaFE/node-agent/logs-integrated',
            self.base / 'code/primus-safe/SaFE/node-agent/journals-integrated',
        ]
        for pod in agents:
            for v in pod['spec'].get('volumes', []):
                if v.get('name') == 'node-agent-state':
                    hp = Path(v['hostPath']['path']).resolve()
                    if not any(hp == p or p in hp.parents for p in self.paths):
                        raise Stop('Unknown live Agent state path; refusing to leave it behind: ' + str(hp))
        for p in self.paths:
            if p.is_symlink() or self.base not in p.resolve().parents:
                raise Stop('Unsafe runtime path: ' + str(p))

    def verify_builtin_target(self, name):
        # Never send a delete to another cluster through an Addon finalizer.
        cluster = self.get('clusters.hygon.com', name)
        spec = (cluster or {}).get('spec', {})
        ref = spec.get('kubeconfigSecretRef') or {}
        ns = ref.get('namespace') or 'primus-safe'
        if spec.get('managementMode') != 'Imported' or ns != 'primus-safe' or not ref.get('name'):
            raise Stop('Cannot verify local Imported Addon target: ' + name)
        secret = self.get('secret', ref['name'], ns)
        encoded = (secret or {}).get('data', {}).get(ref.get('key') or 'config')
        if not encoded:
            raise Stop('Addon target kubeconfig is missing: ' + name)
        with tempfile.TemporaryDirectory(prefix='primus-uninstall-target-') as directory:
            config = Path(directory) / 'config'
            config.write_bytes(base64.b64decode(encoded, validate=True))
            config.chmod(0o600)
            raw = self.call(['kubectl', '--kubeconfig', str(config), 'get', 'namespace',
                             'kube-system', '-o', 'json', '--request-timeout=30s'])
        if json.loads(raw)['metadata']['uid'] != self.cluster_uid:
            raise Stop('Builtin Addon targets another cluster; refusing to unlink: ' + name)

    def detach_builtin_addons(self):
        # Keep RM and installer Jobs alive until normal finalizers finish cleanup.
        for addon in self.items('addons.hygon.com') if 'addons.hygon.com' in self.crs else []:
            if not builtin_identity(addon):
                raise Stop('Unsupported Addon appeared during uninstall: ' + addon['metadata']['name'])
            self.verify_builtin_target(addon['spec']['cluster']['name'])
            print('Unlinking builtin Addon; Helm release retained until CRs are drained:', addon['metadata']['name'])
            self.delete('addons.hygon.com', addon)
        if 'addons.hygon.com' in self.crs and self.items('addons.hygon.com'):
            raise Stop('Addon records were recreated; stop concurrent deployments before retrying.')

    def plan(self):
        print('Context:', self.context, '\nCluster UID:', self.cluster_uid)
        print('Releases:', ', '.join(r['name'] for r in self.releases if r['name'] in RELEASES) or '(none)')
        print('Builtin Addons to unlink:', ', '.join(x['metadata']['name'] for x in self.builtin_addons) or '(none)')
        print('Namespaces:', ', '.join(sorted(self.namespaces)))
        print('Custom resources:', sum(len(v) for v in self.crs.values()), ' CRDs:', len(self.crds))
        print('CRD groups:', ', '.join(sorted(GROUPS)))
        print('Other positively-owned namespaced objects:', len(self.external))
        print('PVCs:', ', '.join(x['metadata']['namespace'] + '/' + x['metadata']['name'] for x in self.pvcs) or '(none)')
        print('PVs:', ', '.join(x['metadata']['name'] for x in self.pvs) or '(none)')
        print('Platform runtime/report paths:')
        for p in self.paths:
            if p.exists():
                print(' ', p)
        print('Training Operator / KubeRay: 默认保留；选择 y 将清理控制器、对应 CR 实例、CRD 和专用命名空间。')
        print('Preserved: Kubernetes Nodes, unselected Operators and their APIs/namespaces, cert-manager,')
        print('  scheduler, Ingress, networking, device plugins/exporters, StorageClass/shared mounts,')
        print('  existing images, project source, datasets, models and checkpoint HostPaths.')
        print('Stop creating new tasks/workspaces and concurrent management operations before confirming.')
        print('This is an uninstall of SaFE records. n for persistent data retains old PV contents,')
        print('credentials/CR exports and archived runtime records; a fresh install does not reuse them.')

    @staticmethod
    def ask(question):
        while True:
            try:
                answer = input(question + ' [y/n，默认 n]: ').strip().lower()
            except EOFError:
                raise Stop('No interactive input. Nothing further will be deleted.')
            if answer in ('', 'n', 'no'):
                return False
            if answer in ('y', 'yes'):
                return True
            print('Please enter y or n.')

    def save(self, name, value):
        p = self.archive / name
        p.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n')
        p.chmod(0o600)

    def snapshot(self):
        stamp = dt.datetime.now().strftime('%Y%m%dT%H%M%S') + '-' + str(os.getpid())
        self.archive = self.base / 'write' / ('primus-safe-uninstall-' + stamp)
        if self.archive.parent.is_symlink():
            raise Stop('Archive parent must not be a symlink')
        self.archive.parent.mkdir(parents=True, exist_ok=True)
        self.archive.mkdir(mode=0o700)
        self.save('plan.json', {'context': self.context, 'clusterUid': self.cluster_uid,
                  'namespaces': sorted(self.namespaces), 'deleteVolumeData': self.delete_data,
                  'deleteRuntimeFiles': self.delete_files, 'paths': [str(p) for p in self.paths],
                  'removeOptionalOperators': sorted(self.remove_operators)})
        self.save('pvcs.json', self.pvcs)
        self.save('pvs.json', self.pvs)
        self.save('nodes.json', self.items('nodes'))
        self.save('helm-releases.json', self.releases)
        self.save('optional-operators.json', self.operator_plans)
        self.save('optional-operator-api-cleanup.json', self.operator_cleanup_plans)
        if not self.delete_data:
            self.save('custom-resources.json', self.crs)
        # Database/SSH keys are needed to recover retained data. Never print their values.
        if not self.delete_data:
            secrets = [x for x in self.items('secrets') if x['metadata']['namespace'] in self.namespaces]
            secrets += [obj for kind, obj in self.external if kind == 'secrets']
            self.save('secrets.json', secrets)
        print('Private uninstall/recovery record:', self.archive)

    def mutate(self, *args, timeout=60):
        print('+ kubectl', ' '.join(args[:5]), flush=True)
        return self.k(*args, timeout=timeout)

    def delete(self, kind, obj):
        meta = obj['metadata']
        ns = meta.get('namespace')
        args = [kind, meta['name']] + (['-n', ns] if ns else [])
        current = self.get(kind, meta['name'], ns)
        if not current:
            return
        if current['metadata']['uid'] != meta['uid']:
            raise Stop('Object UID changed; refusing deletion: ' + kind + '/' + meta['name'])
        self.mutate('delete', *args, '--ignore-not-found', '--wait=false')
        self.wait_absent(kind, meta, ns)

    def wait_absent(self, kind, meta, namespace=None):
        deadline = time.monotonic() + self.args.timeout
        while True:
            current = self.get(kind, meta['name'], namespace)
            if not current:
                return
            if current['metadata']['uid'] != meta['uid']:
                raise Stop('Object was replaced during deletion: ' + kind + '/' + meta['name'])
            if time.monotonic() >= deadline:
                raise Stop('Deletion/reclaim timed out: ' + kind + '/' + meta['name'] +
                           '. Inspect its controller, finalizers and events; no finalizer was forced off.')
            time.sleep(2)

    def remove_webhooks(self):
        for kind in ['validatingwebhookconfigurations', 'mutatingwebhookconfigurations']:
            for obj in self.items(kind):
                service_ns = [w.get('clientConfig', {}).get('service', {}).get('namespace') for w in obj.get('webhooks', [])]
                if self.owned(obj) or (service_ns and all(ns in self.namespaces for ns in service_ns)):
                    self.delete(kind, obj)

    def uninstall_release(self, release):
        ns = RELEASES[release]
        live = json.loads(self.call(['helm', '--kube-context', self.context, 'list', '-n', ns, '--all', '-o', 'json']))
        if not any(x['name'] == release for x in live):
            return
        print('+ helm uninstall', release, '-n', ns, '--no-hooks', flush=True)
        try:
            self.call(['helm', '--kube-context', self.context, 'uninstall', release, '-n', ns,
                       '--no-hooks', '--wait', '--timeout', str(self.args.timeout) + 's'], self.args.timeout + 60)
        except Stop as error:
            # A chart may own its release namespace. Namespace deletion also removes
            # Helm's storage Secret before the final release-history purge.
            message = str(error)
            if ('Failed to purge the release: release: not found' not in message or
                    'uninstallation completed with 1 error(s)' not in message):
                raise
            remaining = json.loads(self.call(['helm', '--kube-context', self.context,
                'list', '-n', ns, '--all', '-o', 'json']))
            if any(x['name'] == release for x in remaining) or self.get('namespace', ns):
                raise
            print('Namespace and release already removed; Helm history purge was redundant:', release, flush=True)

    def prepare_operator_removals(self):
        """Plan exact controller resources; APIs are planned and removed separately."""
        self.operator_plans = []
        if not self.remove_operators:
            return
        try:
            import yaml
        except ImportError:
            raise Stop('Optional Operator uninstall requires python3 PyYAML, as used by install.sh.')
        allowed = {'Deployment', 'Service', 'ServiceAccount', 'Role', 'RoleBinding',
                   'ClusterRole', 'ClusterRoleBinding', 'Secret', 'ConfigMap',
                   'ValidatingWebhookConfiguration', 'MutatingWebhookConfiguration',
                   'PodDisruptionBudget', 'Certificate', 'Issuer'}
        cluster_scoped = {'ClusterRole', 'ClusterRoleBinding', 'ValidatingWebhookConfiguration',
                          'MutatingWebhookConfiguration'}
        for component in ('training', 'kuberay'):
            if component not in self.remove_operators:
                continue
            cfg = OPTIONAL_OPERATORS[component]
            ns, name = cfg['namespace'], cfg['deployment']
            deployment = self.get('deployment', name, ns)
            if deployment:
                images = [c.get('image', '').split('@')[0].rsplit(':', 1)[0]
                          for c in deployment.get('spec', {}).get('template', {}).get('spec', {}).get('containers', [])]
                expected_image = '/training-operator' if component == 'training' else '/kuberay/operator'
                labels = deployment['metadata'].get('labels', {})
                if not any(x.endswith(expected_image) for x in images) and not (
                    component == 'kuberay' and labels.get('app.kubernetes.io/name') == 'kuberay-operator'
                ):
                    raise Stop('Unexpected Operator controller identity: ' + ns + '/' + name)
            release_rows = [x for x in self.releases if x['namespace'] == ns and
                            x.get('chart', '').startswith(cfg['chart_prefix'])]
            ann = (deployment or {}).get('metadata', {}).get('annotations', {})
            helm_name = ann.get('meta.helm.sh/release-name')
            if len(release_rows) > 1 or (helm_name and not any(x['name'] == helm_name for x in release_rows)):
                raise Stop('Ambiguous/shared Operator Helm ownership: ' + cfg['label'])
            if release_rows:
                release = release_rows[0]
                if deployment and (helm_name != release['name'] or
                                   ann.get('meta.helm.sh/release-namespace') != ns):
                    raise Stop('Operator Deployment and Helm ownership differ: ' + cfg['label'])
                manifest = self.call(['helm', '--kube-context', self.context, 'get', 'manifest',
                                      release['name'], '-n', ns])
                documents = [d for d in yaml.safe_load_all(manifest) if d]
                # Helm must not delete shared API definitions, namespaces or jobs.
                # CRDs installed from a chart's crds/ directory are not in this manifest.
                if any(d.get('kind') not in allowed for d in documents):
                    raise Stop('Operator Helm manifest owns data/API/namespace or unsupported resources; '
                               'refusing automatic uninstall: ' + cfg['label'])
                controllers = [d for d in documents if d.get('kind') == 'Deployment']
                if len(controllers) != 1 or controllers[0]['metadata']['name'] != name:
                    raise Stop('Unexpected Operator Helm controller set: ' + cfg['label'])
                if any(d.get('metadata', {}).get('namespace', ns) != ns for d in documents):
                    raise Stop('Operator Helm manifest spans another namespace: ' + cfg['label'])
                self.operator_plans.append({'component': component, 'namespace': ns,
                    'deployment': deployment, 'release': release, 'objects': []})
                continue
            if not deployment and component != 'training':
                print('Optional Operator already absent:', cfg['label'], flush=True)
                continue
            if component != 'training':
                raise Stop('Non-Helm KubeRay installation requires its original removal manifest; preserved.')
            try:
                manifest = self.call(['kubectl', '--context', self.context, 'kustomize',
                                      self.args.training_operator_overlay])
            except Stop:
                if deployment or any(self.get(kind, name) for kind in ('clusterrole', 'clusterrolebinding')):
                    raise
                print('Controller/source absent; continuing selected API/namespace cleanup:', cfg['label'])
                continue
            documents = [d for d in yaml.safe_load_all(manifest) if d]
            source_controllers = [d for d in documents if d.get('kind') == 'Deployment']
            if len(source_controllers) != 1 or source_controllers[0]['metadata']['name'] != name:
                raise Stop('Training source does not match the selected controller; preserved.')
            objects = []
            seen = set()
            for doc in documents:
                kind = doc.get('kind')
                if kind in ('CustomResourceDefinition', 'Namespace'):
                    continue
                if kind not in allowed:
                    raise Stop('Unsupported Training controller resource: ' + str(kind))
                meta = doc['metadata']
                obj_ns = None if kind in cluster_scoped else meta.get('namespace', ns)
                if obj_ns not in (None, ns):
                    raise Stop('Training source spans another namespace; preserved.')
                key = (kind, meta['name'], obj_ns)
                if key in seen:
                    raise Stop('Duplicate Training source identity: ' + str(key))
                seen.add(key)
                live = self.get(kind, meta['name'], obj_ns)
                if not live:
                    continue
                if live['metadata'].get('annotations', {}).get('meta.helm.sh/release-name'):
                    raise Stop('Standalone Training resource belongs to Helm: ' + meta['name'])
                if kind.endswith('WebhookConfiguration'):
                    services = [h.get('clientConfig', {}).get('service') for h in live.get('webhooks', [])]
                    if not services or any(not s or s.get('namespace') != ns or s.get('name') != name for s in services):
                        raise Stop('Shared Training admission configuration; preserved: ' + meta['name'])
                if kind in ('RoleBinding', 'ClusterRoleBinding'):
                    subjects = live.get('subjects', [])
                    if not subjects or any(s.get('kind') != 'ServiceAccount' or s.get('namespace') != ns or
                                           s.get('name') != name for s in subjects):
                        raise Stop('Shared Training RBAC binding; preserved: ' + meta['name'])
                objects.append({'kind': kind, 'object': live})
            if not objects:
                print('Optional Operator already absent:', cfg['label'], flush=True)
                continue
            self.operator_plans.append({'component': component, 'namespace': ns,
                'deployment': deployment, 'release': None, 'objects': objects})
        for plan in self.operator_plans:
            print('Optional Operator removal:', OPTIONAL_OPERATORS[plan['component']]['label'],
                  plan['namespace'], 'Helm' if plan['release'] else 'standalone manifest', flush=True)

    def remove_optional_operators(self):
        # Called only after SaFE Workloads/workspaces finish deletion, while the
        # prerequisite controllers are still present to process their finalizers.
        for plan in self.operator_plans:
            self.check_context()
            cfg = OPTIONAL_OPERATORS[plan['component']]
            old = plan['deployment']
            current = self.get('deployment', cfg['deployment'], plan['namespace'])
            if (current or {}).get('metadata', {}).get('uid') != (old or {}).get('metadata', {}).get('uid'):
                raise Stop('Operator controller changed after confirmation; preserved: ' + cfg['label'])
            if plan['release']:
                rel = plan['release']
                rows = json.loads(self.call(['helm', '--kube-context', self.context, 'list',
                    '-n', plan['namespace'], '--all', '-o', 'json']))
                live = next((x for x in rows if x['name'] == rel['name']), None)
                if not live or any(live.get(k) != rel.get(k) for k in ('chart', 'revision', 'namespace')):
                    raise Stop('Operator Helm release changed after confirmation; preserved: ' + cfg['label'])
                print('+ helm uninstall', rel['name'], '-n', plan['namespace'], '--no-hooks', flush=True)
                self.call(['helm', '--kube-context', self.context, 'uninstall', rel['name'],
                    '-n', plan['namespace'], '--no-hooks', '--wait', '--timeout', str(self.args.timeout)+'s'],
                    self.args.timeout + 60)
                remaining = json.loads(self.call(['helm', '--kube-context', self.context, 'list',
                    '-n', plan['namespace'], '--all', '-o', 'json']))
                if any(x['name'] == rel['name'] for x in remaining):
                    raise Stop('Operator Helm release remains: ' + rel['name'])
            else:
                # Remove admission before its Service; use exact recorded object
                # identities and the existing UID guard, never broad labels/delete -k.
                priority = {'ValidatingWebhookConfiguration': 0, 'MutatingWebhookConfiguration': 0,
                            'Deployment': 1, 'Service': 2}
                for item in sorted(plan['objects'], key=lambda x: priority.get(x['kind'], 3)):
                    self.check_context()
                    self.delete(item['kind'], item['object'])
            if self.get('deployment', cfg['deployment'], plan['namespace']):
                raise Stop('Operator Deployment remains: ' + cfg['label'])
            print('Optional Operator controller removed:', cfg['label'], '(selected API/namespace cleanup follows)', flush=True)

    def operator_namespace_inventory(self, namespace):
        """Read every listable namespaced API, including custom resources."""
        kinds = self.k('api-resources', '--verbs=list,delete', '--namespaced=true', '-o', 'name').splitlines()
        result = {}
        for kind in sorted(set(kinds)):
            # Aggregated metrics are observations, not persisted deletion targets.
            if kind.endswith('.metrics.k8s.io'):
                continue
            objects = (self.get(kind, namespace=namespace) or {}).get('items', [])
            if objects:
                result[kind] = objects
        list(self.operator_namespace_objects(result))
        return result

    def operator_namespace_objects(self, inventory):
        # Also accept snapshots made by older versions that included PodMetrics.
        for kind, objects in inventory.items():
            if kind.endswith('.metrics.k8s.io'):
                continue
            for obj in objects:
                meta = obj.get('metadata', {})
                if not meta.get('uid'):
                    raise Stop('Missing metadata.uid for persistent namespace resource: ' +
                               kind + '/' + meta.get('name', '<unknown>'))
                yield kind, obj

    def operator_cluster_objects(self, namespace, name):
        """Identify orphaned RBAC/webhooks by exact controller service identity."""
        result, role_names = [], set()
        bindings = self.items('clusterrolebindings')
        for binding in bindings:
            subjects = binding.get('subjects', [])
            selected = [s for s in subjects if s.get('kind') == 'ServiceAccount' and
                        s.get('namespace') == namespace and s.get('name') == name]
            if not selected:
                continue
            if len(selected) != len(subjects):
                raise Stop('Shared Operator RBAC binding; review before full cleanup: ' + binding['metadata']['name'])
            result.append({'kind': 'clusterrolebindings', 'object': binding})
            if binding.get('roleRef', {}).get('kind') == 'ClusterRole':
                role_names.add(binding['roleRef']['name'])
        selected_uids = {x['object']['metadata']['uid'] for x in result}
        for role_name in sorted(role_names):
            if role_name.startswith('system:') or role_name in {'cluster-admin', 'admin', 'edit', 'view'}:
                continue
            if any(b.get('roleRef', {}).get('name') == role_name and b['metadata']['uid'] not in selected_uids for b in bindings):
                raise Stop('Shared Operator ClusterRole; review before full cleanup: ' + role_name)
            role = self.get('clusterrole', role_name)
            if role:
                result.append({'kind': 'clusterroles', 'object': role})
        for kind in ('validatingwebhookconfigurations', 'mutatingwebhookconfigurations'):
            for webhook in self.items(kind):
                services = [x.get('clientConfig', {}).get('service') for x in webhook.get('webhooks', [])]
                selected = [x for x in services if x and x.get('namespace') == namespace and x.get('name') == name]
                if selected and len(selected) != len(services):
                    raise Stop('Shared Operator admission registration; review before full cleanup: ' + webhook['metadata']['name'])
                if selected:
                    result.append({'kind': kind, 'object': webhook})
        return result

    def prepare_operator_cleanup(self):
        """Inventory the selected API deletion scope before any cluster mutation."""
        self.operator_cleanup_plans = []
        if not self.remove_operators:
            return
        deployments = self.items('deployments')
        used_namespaces = set()
        for component in ('training', 'kuberay'):
            if component not in self.remove_operators:
                continue
            cfg = OPTIONAL_OPERATORS[component]
            ns, name = cfg['namespace'], cfg['deployment']
            if (ns in PROTECTED_NAMESPACES and ns not in {'kubeflow', 'ray-system'}) or ns in RELEASES.values():
                raise Stop('Full Operator cleanup requires a dedicated namespace: ' + ns)
            if ns in used_namespaces:
                raise Stop('Selected Operators share a namespace; review before full cleanup: ' + ns)
            used_namespaces.add(ns)
            suffix = '/training-operator' if component == 'training' else '/kuberay/operator'
            for obj in deployments:
                meta = obj['metadata']
                images = [c.get('image', '').split('@')[0].rsplit(':', 1)[0]
                          for c in obj['spec']['template']['spec'].get('containers', [])]
                if any(image.endswith(suffix) for image in images) and (meta.get('namespace'), meta['name']) != (ns, name):
                    raise Stop('Another Operator shares the cluster APIs; refusing CRD deletion: ' + cfg['label'])
            crds, instances = [], {}
            for crd_name in cfg['crds']:
                crd = self.get('crd', crd_name)
                if not crd:
                    continue
                if crd.get('spec', {}).get('group') != crd_name.split('.', 1)[1]:
                    raise Stop('Unexpected CRD group: ' + crd_name)
                crds.append(crd)
                instances[crd_name] = json.loads(json.dumps(self.items(crd_name)))
            namespace = self.get('namespace', ns)
            inventory = self.operator_namespace_inventory(ns) if namespace else {}
            list(self.operator_namespace_objects(inventory))
            # Namespace deletion must not erase unrelated controllers or storage.
            for kind, objects in inventory.items():
                for obj in objects:
                    if obj.get('kind') == 'PersistentVolumeClaim' or (obj.get('kind') in
                            {'Deployment', 'DaemonSet', 'StatefulSet', 'CronJob'} and obj['metadata']['name'] != name):
                        raise Stop('Shared Operator namespace contains workloads/storage; review before deletion: ' +
                                   ns + '/' + kind + '/' + obj['metadata']['name'])
            plan = {'component': component, 'namespace': namespace, 'crds': crds,
                    'instances': instances, 'namespace_objects': inventory,
                    'cluster_objects': self.operator_cluster_objects(ns, name)}
            self.operator_cleanup_plans.append(plan)
            print('Full Operator cleanup:', cfg['label'], 'namespace=' + ns,
                  'CRDs=' + str(len(crds)), 'CRs=' + str(sum(map(len, instances.values()))), flush=True)
            for kind, objects in instances.items():
                for obj in objects:
                    print('  Delete CR:', kind, obj['metadata'].get('namespace', ''), obj['metadata']['name'])

    def drain_optional_operator_resources(self):
        # Run while the controllers are still available to finish CR finalizers.
        for plan in self.operator_cleanup_plans:
            for kind, originals in plan['instances'].items():
                expected = {x['metadata']['uid'] for x in originals}
                current = self.items(kind)
                if any(x['metadata']['uid'] not in expected for x in current):
                    raise Stop('New Operator CR appeared after confirmation: ' + kind)
                for obj in current:
                    self.check_context()
                    self.delete(kind, obj)
                if self.items(kind):
                    raise Stop('Operator CRs remain or were recreated: ' + kind)

    def remove_optional_operator_apis(self):
        for plan in self.operator_cleanup_plans:
            cfg = OPTIONAL_OPERATORS[plan['component']]
            self.check_context()
            if self.get('deployment', cfg['deployment'], cfg['namespace']):
                raise Stop('Controller reappeared; refusing API deletion: ' + cfg['label'])
            for item in plan.get('cluster_objects', []):
                if item['kind'] == 'clusterroles' and any(
                        x.get('roleRef', {}).get('name') == item['object']['metadata']['name']
                        for x in self.items('clusterrolebindings')):
                    raise Stop('Operator ClusterRole still referenced; refusing deletion: ' + item['object']['metadata']['name'])
                self.delete(item['kind'], item['object'])
            for obj in plan['crds']:
                name = obj['metadata']['name']
                if self.get('crd', name):
                    if self.items(name):
                        raise Stop('CRD still has instances; refusing deletion: ' + name)
                    self.delete('crd', obj)
            namespace = plan['namespace']
            if namespace and self.get('namespace', cfg['namespace']):
                inventory = self.operator_namespace_inventory(cfg['namespace'])
                expected = {obj['metadata']['uid'] for _, obj in
                            self.operator_namespace_objects(plan['namespace_objects'])}
                for kind, obj in self.operator_namespace_objects(inventory):
                    # Kubernetes may regenerate these automatic namespace objects.
                    default = obj.get('kind') == 'Event' or (obj.get('kind'), obj['metadata']['name']) in {
                        ('ConfigMap', 'kube-root-ca.crt'), ('ServiceAccount', 'default')}
                    if not default and obj['metadata']['uid'] not in expected:
                        raise Stop('New resource in Operator namespace; review before deletion: ' +
                                   cfg['namespace'] + '/' + kind + '/' + obj['metadata']['name'])
                self.delete('namespace', namespace)
            for name in cfg['crds']:
                if self.get('crd', name):
                    raise Stop('Operator CRD remains: ' + name)
            if self.get('namespace', cfg['namespace']):
                raise Stop('Operator namespace remains: ' + cfg['namespace'])
            print('Optional Operator fully removed:', cfg['label'], '(controller/CRs/CRDs/namespace)', flush=True)

    def agent_pods(self):
        result = []
        for p in self.items('pods'):
            if p.get('status', {}).get('phase') in ('Succeeded', 'Failed'):
                continue
            spec = p.get('spec', {})
            if (spec.get('serviceAccountName') == 'primus-safe-node-agent' or
                p['metadata'].get('labels', {}).get('app.kubernetes.io/name') == 'primus-safe-node-agent' or
                any(e.get('name') == 'DEPLOYMENT_MODE' and e.get('value') in ('integrated', 'standalone')
                    for c in spec.get('containers', []) for e in c.get('env', []))):
                result.append(p)
        return result

    def protect_volumes(self):
        # Retain all PVs before *any* owner CR is removed. GC/operator deletes of PVCs
        # cannot destroy storage while CR finalizers run. Data=y is handled explicitly later.
        for pv in self.pvs:
            current = self.get('pv', pv['metadata']['name'])
            if current:
                if current['metadata']['uid'] != pv['metadata']['uid']:
                    raise Stop('PV UID changed: ' + pv['metadata']['name'])
                patch = [{'op': 'test', 'path': '/metadata/uid', 'value': pv['metadata']['uid']},
                         {'op': 'add', 'path': '/spec/persistentVolumeReclaimPolicy', 'value': 'Retain'}]
                self.mutate('patch', 'pv', pv['metadata']['name'], '--type=json', '-p', json.dumps(patch))

    def drain_custom_resources(self):
        names = [x['metadata']['name'] for x in self.crds]
        rest = [x for x in names if x not in ORDER]
        rest.sort(key=lambda x: (0 if x.endswith('.hygon.com') else 2 if x.endswith('.postgres-operator.crunchydata.com') else 1, x))
        ordered = [x for x in ORDER if x in names] + rest
        for name in ordered:
            # Refetch because a parent deletion may already have removed its children.
            for obj in self.items(name):
                self.delete(name, obj)
        for name in names:
            if self.items(name):
                raise Stop('Custom resources were recreated: ' + name)

    def cleanup_rbac(self):
        bindings = self.items('clusterrolebindings')
        refs = set(self.generated_cluster_roles)
        for obj in bindings:
            subjects = obj.get('subjects', [])
            own_subjects = subjects and all(s.get('kind') == 'ServiceAccount' and
                                           s.get('namespace') in self.namespaces for s in subjects)
            if self.owned(obj) or own_subjects:
                if obj.get('roleRef', {}).get('kind') == 'ClusterRole':
                    refs.add(obj['roleRef']['name'])
                self.delete('clusterrolebindings', obj)
        remaining_refs = {x.get('roleRef', {}).get('name') for x in self.items('clusterrolebindings')}
        for obj in self.items('clusterroles'):
            name = obj['metadata']['name']
            generated = name in refs and name.startswith(('primus-', 'fluent-operator-fluent-bit', 'training-analysis', 'training-notification', 'grafana-operator'))
            if name.startswith('system:') or name in {'cluster-admin', 'admin', 'edit', 'view'}:
                continue
            if (self.owned(obj) or generated) and name not in remaining_refs:
                self.delete('clusterroles', obj)
        for kind in ['apiservices', 'priorityclasses']:
            for obj in self.items(kind):
                if self.owned(obj) or (kind == 'apiservices' and
                                      obj.get('spec', {}).get('service', {}).get('namespace') in self.namespaces):
                    self.delete(kind, obj)

    def remove_volume_objects(self):
        for pvc in self.pvcs:
            self.delete('pvc', pvc)
        for pv in self.pvs:
            name = pv['metadata']['name']
            current = self.get('pv', name)
            if not current:
                continue
            if current['metadata']['uid'] != pv['metadata']['uid']:
                raise Stop('PV UID changed: ' + name)
            # Only dynamic volumes have a known provisioner responsible for deleting backing storage.
            dynamic = bool(current['metadata'].get('annotations', {}).get('pv.kubernetes.io/provisioned-by'))
            if self.delete_data and dynamic:
                patch = [{'op': 'test', 'path': '/metadata/uid', 'value': current['metadata']['uid']},
                         {'op': 'add', 'path': '/spec/persistentVolumeReclaimPolicy', 'value': 'Delete'}]
                self.mutate('patch', 'pv', name, '--type=json', '-p', json.dumps(patch))
                # Let the still-running storage provisioner reclaim storage and remove
                # the PV itself. Explicit PV deletion can race old provisioners.
                self.wait_absent('pv', current['metadata'])
            else:
                print('RETAINED PV/backing storage:', name,
                      '(static storage needs storage-owner review)' if self.delete_data else '')

    def clean_nodes(self):
        if self.agent_pods():
            raise Stop('Node Agent Pods still exist; refusing to remove mode-lock annotations.')
        for node in self.items('nodes'):
            meta = node['metadata']
            patch = [{'op': 'test', 'path': '/metadata/uid', 'value': meta['uid']},
                     {'op': 'test', 'path': '/metadata/resourceVersion', 'value': meta['resourceVersion']}]
            for field in ('labels', 'annotations'):
                for key in meta.get(field, {}):
                    if PREFIX.match(key):
                        patch.append({'op': 'remove', 'path': '/metadata/' + field + '/' + key.replace('~', '~0').replace('/', '~1')})
            taints = node.get('spec', {}).get('taints', [])
            retained = [x for x in taints if not PREFIX.match(x.get('key', ''))]
            if len(retained) != len(taints):
                patch.append({'op': 'replace', 'path': '/spec/taints', 'value': retained})
            if len(patch) > 2:
                self.mutate('patch', 'node', meta['name'], '--type=json', '-p', json.dumps(patch))
            latest = self.get('node', meta['name'])
            conditions = latest.get('status', {}).get('conditions', [])
            patch = [{'op': 'test', 'path': '/metadata/uid', 'value': meta['uid']},
                     {'op': 'test', 'path': '/metadata/resourceVersion', 'value': latest['metadata']['resourceVersion']}]
            for i in range(len(conditions) - 1, -1, -1):
                if PREFIX.match(conditions[i].get('type', '')):
                    patch.append({'op': 'remove', 'path': '/status/conditions/' + str(i)})
            if len(patch) > 2:
                self.mutate('patch', 'node', meta['name'], '--subresource=status', '--type=json', '-p', json.dumps(patch))

    def archive_runtime(self):
        active = [p for p in self.items('pods') if p.get('status', {}).get('phase') not in ('Succeeded', 'Failed')]
        for index, path in enumerate(self.paths):
            if not path.exists():
                continue
            if path.is_symlink() or path.resolve() != path or self.base not in path.parents:
                raise Stop('Runtime path became unsafe: ' + str(path))
            for pod in active:
                for volume in pod['spec'].get('volumes', []):
                    hp = volume.get('hostPath', {}).get('path')
                    if hp:
                        mount = Path(hp).resolve()
                        if mount == path or mount in path.parents or path in mount.parents:
                            raise Stop('Runtime path still visible to an active Pod: ' + str(path))
            dest = self.archive / ('runtime-' + str(index) + '-' + path.name)
            # Rename only, never cross-filesystem copy/delete. Free the install paths even
            # when n was selected, without discarding durable node-agent transition records.
            try:
                path.rename(dest)
            except OSError as error:
                self.problems.append('Runtime path could not be archived; original path remains: ' + str(path) + ' (' + str(error) + ')')
                continue
            print('Archived runtime:', path, '->', dest)
            if self.delete_files:
                try:
                    shutil.rmtree(dest) if dest.is_dir() else dest.unlink()
                except OSError as error:
                    self.problems.append('Archived files not fully erased: ' + str(dest) + ' (' + str(error) + ')')

    def execute(self):
        self.check_context()
        self.snapshot()
        self.protect_volumes()
        self.detach_builtin_addons()
        # Disable only this stack's admission registrations, while its controllers
        # remain available to finish CR deletion. Do not alter conversion/finalizers.
        self.remove_webhooks()
        # Keep API/analysis/notification controllers running until their CRs are gone.
        self.uninstall_release('node-agent')
        if self.get('daemonset', 'primus-safe-node-agent', 'primus-safe'):
            self.delete('daemonset', self.get('daemonset', 'primus-safe-node-agent', 'primus-safe'))
        deadline = time.monotonic() + self.args.timeout
        while self.agent_pods():
            if time.monotonic() >= deadline:
                raise Stop('Node Agent Pods did not stop. Mode-lock/state was not removed.')
            time.sleep(2)
        self.check_context()
        self.drain_custom_resources()  # all controllers still installed here
        self.check_context()
        self.drain_optional_operator_resources()
        self.remove_optional_operators()
        self.remove_optional_operator_apis()
        self.check_context()
        for rel in ['training-notification', 'training-analysis', 'primus-safe-platform-addons', 'primus-safe-cr',
                    'primus-robust', 'primus-safe', 'grafana-operator', 'primus-pgo']:
            self.uninstall_release(rel)
        # Keep API definitions until Helm has processed its CR manifests, otherwise
        # helm uninstall may fail with 'no matches for kind'. All CR instances are gone.
        for crd in self.crds:
            if self.get('crd', crd['metadata']['name']):
                self.delete('crd', crd)
        self.cleanup_rbac()
        for kind, obj in self.external:
            self.delete(kind, obj)
        self.remove_volume_objects()
        for ns in sorted(self.namespaces):
            obj = self.get('namespace', ns)
            if obj:
                self.delete('namespace', obj)
        self.clean_nodes()
        left = [x['metadata']['name'] for x in self.items('crd') if x['spec']['group'] in GROUPS]
        if left:
            raise Stop('CRDs remain: ' + ', '.join(left))
        for rel in json.loads(self.call(['helm', '--kube-context', self.context, 'list', '-A', '--all', '-o', 'json'])):
            if rel['name'] in RELEASES and rel['namespace'] == RELEASES[rel['name']]:
                raise Stop('Helm release remains: ' + rel['name'])
        print('CLUSTER_UNINSTALL_COMPLETE: Platform releases, custom resources/CRDs, namespaces and owned node marks removed.', flush=True)
        try:
            self.archive_runtime()
        except (Stop, OSError, subprocess.TimeoutExpired) as error:
            self.problems.append('Runtime file cleanup incomplete: ' + str(error))
        try:
            self.save('cleanup-result.json', {'clusterUninstallComplete': True,
                'runtimeFileCleanupComplete': not bool(self.problems),
                'deleteRuntimeFiles': self.delete_files, 'remainingFileProblems': self.problems})
        except OSError as error:
            self.problems.append('Could not write cleanup-result.json: ' + str(error))
        print('Record:', self.archive)
        if self.problems:
            print('FILE_CLEANUP_INCOMPLETE: Cluster uninstall has completed; do not rerun cluster teardown solely for these files.', file=sys.stderr)
            for problem in self.problems:
                print('  ' + problem, file=sys.stderr)
            print('No sudo/chown or privileged cleanup Pod was used. Ask the file/storage owner to erase residual paths if needed.', file=sys.stderr)
            print('Archived-only leftovers do not block reinstall; any original path reported above must be resolved before reusing it.', file=sys.stderr)
            return 3
        if not self.delete_data or not self.delete_files:
            print('Selected data has been retained separately; INSTALL_SOURCE.md creates new state.')
        print('Ready to follow INSTALL_SOURCE.md. Selected Operators fully removed; unselected Operators and Kubernetes foundations preserved.')
        return 0


def read_install_paths():
    installer = Path(os.environ['PRIMUS_SAFE_BOOTSTRAP_DIR']) / 'install.sh'
    paths = Uninstall.call(['bash', str(installer), '--print-uninstall-paths']).splitlines()
    if len(paths) != 2:
        raise Stop('Could not read SHARED_ROOT and TRAINING_OPERATOR_OVERLAY from ' + str(installer))
    return paths


def main():
    parser = argparse.ArgumentParser(prog='uninstall.sh', description='Interactive SaFE stack uninstall. Training Operator/KubeRay are optional and kept by default. --dry-run is read-only.')
    parser.add_argument('--dry-run', action='store_true', help='read-only inventory; no files or cluster objects changed')
    parser.add_argument('--base', help='runtime root (defaults to SHARED_ROOT in install.sh)')
    parser.add_argument('--timeout', type=int, default=600, help='per-object deletion timeout in seconds')
    args = parser.parse_args()
    if args.timeout < 1:
        parser.error('--timeout must be positive')
    os.umask(0o077)
    for exe in ('kubectl', 'helm'):
        if not shutil.which(exe):
            raise Stop('Required command is missing: ' + exe)
    shared_root, args.training_operator_overlay = read_install_paths()
    if args.base is None:
        if not Path(shared_root).is_absolute():
            raise Stop('Set SHARED_ROOT in install.sh to the absolute runtime directory used at installation.')
        args.base = shared_root
    app = Uninstall(args)
    app.preflight()
    app.plan()
    if args.dry_run:
        print('DRY RUN: no changes performed.')
        return
    if not app.ask('是否停止平台任务，删除上述全部 SaFE CR记录/CRD并卸载列出的组件？'):
        print('Cancelled. No changes performed.')
        return
    app.delete_data = app.ask('是否删除列出的动态PVC/PV持久数据（数据库、日志、指标及工作空间PVC）？n保留卷数据')
    app.delete_files = app.ask('是否删除平台报告和node-agent运行文件？n归档保留并腾出重装路径')
    for component in ('training', 'kuberay'):
        cfg = OPTIONAL_OPERATORS[component]
        if app.ask('是否卸载 ' + cfg['label'] + ' 控制器（' + cfg['namespace'] + '/' +
                   cfg['deployment'] + '；同时删除对应全部CR实例（跨命名空间）、CRD及该专用命名空间内的资源）？'):
            app.remove_operators.add(component)
    app.prepare_operator_removals()
    app.prepare_operator_cleanup()
    return app.execute()

try:
    sys.exit(main() or 0)
except (Stop, OSError, subprocess.TimeoutExpired, KeyboardInterrupt) as exc:
    print('STOPPED:', str(exc), file=sys.stderr)
    print('No finalizers were forced off. Resolve the reported condition before continuing.', file=sys.stderr)
    sys.exit(2)

PRIMUS_UNINSTALL_PY
)" "$@"
