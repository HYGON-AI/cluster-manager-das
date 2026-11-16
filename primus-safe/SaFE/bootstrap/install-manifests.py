#!/usr/bin/env python3
"""Source-owned Helm post-renderer and image inventory; never calls Kubernetes."""
import os
import json
import sys
import yaml

def constrain(spec, key, value):
    selected = spec.setdefault('nodeSelector', {})
    if key in selected and selected[key] != value:
        raise ValueError('Conflicting installation nodeSelector: ' + key)
    selected[key] = value

def affinity(spec, key, value):
    required = spec.setdefault('affinity', {}).setdefault('nodeAffinity', {}).setdefault('requiredDuringSchedulingIgnoredDuringExecution', {})
    terms = required.setdefault('nodeSelectorTerms', [{}])
    if not terms:
        raise ValueError('Empty required node affinity would select no nodes')
    for term in terms:
        expression = {'key': key, 'operator': 'In', 'values': [value]}
        if expression not in term.setdefault('matchExpressions', []):
            term['matchExpressions'].append(expression)

def transform(doc, key, value):
    kind = doc.get('kind')
    supported = {'Pod', 'Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'ReplicaSet', 'CronJob', 'Grafana', 'OpenSearchCluster', 'VMCluster', 'VMAgent', 'VMSingle', 'VMAlert', 'VMAlertmanager', 'FluentBit', 'PostgresCluster'}
    if kind not in supported:
        return doc
    spec = doc.setdefault('spec', {})
    if kind == 'Pod':
        constrain(spec, key, value)
    elif kind in ('Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'ReplicaSet'):
        constrain(spec['template']['spec'], key, value)
    elif kind == 'CronJob':
        constrain(spec['jobTemplate']['spec']['template']['spec'], key, value)
    elif kind == 'Grafana':
        constrain(spec.setdefault('deployment', {}).setdefault('spec', {}).setdefault('template', {}).setdefault('spec', {}), key, value)
    elif kind == 'OpenSearchCluster':
        for pool in spec.get('nodePools', []):
            constrain(pool, key, value)
        constrain(spec.setdefault('bootstrap', {}), key, value)
        if spec.get('dashboards', {}).get('enable'):
            constrain(spec['dashboards'], key, value)
    elif kind == 'VMCluster':
        for component in ('vmstorage', 'vmselect', 'vminsert'):
            if component in spec:
                constrain(spec[component], key, value)
    elif kind in ('VMAgent', 'VMSingle', 'VMAlert', 'VMAlertmanager', 'FluentBit'):
        constrain(spec, key, value)
    elif kind == 'PostgresCluster':
        for instance in spec.get('instances', []):
            affinity(instance, key, value)
        pgbackrest = spec.get('backups', {}).get('pgbackrest')
        if pgbackrest is not None:
            # PGO can create a dedicated repository Pod even when repoHost
            # is omitted. Constrain that default Pod as well.
            repo_host = pgbackrest.setdefault('repoHost', {})
            affinity(repo_host, key, value)
            affinity(pgbackrest.setdefault('jobs', {}), key, value)
    # Cached images must remain usable without registry access.
    def pull_policy(obj):
        if isinstance(obj, dict):
            for field in ('containers', 'initContainers'):
                for container in obj.get(field, []):
                    if container.get('image'):
                        container['imagePullPolicy'] = 'IfNotPresent'
            for child in obj.values():
                pull_policy(child)
        elif isinstance(obj, list):
            for child in obj:
                pull_policy(child)
    pull_policy(spec)
    if kind == 'OpenSearchCluster':
        spec.setdefault('general', {})['imagePullPolicy'] = 'IfNotPresent'
        if spec.get('dashboards', {}).get('enable'):
            spec['dashboards']['imagePullPolicy'] = 'IfNotPresent'
    return doc

def images(obj):
    found = set()
    def visit(item):
        if isinstance(item, dict):
            for key, val in item.items():
                if key == 'image' and isinstance(val, str) and val:
                    found.add(val)
                elif key == 'image' and isinstance(val, dict) and val.get('repository') and val.get('tag'):
                    found.add(val['repository'] + ':' + str(val['tag']))
                if key == 'name' and isinstance(val, str) and val == 'RELATED_IMAGE_GRAFANA' and item.get('value'):
                    found.add(item['value'])
                visit(val)
        elif isinstance(item, list):
            for val in item:
                visit(val)
    visit(obj)
    kind, spec = obj.get('kind'), obj.get('spec', {})
    if kind == 'OpenSearchCluster':
        general = spec['general']
        found.add(general.get('image') or 'docker.io/opensearchproject/opensearch:' + str(general['version']))
        if spec.get('dashboards', {}).get('enable'):
            dash = spec['dashboards']
            found.add(dash.get('image') or 'docker.io/opensearchproject/opensearch-dashboards:' + str(dash['version']))
    if kind == 'Grafana' and spec.get('version'):
        found.add('docker.io/grafana/grafana:' + str(spec['version']))
    if kind == 'PostgresCluster':
        related = json.loads(os.environ.get('INSTALL_PGO_IMAGES', '{}'))
        needed = []
        if not spec.get('image'):
            suffix = 'postgres_' + str(spec['postgresVersion'])
            if spec.get('postGISVersion'):
                suffix += '_gis_' + str(spec['postGISVersion'])
            needed.append(suffix)
        if spec.get('backups', {}).get('pgbackrest') and not spec['backups']['pgbackrest'].get('image'):
            needed.append('pgbackrest')
        if 'pgmonitor' in spec.get('monitoring', {}):
            needed.append('pgexporter')
        if 'pgBouncer' in spec.get('proxy', {}):
            needed.append('pgbouncer')
        for name in needed:
            if name not in related:
                raise ValueError('PGO related image is not configured: ' + name)
            found.add(related[name]['image'])
    return found

def node_profile(document, require_hcu):
    """Read all selected Nodes from one API response and validate the shared NodeFlavor."""
    items = document.get('items', [document])
    nodes, profile = {}, None
    for node in items:
        name = node['metadata']['name']
        spec, status = node.get('spec', {}), node.get('status', {})
        if spec.get('unschedulable') or not any(
            c.get('type') == 'Ready' and c.get('status') == 'True' for c in status.get('conditions', [])
        ):
            raise ValueError(f'{name}: node must be Ready and schedulable')
        ip = next((a['address'] for a in status.get('addresses', []) if a.get('type') == 'InternalIP'), '')
        runtime = status.get('nodeInfo', {}).get('containerRuntimeVersion', '')
        if not ip or not runtime:
            raise ValueError(f'{name}: missing InternalIP or container runtime')
        capacity = status.get('capacity', {})
        current = {'cpu': capacity.get('cpu'), 'memory': capacity.get('memory'),
                   'hcu': capacity.get('hygon.com/hcu'),
                   'ephemeral': status.get('allocatable', {}).get('ephemeral-storage')}
        fields = ('cpu', 'memory', 'hcu', 'ephemeral') if require_hcu else ('cpu', 'memory', 'ephemeral')
        if any(not current[field] or current[field] == '0' for field in fields):
            raise ValueError(f'{name}: missing CPU/memory/storage or required HCU capacity; check the device plugin')
        if profile is None:
            profile = current
        elif any(current[field] != profile[field] for field in ('cpu', 'memory') + (('hcu',) if require_hcu else ())):
            raise ValueError(f'{name}: selected nodes have different CPU, memory or HCU capacity; use one NodeFlavor per hardware profile')
        nodes[name] = {'ip': ip, 'runtime': runtime}
    if not nodes:
        raise ValueError('No installation nodes returned by Kubernetes')
    return {'nodes': nodes, 'profile': profile}


def opensearch_job_probe():
    # Only sent via server dry-run. The owner kind and name exercise the
    # same admission match as the Job generated by the Operator.
    return {
        'apiVersion': 'batch/v1', 'kind': 'Job',
        'metadata': {'name': 'primus-robust-logs-securityconfig-update', 'namespace': 'primus-robust',
                     'ownerReferences': [{'apiVersion': 'opensearch.opster.io/v1', 'kind': 'OpenSearchCluster',
                                          'name': 'primus-robust-logs', 'uid': '00000000-0000-0000-0000-000000000000',
                                          'controller': True}]},
        'spec': {'template': {'spec': {'restartPolicy': 'Never', 'containers': [{'name': 'probe', 'image': 'busybox:latest'}]}}}
    }


def read_node_file(path):
    # Kubernetes Node names, one per line; not an MPI slots/address inventory.
    import re
    from pathlib import Path
    nodes, seen = [], {}
    for number, raw in enumerate(Path(path).read_text(encoding='utf-8-sig').splitlines(), 1):
        name = raw.split('#', 1)[0].strip()
        if not name:
            continue
        if len(name) > 253 or not re.fullmatch(r'[a-z0-9](?:[-a-z0-9]*[a-z0-9])?(?:\.[a-z0-9](?:[-a-z0-9]*[a-z0-9])?)*', name):
            raise ValueError(f'{path}:{number}: expected one Kubernetes Node name (no slots/options): {name!r}')
        if name in seen:
            raise ValueError(f'{path}:{number}: duplicate Node {name}; first listed on line {seen[name]}')
        seen[name] = number
        nodes.append(name)
    if not nodes:
        raise ValueError(f'{path}: no Kubernetes Nodes listed')
    return nodes

def valid_voting_state(state, replicas):
    # Physical cluster-manager Pods and the voting configuration can differ.
    # In particular, an even-sized pool may use an odd-sized voting set.
    coordination = state.get('metadata', {}).get('cluster_coordination', {})
    committed = coordination.get('last_committed_config', [])
    accepted = coordination.get('last_accepted_config', [])
    nodes = state.get('nodes', {})
    master = state.get('master_node')
    # This also applies to two nodes: OpenSearch may retain one formal voter.
    # The caller separately requires every configured formal node to be present.
    minimum_voters = replicas - (1 if replicas % 2 == 0 else 0)
    if not (replicas > 0 and minimum_voters <= len(committed) <= replicas):
        return False
    if len(set(committed)) != len(committed) or len(accepted) != len(committed) or set(committed) != set(accepted) or master not in committed:
        return False
    return all(node_id in nodes and nodes[node_id].get('name') and
               'bootstrap' not in nodes[node_id]['name'] and
               bool({'master', 'cluster_manager'} & set(nodes[node_id].get('roles', [])))
               for node_id in committed)

def yaml_value(path, dotted_key):
    from pathlib import Path
    obj = yaml.safe_load(Path(path).read_text())
    for part in dotted_key.split('.'):
        if not isinstance(obj, dict) or part not in obj:
            raise ValueError(f'{path}: missing required source value {dotted_key}')
        obj = obj[part]
    if obj is None or obj == '':
        raise ValueError(f'{path}: empty required source value {dotted_key}')
    return json.dumps(obj) if isinstance(obj, (dict, list)) else str(obj)

def opensearch_settings(docs, replicas):
    clusters = [doc for doc in docs if doc.get('kind') == 'OpenSearchCluster']
    if len(clusters) != 1:
        raise ValueError('Expected one enabled OpenSearchCluster in the rendered Robust Chart')
    spec = clusters[0].get('spec', {})
    general = spec.get('general', {})
    image = general.get('image')
    if not image:
        if not general.get('version'):
            raise ValueError('Rendered OpenSearchCluster.spec.general.version/image is missing')
        image = 'docker.io/opensearchproject/opensearch:' + str(general['version'])
    pools = spec.get('nodePools', [])
    if len(pools) != 1 or pools[0].get('component') != 'nodes':
        raise ValueError('This installer expects one rendered OpenSearch node pool named nodes')
    pool = pools[0]
    roles = set(pool.get('roles') or [])
    if not {'data', 'ingest'} <= roles or not {'master', 'cluster_manager'} & roles:
        raise ValueError('The OpenSearch nodes pool needs data, ingest and cluster_manager/master roles')
    if replicas < 1:
        raise ValueError('OpenSearch replicas must be positive')
    # Reverse only the fields consumed by this source Chart, retaining the
    # effective child defaults/root overrides before replacing the Helm array.
    values = {'name': pool['component'], 'replicas': replicas}
    for field in ('roles', 'diskSize', 'jvm', 'resources'):
        if not pool.get(field):
            raise ValueError('Rendered OpenSearch nodes pool is missing ' + field)
        values[field] = pool[field]
    return {'image': image, 'pools': [values]}

def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else 'render'
    if mode == 'node-profile':
        print(json.dumps(node_profile(json.load(sys.stdin), sys.argv[2] == 'true')))
        return
    if mode == 'opensearch-job-probe':
        print(json.dumps(opensearch_job_probe()))
        return
    if mode == 'yaml-value':
        print(yaml_value(sys.argv[2], sys.argv[3]))
        return
    if mode == 'nodes-file':
        print('\n'.join(read_node_file(sys.argv[2])))
        return
    if mode == 'voting':
        if not valid_voting_state(json.load(sys.stdin), int(sys.argv[2])):
            raise SystemExit(1)
        return
    docs = [doc for doc in yaml.load_all(sys.stdin, Loader=getattr(yaml, 'CSafeLoader', yaml.SafeLoader)) if doc]
    if mode == 'opensearch-settings':
        print(json.dumps(opensearch_settings(docs, int(sys.argv[2]))))
        return
    if mode == 'images':
        print('\n'.join(sorted(set().union(*(images(doc) for doc in docs)))))
        return
    key, value = os.environ['INSTALL_SELECTOR'].split('=', 1)
    docs = [transform(doc, key, value) for doc in docs]
    # Legacy source templates may still use the Chart's default report path.
    old, new = os.environ.get('INSTALL_OLD_RESULTS', ''), os.environ.get('INSTALL_RESULTS', '')
    def paths(obj):
        if isinstance(obj, str) and old and new and old != new:
            return obj.replace(old, new)
        if isinstance(obj, dict):
            return {k: paths(v) for k, v in obj.items()}
        if isinstance(obj, list):
            return [paths(v) for v in obj]
        return obj
    yaml.safe_dump_all([paths(doc) for doc in docs], sys.stdout, sort_keys=False)

if __name__ == '__main__':
    main()
