"""Reconcile only the SaFE installation membership label, never Node status."""
import argparse
import json
import re
import subprocess


def sync_membership(run, selector, desired):
    parts=selector.split('=')
    if len(parts)!=2 or not all(parts):raise ValueError('installation selector must be KEY=VALUE')
    key,value=parts
    if not key.startswith('primus-safe.install.'):raise ValueError('membership label must use the dedicated primus-safe.install.* prefix')
    if any(not isinstance(n,str) or len(n)>253 or not re.fullmatch(r'[a-z0-9](?:[-a-z0-9.]*[a-z0-9])?',n) for n in desired):raise ValueError('invalid installation node name')
    desired=set(desired)
    if not desired:raise ValueError('installation hostfile must not be empty')
    current=run(['get','nodes','-l',selector,'-o','json'])['items']
    objects={n['metadata']['name']:n for n in current}
    for name in sorted(desired):
        node=run(['get','node',name,'-o','json']);old=node['metadata'].get('labels',{}).get(key)
        if old not in (None,value):raise ValueError(f'{name} already belongs to a different installation: {key}={old}')
        objects[name]=node
    pointer=key.replace('~','~0').replace('/','~1')
    for name,node in sorted(objects.items()):
        old=node['metadata'].get('labels',{}).get(key)
        if name in desired and old==value:continue
        patch=[{'op':'test','path':'/metadata/uid','value':node['metadata']['uid']}]
        if name in desired:
            labels=dict(node['metadata'].get('labels',{}));labels[key]=value
            # RV protects concurrent labels when the complete labels map is added.
            patch.append({'op':'test','path':'/metadata/resourceVersion','value':node['metadata']['resourceVersion']})
            patch.append({'op':'add','path':'/metadata/labels','value':labels})
        else:
            patch.extend([{'op':'test','path':'/metadata/labels/'+pointer,'value':value},{'op':'remove','path':'/metadata/labels/'+pointer}])
        run(['patch','node',name,'--type=json','-p',json.dumps(patch)])


if __name__=='__main__':
    p=argparse.ArgumentParser();p.add_argument('--context',required=True);p.add_argument('--selector',required=True);p.add_argument('--nodes-json',required=True);a=p.parse_args()
    def run(args):
        data=subprocess.check_output(['kubectl','--context',a.context,*args],text=True)
        return json.loads(data) if args[0]=='get' else {}
    desired=json.loads(a.nodes_json)
    if not isinstance(desired,list) or any(not isinstance(n,str) or not n for n in desired):p.error('--nodes-json must be a nonempty list of node names')
    sync_membership(run,a.selector,desired)
