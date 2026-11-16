#!/usr/bin/env python3
"""Bind ready rollout containers to the binaries actually run by node probes."""
import json
import sys

def verify(proof, pods):
    if proof.get('schemaVersion') != 'primus-safe.node-agent.runtime-image-proof/v1':
        raise ValueError('unsupported runtime proof')
    references = {proof['immutableImage'], proof.get('lookupImage')}
    expected = proof['runtimeImageIDs']
    if sorted(expected) != sorted(proof['targetNodes']) or not expected:
        raise ValueError('runtime proof target set mismatch')
    seen = set()
    for pod in pods['items']:
        node = pod['spec']['nodeName']
        if node not in expected or node in seen or pod['metadata'].get('deletionTimestamp'):
            raise ValueError('unexpected, duplicate or terminating rollout Pod')
        container = next(c for c in pod['spec']['containers'] if c['name'] == 'node-agent')
        status = next(c for c in pod['status']['containerStatuses'] if c['name'] == 'node-agent')
        if container['image'] not in references:
            raise ValueError('rollout image reference differs from verified image')
        if not status.get('ready') or not status.get('state', {}).get('running'):
            raise ValueError('rollout container is not ready and running')
        if not expected[node] or status.get('imageID') != expected[node]:
            raise ValueError('running image ID differs from per-node binary version probe')
        seen.add(node)
    if seen != set(expected):
        raise ValueError('missing rollout target')
    return sorted(seen)

if __name__ == '__main__':
    try:
        nodes = verify(json.load(open(sys.argv[1])), json.load(sys.stdin))
        print('verified running image IDs against per-node binary probes: '+','.join(nodes))
    except (KeyError, ValueError, StopIteration, OSError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
