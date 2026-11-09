#!/usr/bin/env python3
"""Upgrade only PrimusBench configuration and its Job Manager, preserving site values."""
import argparse
import copy
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from datetime import datetime
import yaml


def run(args, env=None):
    p = subprocess.run(args, text=True, capture_output=True, env=env)
    if p.returncode:
        raise RuntimeError(f'{args[0]} {args[1]} failed: {p.stderr.strip()}')
    return p.stdout


def resources(text):
    result = {}
    for item in yaml.safe_load_all(text):
        if not item or item.get('metadata', {}).get('annotations', {}).get('helm.sh/hook'):
            continue
        key = (item.get('kind'), item.get('metadata', {}).get('namespace', 'primus-safe'), item['metadata']['name'])
        result[key] = item
    return result


def main():
    p = argparse.ArgumentParser()
    for name in ['src', 'megatron', 'cookbook', 'benchmark', 'catalog', 'image', 'shared-root']:
        p.add_argument('--'+name, required=True)
    p.add_argument('--resource-manager-image', default='')
    p.add_argument('--model-image', default='')
    p.add_argument('--dry-run', action='store_true')
    args = p.parse_args()
    source = Path(args.src)
    spec = importlib.util.spec_from_file_location('catalog_check', source/'SaFE/bootstrap/install-primusbench.py')
    checker = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(checker)
    digest = checker.validate(args.megatron, args.cookbook, args.benchmark, args.catalog, catalog_only=True)
    catalog = Path(args.catalog).read_text()
    context = run(['kubectl', 'config', 'current-context']).strip()
    helm = ['helm', '--kube-context', context]
    kubectl = ['kubectl', '--context', context]
    releases = json.loads(run(helm+['list','-n','primus-safe','--all','-o','json']))
    release = next(x for x in releases if x['name']=='primus-safe')
    if release['status'] != 'deployed':
        raise ValueError('Resolve the existing Helm operation before upgrading: '+release['status'])
    values = json.loads(run(helm+['get','values','primus-safe','-n','primus-safe','--all','-o','json']))
    old_values = copy.deepcopy(values)
    old_manifest = run(helm+['get','manifest','primus-safe','-n','primus-safe'])
    values.setdefault('primusbench', {}).update({
        'modelCode': {'hostPath': args.megatron}, 'source': {'hostPath': args.benchmark},
        'cookbook': {'hostPath': args.cookbook}, 'catalogJSON': catalog, 'catalogSha256': digest,
    })
    values.setdefault('job_manager', {})['image'] = args.image
    if args.resource_manager_image:
        values.setdefault('resource_manager', {})['image'] = args.resource_manager_image
    if args.model_image:
        values['primusbench']['modelImage'] = args.model_image
    env = dict(os.environ)
    selector = values.get('global', {}).get('installation_selector')
    if not selector:
        dep = json.loads(run(kubectl+['-n','primus-safe','get','deployment','primus-safe-apiserver','-o','json']))
        labels = dep['spec']['template']['spec'].get('nodeSelector', {})
        pairs = [(k,v) for k,v in labels.items() if k.startswith('primus-safe.install.')]
        if len(pairs) != 1:
            raise ValueError('Cannot unambiguously preserve the installation node selector')
        selector = '='.join(pairs[0])
    env['INSTALL_SELECTOR'] = selector
    env['INSTALL_RESULTS'] = values['primusbench']['results']['hostPath']
    env['INSTALL_OLD_RESULTS'] = env['INSTALL_RESULTS']
    renderer = str(source/'SaFE/bootstrap/install-manifests.py')
    chart = str(source/'SaFE/charts/primus-safe')
    with tempfile.TemporaryDirectory(prefix='primusbench-upgrade-') as temp:
        overrides = Path(temp)/'values.json'
        overrides.write_text(json.dumps(values))
        raw_rendered = run(helm+['template','primus-safe',chart,'-n','primus-safe','--is-upgrade','-f',str(overrides)], env)
        old, raw = resources(old_manifest), resources(raw_rendered)
        if set(old) != set(raw):
            raise ValueError('Chart resource inventory changed; inspect before upgrading')
        new = copy.deepcopy(old)
        cm_key = ('ConfigMap','primus-safe','primus-safe-primusbench-catalog')
        new[cm_key]['data']['catalog.json'] = catalog
        changes = {
            'primus-safe-apiserver': {'PRIMUSBENCH_MODEL_CATALOG_SHA256': digest},
            'primus-safe-job-manager': {'PRIMUSBENCH_MODEL_CODE_HOST_PATH': args.megatron,
                'PRIMUSBENCH_SOURCE_HOST_PATH': args.benchmark,
                'PRIMUSBENCH_COOKBOOK_HOST_PATH': args.cookbook},
        }
        if args.model_image:
            changes['primus-safe-resource-manager'] = {'PRIMUSBENCH_DEFAULT_MODEL_IMAGE': args.model_image}
        for name, updates in changes.items():
            key = ('Deployment','primus-safe',name)
            container = new[key]['spec']['template']['spec']['containers'][0]
            envs = container.setdefault('env', [])
            for env_name, value in updates.items():
                existing = next((e for e in envs if e['name']==env_name), None)
                if existing is not None:
                    existing.clear(); existing.update({'name':env_name,'value':value})
                else:
                    envs.append({'name':env_name,'value':value})
            if name == 'primus-safe-job-manager':
                container['image'] = args.image
            elif name == 'primus-safe-resource-manager' and args.resource_manager_image:
                container['image'] = args.resource_manager_image
        rendered = yaml.safe_dump_all(list(new.values()), sort_keys=False)
        # Helm still stores the current Chart and updated values. The scoped
        # post-renderer pins all unrelated managed objects to the last release,
        # preserving lookup-generated credentials and certificate bundles.
        plan_file = Path(temp)/'planned-manifest.yaml'
        plan_file.write_text(rendered)
        env['PRIMUSBENCH_RELEASE_PLAN'] = str(plan_file)
        scoped_renderer = Path(temp)/'post-renderer.py'
        scoped_renderer.write_text('''#!/usr/bin/env python3
import os,sys,yaml
from pathlib import Path
def key(x): return (x.get('kind'),x.get('metadata',{}).get('namespace','primus-safe'),x['metadata']['name'])
fresh=[x for x in yaml.safe_load_all(sys.stdin.read()) if x]
planned=list(yaml.safe_load_all(Path(os.environ['PRIMUSBENCH_RELEASE_PLAN']).read_text()))
hooks=[x for x in fresh if x.get('metadata',{}).get('annotations',{}).get('helm.sh/hook')]
managed=[x for x in fresh if x not in hooks]
if {key(x) for x in managed}!={key(x) for x in planned}: raise SystemExit('Resource inventory changed after preview')
sys.stdout.write(yaml.safe_dump_all(planned+hooks,sort_keys=False))
''')
        scoped_renderer.chmod(0o700)
        renderer = str(scoped_renderer)
        changed = sorted(k for k in set(old)|set(new) if old.get(k)!=new.get(k))
        allowed = {('Deployment','primus-safe','primus-safe-apiserver'),('Deployment','primus-safe','primus-safe-job-manager'),('ConfigMap','primus-safe','primus-safe-primusbench-catalog'),('Deployment','primus-safe','primus-safe-resource-manager')}
        print('Proposed changed resources:',json.dumps(changed),flush=True)
        unexpected = [k for k in changed if k not in allowed]
        if unexpected:
            print('Unrelated resource identities:',json.dumps(unexpected))
            raise ValueError('Unrelated manifest changes detected; inspect before upgrading')
        cm = new[('ConfigMap','primus-safe','primus-safe-primusbench-catalog')]['data']['catalog.json'].encode()
        assert hashlib.sha256(cm).hexdigest() == digest
        ap = new[('Deployment','primus-safe','primus-safe-apiserver')]
        assert next(e['value'] for e in ap['spec']['template']['spec']['containers'][0]['env'] if e['name']=='PRIMUSBENCH_MODEL_CATALOG_SHA256') == digest
        if args.dry_run:
            print('DRY RUN PASSED; catalogSHA256='+digest)
            return
        if not changed:
            print('PrimusBench configuration already matches; no Helm upgrade required.')
            return
        # Check each currently schedulable installation node. Nodes under disk
        # pressure cannot host this rollout and must recover before training.
        nodes = json.loads(run(kubectl+['get','nodes','-l',selector,'-o','json']))['items']
        if not nodes:
            raise ValueError('Installation selector matches no Nodes')
        eligible = []
        for node in nodes:
            cond = {x['type']:x['status'] for x in node['status']['conditions']}
            if cond.get('Ready')=='True' and cond.get('DiskPressure')=='False' and not node['spec'].get('unschedulable',False):
                eligible.append(node)
            else:
                print('Node currently ineligible for rollout:',node['metadata']['name'],cond.get('DiskPressure'),flush=True)
        if not eligible:
            raise ValueError('No healthy installation node can run the rollout')
        for node in eligible:
            host = next(x['address'] for x in node['status']['addresses'] if x['type']=='InternalIP')
            import shlex
            for image in [args.image, args.resource_manager_image, args.model_image]:
                if image:
                    run(['ssh','-o','BatchMode=yes',host,shlex.join(['docker','image','inspect',image])])
        backup = Path(args.shared_root)/('primusbench-live-upgrade-'+datetime.now().strftime('%Y%m%d-%H%M%S'))
        backup.mkdir(mode=0o700)
        (backup/'before-values.json').write_text(json.dumps(old_values,ensure_ascii=False,indent=2))
        (backup/'before-manifest.yaml').write_text(old_manifest)
        (backup/'upgrade-values.json').write_text(json.dumps(values,ensure_ascii=False,indent=2))
        (backup/'planned-manifest.yaml').write_text(rendered)
        print('Backup:',str(backup),'previousRevision:',release['revision'],flush=True)
        # Abort if another deployment updated the release after preview.
        latest=json.loads(run(helm+['list','-n','primus-safe','-o','json']))
        assert next(x for x in latest if x['name']=='primus-safe')['revision']==release['revision'], 'Release changed during preparation'
        print(run(helm+['upgrade','primus-safe',chart,'-n','primus-safe','-f',str(backup/'upgrade-values.json'),'--post-renderer',renderer,'--no-hooks','--wait','--timeout','10m','--atomic'], env),flush=True)
        for name in ['primus-safe-apiserver','primus-safe-job-manager'] + (['primus-safe-resource-manager'] if args.model_image else []):
            print(run(kubectl+['-n','primus-safe','rollout','status','deployment/'+name,'--timeout=5m']),flush=True)
        report={'previousRevision':release['revision'],'catalogSHA256':digest,'modelCases':len(json.loads(catalog)['cases']),'changedResources':changed,'image':args.image,'defaultModelImage':args.model_image,'resourceManagerImage':args.resource_manager_image,'selector':selector,'paths':{'megatron':args.megatron,'cookbook':args.cookbook,'benchmark':args.benchmark}}
        (backup/'result.json').write_text(json.dumps(report,ensure_ascii=False,indent=2))
        print('UPGRADE PASSED',json.dumps(report,ensure_ascii=False),flush=True)


if __name__=='__main__':
    try:
        main()
    except Exception as exc:
        print('PrimusBench upgrade failed:',str(exc),file=sys.stderr)
        raise SystemExit(1)
