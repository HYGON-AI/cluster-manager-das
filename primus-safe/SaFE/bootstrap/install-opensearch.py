#!/usr/bin/env python3
"""Bounded bootstrap handoff and verification. Uses only online cluster APIs."""
import argparse
import copy
from datetime import datetime, timezone
import importlib.util
import json
from pathlib import Path
import re
import signal
import subprocess
import sys
import time
import uuid

SPEC = importlib.util.spec_from_file_location('manifests', Path(__file__).with_name('install-manifests.py'))
M = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(M)
CLUSTER = 'primus-robust-logs'
BOOTSTRAP = CLUSTER + '-bootstrap-0'
OPERATOR = 'opensearch-operator-controller-manager'
PAUSE = 'primus-safe.install/bootstrap-handoff'


def log(message):
    print('[OpenSearch] ' + message, flush=True)


class Installer:
    def __init__(self, args):
        self.args = args
        self.kube = ['kubectl', '--context', args.context, '--request-timeout=25s', '-n', 'primus-robust']
        self.deadline = time.monotonic() + args.timeout
        self.audit = None
        self.paused = None
        self.ids = set()
        self.last = ''

    def command(self, argv, timeout=35):
        q = subprocess.run(self.kube + argv, capture_output=True, text=True, timeout=timeout)
        if q.returncode:
            raise RuntimeError(q.stderr.strip()[:1000])
        return q.stdout

    def get(self, kind, name=None):
        return json.loads(self.command(['get', kind] + ([name] if name else []) + ['-o', 'json']))

    def save(self, name, data):
        if self.audit is None:
            self.audit = Path(self.args.audit_root) / ('opensearch-handoff-' + datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%S%fZ'))
            self.audit.mkdir(parents=True, mode=0o700)
            self.audit.chmod(0o700)
            log('Audit: ' + str(self.audit))
        (self.audit / name).write_text(json.dumps(data, indent=2) + '\n')

    def http(self, path, method='GET', body=None):
        # Credentials stay inside the Pod and are passed to curl through stdin.
        script = '''auth=$(printf "%s:%s" "$(cat /mnt/admin-credentials/username)" "$(cat /mnt/admin-credentials/password)" | base64 | tr -d '\\n')
extra=(); if [[ -n "$3" ]]; then extra=(-H 'Content-Type: application/json' --data-binary "$3"); fi
printf 'header = "Authorization: Basic %s"\\n' "$auth" | curl --noproxy '*' --fail --silent --show-error --connect-timeout 3 --max-time 15 --cacert /usr/share/opensearch/config/tls-http/ca.crt --resolve primus-robust-logs.primus-robust.svc.cluster.local:9200:127.0.0.1 --config - -X "$2" "${extra[@]}" "https://primus-robust-logs.primus-robust.svc.cluster.local:9200$1"'''
        # Avoid selecting a temporary bootstrap Pod or relying on Ready service endpoints.
        text = self.command(['exec', CLUSTER + '-nodes-0', '-c', 'opensearch', '--', '/bin/bash', '-ec', script, '--', path, method, json.dumps(body) if body is not None else ''])
        return json.loads(text) if text.strip() else {}

    def write_read_probe(self):
        # Use the actual Fluent Bit index and routing, not a separate healthy test index.
        # Never add training labels just to make capability detection appear to pass.
        index = datetime.now(timezone.utc).strftime('node-%Y.%m.%d')
        doc_id = 'primus-install-check-' + uuid.uuid4().hex
        document = {'@timestamp': datetime.now(timezone.utc).isoformat(),
                    'log': 'Primus installation write/read probe ' + doc_id,
                    'kubernetes': {'pod_name': 'primus-install-check'}}
        log('Checking real log index write/read/cleanup: ' + index)
        try:
            created = self.http('/' + index + '/_create/' + doc_id + '?refresh=wait_for&timeout=10s', 'PUT', document)
            if created.get('result') != 'created':
                raise RuntimeError('Log index probe was not created: ' + json.dumps(created))
            read = self.http('/' + index + '/_doc/' + doc_id)
            if not read.get('found') or read.get('_source') != document:
                raise RuntimeError('Log index read-back did not match the written document')
        finally:
            # Only this random, installer-owned document is removed; no index or user data is deleted.
            deleted = self.http('/' + index + '/_doc/' + doc_id + '?refresh=wait_for&timeout=10s', 'DELETE')
            if deleted.get('result') not in ('deleted', 'not_found'):
                raise RuntimeError('Probe cleanup did not succeed: ' + json.dumps(deleted))
        self.save('write-read-probe.json', {'index': index, 'id': doc_id, 'created': True, 'read_back': True, 'cleaned': True})
        log('Real log index write/read/cleanup passed')

    def snapshot(self):
        state = self.http('/_cluster/state/master_node,nodes,metadata?filter_path=cluster_uuid,master_node,nodes,metadata.cluster_coordination')
        info = self.http('/_nodes/_all?filter_path=cluster_name,nodes.*.name,nodes.*.roles')
        for node_id, node in state.get('nodes', {}).items():
            actual = info.get('nodes', {}).get(node_id, {})
            if actual.get('name') != node.get('name'):
                raise RuntimeError('Membership changed during role lookup; retrying')
            node['roles'] = actual.get('roles', [])
        health = self.http('/_cluster/health?wait_for_status=yellow&timeout=2s')
        return state, health

    def capture_bootstrap_id(self, state):
        for node_id, node in state.get('nodes', {}).items():
            if node.get('name') == BOOTSTRAP:
                self.ids.add(node_id)
        if self.ids:
            return
        # Current Pod startup logs supply the departed ID; unknown missing voters are never guessed.
        for node in state.get('nodes', {}).values():
            name = node.get('name', '')
            if not re.fullmatch(CLUSTER + r'-nodes-\d+', name):
                continue
            text = self.command(['logs', name, '-c', 'opensearch', '--tail=4000'])
            self.ids.update(re.findall(r'\{' + re.escape(BOOTSTRAP) + r'\}\{([A-Za-z0-9_-]+)\}', text))

    def pause_new_cluster(self):
        """Freeze only a fresh dedicated operator after it has created all startup resources."""
        cr = self.get('opensearchcluster', CLUSTER)
        if cr.get('status', {}).get('initialized'):
            return False
        bootstrap = self.get('pod', BOOTSTRAP)
        self.get('statefulset', CLUSTER + '-nodes')
        self.get('job', CLUSTER + '-securityconfig-update')
        if not any(x.get('uid') == cr['metadata']['uid'] for x in bootstrap['metadata'].get('ownerReferences', [])):
            raise ValueError('Bootstrap Pod is not owned by the target cluster')
        clusters = json.loads(self.command(['get', 'opensearchclusters', '-A', '-o', 'json']))['items']
        if len(clusters) != 1:
            raise ValueError('Cannot pause a shared operator; more than one OpenSearchCluster exists in the cluster')
        deployment = self.get('deployment', OPERATOR)
        annotations = deployment['metadata'].get('annotations', {})
        if PAUSE in annotations:
            raise ValueError('An earlier handoff pause exists; inspect its audit before resuming')
        replicas = deployment['spec'].get('replicas', 1)
        if replicas < 1:
            raise ValueError('Operator was already paused; refusing to take ownership')
        self.save('operator-before.json', deployment)
        marker = json.dumps({'clusterUID': cr['metadata']['uid'], 'replicas': replicas})
        updated = dict(annotations, **{PAUSE: marker})
        patch = [{'op': 'test', 'path': '/metadata/resourceVersion', 'value': deployment['metadata']['resourceVersion']},
                 {'op': 'add', 'path': '/metadata/annotations', 'value': updated},
                 {'op': 'replace', 'path': '/spec/replicas', 'value': 0}]
        self.command(['patch', 'deployment', OPERATOR, '--type=json', '-p', json.dumps(patch)])
        self.paused = marker
        log('Fresh initialization: temporarily paused operator; bootstrap stays online until voting handoff')
        # Jobs and StatefulSet Pods continue under native Kubernetes controllers.
        selector = ','.join(k + '=' + v for k, v in deployment['spec']['selector']['matchLabels'].items())
        self.command(['wait', 'pod', '-l', selector, '--for=delete', '--timeout=90s'], timeout=100)
        return True

    def restore_operator(self):
        if self.paused is None:
            return
        deployment = self.get('deployment', OPERATOR)
        if deployment['metadata'].get('annotations', {}).get(PAUSE) != self.paused:
            raise ValueError('Operator pause ownership changed; manual review required')
        replicas = json.loads(self.paused)['replicas']
        patch = [{'op': 'test', 'path': '/metadata/resourceVersion', 'value': deployment['metadata']['resourceVersion']},
                 {'op': 'test', 'path': '/spec/replicas', 'value': 0},
                 {'op': 'replace', 'path': '/spec/replicas', 'value': replicas},
                 {'op': 'remove', 'path': '/metadata/annotations/' + PAUSE.replace('~', '~0').replace('/', '~1')}]
        self.command(['patch', 'deployment', OPERATOR, '--type=json', '-p', json.dumps(patch)])
        self.paused = None
        log('Restored operator replicas=' + str(replicas))

    def expected_nodes(self, state):
        expected = {CLUSTER + '-nodes-' + str(i) for i in range(self.args.replicas)}
        actual = {n['name'] for n in state.get('nodes', {}).values() if {'master', 'cluster_manager'} & set(n.get('roles', [])) and n.get('name') != BOOTSTRAP}
        return expected == actual

    def reconcile(self, state, health):
        if not state.get('master_node') or not health.get('discovered_cluster_manager', health.get('discovered_master', False)) or not self.expected_nodes(state):
            return False
        coordination = state.get('metadata', {}).get('cluster_coordination', {})
        committed = coordination.get('last_committed_config', [])
        accepted = coordination.get('last_accepted_config', [])
        if not committed or set(committed) != set(accepted):
            return False
        self.capture_bootstrap_id(state)
        exclusions = coordination.get('voting_config_exclusions', [])
        if any(x.get('node_id') not in self.ids for x in exclusions):
            raise ValueError('Unrelated voting exclusions exist; preserving administrator settings')
        bad = {x for x in committed if x not in state['nodes'] or state['nodes'][x]['name'] == BOOTSTRAP}
        unknown = bad - self.ids
        if unknown:
            raise ValueError('Unknown departed voting members; refusing automatic exclusion: ' + ','.join(sorted(unknown)))
        if bad:
            self.save('state-before.json', state)
            self.save('health-before.json', health)
            self.save('bootstrap-identities.json', sorted(self.ids))
            log('Online voting exclusion for identified bootstrap IDs: ' + ','.join(sorted(bad)))
            self.http('/_cluster/voting_config_exclusions?node_ids=' + ','.join(sorted(bad)) + '&timeout=10s', 'POST')
            return False
        if not M.valid_voting_state(state, self.args.replicas):
            return False
        # Once votes are handed off, allow the operator to retire its temporary Pod.
        self.restore_operator()
        if BOOTSTRAP in {n['name'] for n in state['nodes'].values()}:
            return False
        if exclusions:
            # DELETE clears all entries: above checks ensure they are all our bootstrap entries.
            self.http('/_cluster/voting_config_exclusions?wait_for_removal=true', 'DELETE')
            return False
        if health.get('status') not in ('green', 'yellow') or health.get('timed_out'):
            return False
        self.write_read_probe()
        self.save('state-after.json', state)
        self.save('health-after.json', health)
        log('Verified: nodes=' + str(health.get('number_of_nodes')) + ' status=' + health['status'] + ' voters=' + str(len(committed)))
        return True

    def run(self):
        guard_pending = self.args.mode == 'guard'
        try:
            while time.monotonic() < self.deadline:
                try:
                    if guard_pending:
                        self.pause_new_cluster()
                        guard_pending = False
                    state, health = self.snapshot()
                    summary = json.dumps({'status': health.get('status'), 'nodes': health.get('number_of_nodes'), 'master': state.get('master_node'), 'voters': state.get('metadata', {}).get('cluster_coordination', {}).get('last_committed_config')})
                    if summary != self.last:
                        log('Waiting: ' + summary)
                        self.last = summary
                    if self.reconcile(state, health):
                        return
                except (RuntimeError, subprocess.TimeoutExpired) as exc:
                    message = str(exc)
                    if message != self.last:
                        log('Waiting: ' + message[:700])
                        self.last = message
                time.sleep(1 if guard_pending else 5)
            raise TimeoutError('Timed out waiting for OpenSearch handoff: ' + self.last + '. No offline election recovery or data deletion was attempted.')
        finally:
            self.restore_operator()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('mode', choices=['guard', 'verify'])
    parser.add_argument('--context', required=True)
    parser.add_argument('--replicas', type=int, required=True)
    parser.add_argument('--audit-root', required=True)
    parser.add_argument('--timeout', type=int, default=900)
    args = parser.parse_args()
    if args.replicas < 1 or args.timeout < 1:
        parser.error('replicas and timeout must be positive')
    def interrupted(signum, frame):
        raise KeyboardInterrupt('Interrupted')
    signal.signal(signal.SIGTERM, interrupted)
    Installer(args).run()


if __name__ == '__main__':
    try:
        main()
    except (Exception, KeyboardInterrupt) as exc:
        print('[OpenSearch] STOPPED: ' + str(exc), file=sys.stderr)
        raise SystemExit(1)
