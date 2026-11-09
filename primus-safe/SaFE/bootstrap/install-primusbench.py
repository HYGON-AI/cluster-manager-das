#!/usr/bin/env python3
"""Validate the independent shared source roots and return the exact catalog SHA256."""
import hashlib
import json
from pathlib import Path
import sys


def validate(megatron, cookbook, benchmark, catalog_file, catalog_only=False):
    roots = [Path(value) for value in (megatron, cookbook, benchmark, catalog_file)]
    for value in roots:
        if not value.is_absolute() or '..' in value.parts or str(value) == '/':
            raise ValueError(f'Expected a clean absolute path: {value}')
    megatron, cookbook, benchmark, catalog_file = roots
    required = [megatron / 'pretrain_gpt.py', megatron / 'requirements/env.sh',
                cookbook / 'README.md', benchmark / 'hcu/thresholds.json', catalog_file]
    for filename in required:
        if not filename.is_file():
            raise ValueError(f'Required source file is missing: {filename}; initialize the pinned dependencies with git -C {megatron} submodule update --init --recursive')
    if not catalog_only:
        if not (megatron / '3rdparty/Megatron-LM/megatron/core/datasets/Makefile').is_file():
            raise ValueError(f'Missing Megatron-LM dependency; run git -C {megatron} submodule update --init --recursive')
        for module in ['Megatron-Bridge', 'Megatron-Energon']:
            if not (megatron / '3rdparty' / module / 'src').is_dir():
                raise ValueError(f'Missing {module} dependency; run git -C {megatron} submodule update --init --recursive')
    if not (cookbook / 'docs/model-framework/megatron/BW1000').is_dir():
        raise ValueError(f'Training cookbook is incomplete: {cookbook}')
    data = catalog_file.read_bytes()
    if len(data) > 1024 * 1024:
        raise ValueError('Model catalog exceeds the apiserver 1 MiB limit')
    catalog = json.loads(data)
    if catalog.get('schemaVersion') != 'primusbench.model-catalog/v1' or not catalog.get('cases'):
        raise ValueError('Invalid or empty model catalog')
    examples = (benchmark / 'examples').resolve()
    revision = hashlib.sha256()
    for script in sorted(examples.glob('**/train_*.sh')):
        revision.update(('examples/' + script.relative_to(examples).as_posix()).encode())
        revision.update(script.read_bytes())
    if catalog.get('sourceRevision') != revision.hexdigest():
        raise ValueError('Catalog does not match examples; regenerate metadata with tools/generate_metadata.py')
    seen = set()
    for case in catalog['cases']:
        if case['id'] in seen:
            raise ValueError(f'Duplicate model case: {case["id"]}')
        seen.add(case['id'])
        script = (examples / case['script']).resolve()
        if examples not in script.parents or not script.is_file():
            raise ValueError(f'Model script missing or outside examples: {case["script"]}')
        for reference in case.get('references', []):
            relative = Path(reference['source'])
            if relative.is_absolute() or not relative.parts or relative.parts[0] != cookbook.name:
                raise ValueError(f'Catalog reference does not match configured cookbook: {relative}')
            target = cookbook.joinpath(*relative.parts[1:]).resolve()
            if cookbook.resolve() not in target.parents or not target.is_file():
                raise ValueError(f'Catalog reference is missing or outside cookbook: {relative}')
    # init-containers read the shared generated catalog at this stable location.
    if (benchmark / 'generated/model_cases.json').read_bytes() != data:
        raise ValueError('Selected catalog must match PRIMUSBENCH_SRC/generated/model_cases.json used by model jobs')
    return hashlib.sha256(data).hexdigest()


if __name__ == '__main__':
    try:
        print(validate(*sys.argv[1:]))
    except Exception as exc:
        print(f'PrimusBench path check failed: {exc}', file=sys.stderr)
        raise SystemExit(1)
