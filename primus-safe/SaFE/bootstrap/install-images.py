#!/usr/bin/env python3
"""Inspect save/OCI archives without extracting layers; load only missing identities."""
import base64
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tarfile


def inventory(paths):
    result, known = [], {}
    for path in paths:
        entries = []
        with tarfile.open(path, 'r:*') as archive:
            def read(name):
                member = archive.getmember(name)
                if not member.isfile() or member.size > 16 * 1024 * 1024:
                    raise ValueError(f'{path}: invalid/oversized image metadata {name}')
                return archive.extractfile(member).read()
            names = set(archive.getnames())
            if 'manifest.json' in names:
                for item in json.loads(read('manifest.json')):
                    digest = 'sha256:' + hashlib.sha256(read(item['Config'])).hexdigest()
                    for ref in item.get('RepoTags') or []:
                        entries.append({'ref': ref, 'id': digest})
            elif 'index.json' in names and 'oci-layout' in names:
                def visit(descriptor, inherited=None):
                    digest = descriptor['digest']
                    algorithm, value = digest.split(':', 1)
                    if algorithm != 'sha256' or len(value) != 64:
                        raise ValueError('Only sha256 OCI image descriptors are supported')
                    data = read('blobs/sha256/' + value)
                    if hashlib.sha256(data).hexdigest() != value:
                        raise ValueError('OCI descriptor checksum mismatch')
                    obj = json.loads(data)
                    annotations = descriptor.get('annotations', {})
                    ref = annotations.get('io.containerd.image.name') or annotations.get('org.opencontainers.image.ref.name') or inherited
                    if 'manifests' in obj:
                        if len(obj['manifests']) != 1:
                            raise ValueError('Multi-platform OCI archives need a single-platform export for this installer')
                        visit(obj['manifests'][0], ref)
                    elif obj.get('config') and ref:
                        # A bare OCI ref.name can be only a tag and cannot be inspected unambiguously.
                        if ':' not in ref and '@' not in ref:
                            raise ValueError('OCI archive needs full image-name annotations; export with docker save/ctr images export')
                        entries.append({'ref': ref, 'id': obj['config']['digest']})
                for descriptor in json.loads(read('index.json'))['manifests']:
                    visit(descriptor)
            else:
                raise ValueError(f'{path}: not a Docker save or supported OCI image archive')
        if not entries:
            raise ValueError(f'{path}: no named images; use a tagged Docker save/OCI export')
        for entry in entries:
            ref, digest = entry['ref'], entry['id']
            if ref in known and known[ref] != digest:
                raise ValueError(f'Conflicting archive contents for {ref}; remove the obsolete archive from the selected directory')
            known[ref] = digest
        stat = Path(path).stat()
        result.append({'path': str(path), 'size': stat.st_size, 'mtime_ns': stat.st_mtime_ns, 'images': entries})
    return result


def canonical(ref):
    first = ref.split('/')[0]
    if '/' not in ref:
        return 'docker.io/library/' + ref
    if '.' not in first and ':' not in first and first != 'localhost':
        return 'docker.io/' + ref
    return ref.replace('index.docker.io/', 'docker.io/', 1)


def cached_id(runtime, endpoint, docker, crictl, ref):
    command = [docker, 'image', 'inspect', '--format', '{{.Id}}', ref] if runtime == 'docker' else [crictl, '--runtime-endpoint', endpoint, 'inspecti', ref]
    q = subprocess.run(command, capture_output=True, text=True, timeout=30)
    if q.returncode:
        return None
    if runtime == 'docker':
        return q.stdout.strip()
    return json.loads(q.stdout).get('status', {}).get('id')


def process(plan, required, runtime, endpoint, docker, ctr, crictl, load=False):
    available = {canonical(x['ref']) for a in plan for x in a['images']}
    identities = {}
    def inspect(ref):
        if ref not in identities:
            identities[ref] = cached_id(runtime, endpoint, docker, crictl, ref)
        return identities[ref]
    # Check every explicit/rendered requirement before any import, including images not in archives.
    missing = [ref for ref in required if not inspect(ref) and canonical(ref) not in available]
    if missing:
        raise ValueError('Required images absent from both node cache and selected archives: ' + ', '.join(missing))
    for archive in plan:
        stat = Path(archive['path']).stat()
        if stat.st_size != archive['size'] or stat.st_mtime_ns != archive['mtime_ns']:
            raise ValueError('Archive changed/not identically shared: ' + archive['path'])
        needs = [x['ref'] for x in archive['images'] if inspect(x['ref']) != x['id']]
        print(('LOAD' if needs else 'SKIP') + ' ' + archive['path'] + (' missing/different=' + ','.join(needs) if needs else ' (all image IDs match)'), flush=True)
        if load and needs:
            if runtime == 'docker':
                subprocess.run([docker, 'load', '-i', archive['path']], check=True, timeout=1800)
            else:
                # ctr imports compressed and uncompressed tar archives directly.
                subprocess.run([ctr, '--address', endpoint.removeprefix('unix://'), '--namespace', 'k8s.io', 'images', 'import', archive['path']], check=True, timeout=1800)
            identities.clear()
            for entry in archive['images']:
                if inspect(entry['ref']) != entry['id']:
                    raise ValueError('Imported image identity did not match archive: ' + entry['ref'])
    if load:
        identities.clear()
        missing = [ref for ref in required if not inspect(ref)]
        if missing:
            raise ValueError('Images still missing after import: ' + ', '.join(missing))


def main():
    if sys.argv[1] == 'inventory':
        print(base64.b64encode(json.dumps(inventory(sys.argv[2:])).encode()).decode())
    else:
        mode, encoded, runtime, endpoint, docker, ctr, crictl, *required = sys.argv[1:]
        process(json.loads(base64.b64decode(encoded)), required, runtime, endpoint, docker, ctr, crictl, mode == 'load')


if __name__ == '__main__':
    try:
        main()
    except Exception as exc:
        print('Image check failed: ' + str(exc), file=sys.stderr)
        raise SystemExit(1)
