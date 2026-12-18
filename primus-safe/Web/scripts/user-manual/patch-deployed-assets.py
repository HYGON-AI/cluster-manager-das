#!/usr/bin/env python3
"""Apply only the user-manual URL change to an existing Vite distribution.

Used for a scoped offline incremental image when the checkout also contains
unreleased application changes. Full source builds use Manuals/index.vue.
Retain legacy files so already-open application sessions can still load them.
"""
import argparse,hashlib,json,re
from pathlib import Path

p=argparse.ArgumentParser(description=__doc__);p.add_argument('--dist',type=Path,required=True);p.add_argument('--revision',required=True);p.add_argument('--report',type=Path,required=True);a=p.parse_args()
assert re.fullmatch(r'[a-zA-Z0-9-]+',a.revision)
dist=a.dist;assets=dist/'assets';index=dist/'index.html';original=index.read_text(encoding='utf-8')
files={f.name:f for f in assets.glob('*.js')}
tokens=re.compile(r'[A-Za-z0-9_@.-]+\.js')
roots={t for t in tokens.findall(original) if t in files};assert roots
reachable=set();pending=list(roots)
while pending:
 name=pending.pop()
 if name in reachable:continue
 reachable.add(name)
 pending.extend(t for t in tokens.findall(files[name].read_text(encoding='utf-8')) if t in files and t not in reachable)
manuals=[name for name in reachable if 'const e=String(o.meta.manualPath||"/manuals/user/index.html")' in files[name].read_text(encoding='utf-8')]
assert len(manuals)==1,manuals
manual=manuals[0];code=files[manual].read_text(encoding='utf-8')
pattern=r'return ([a-zA-Z_$][\w$]*)\.value==="en-US"\?e\.replace\(/\\\.html\$/,"\.en\.html"\):e'
match=re.search(pattern,code)
if match:
 old_expr=match.group();locale=match.group(1)
 new_expr=f'const localized={locale}.value==="en-US"?e.replace(/\\.html$/,".en.html"):e;return e.startsWith("/manuals/user/")?localized+"?v={a.revision}":localized'
else:
 match=re.search(r'localized\+"\?v=[A-Za-z0-9-]+":localized',code)
 assert match and 'e.startsWith("/manuals/user/")' in code, 'Deployed component changed; review its source before patching'
 old_expr=match.group();new_expr=f'localized+"?v={a.revision}":localized'
assert code.count(old_expr)==1
mapping={name:name[:-3]+'-'+a.revision+'.js' for name in sorted(reachable)}
renamer=re.compile('|'.join(re.escape(name) for name in sorted(mapping,key=len,reverse=True)))
reverse=re.compile('|'.join(re.escape(name) for name in sorted(mapping.values(),key=len,reverse=True)))
inverse={v:k for k,v in mapping.items()}
report={'revision':a.revision,'manual_component':manual,'active_js_files':len(reachable),'only_semantic_change':'versioned user-manual iframe and standalone URL','files':[]}
for name in sorted(reachable):
 before=files[name].read_text(encoding='utf-8');changed=before.replace(old_expr,new_expr) if name==manual else before
 after=renamer.sub(lambda m:mapping[m.group()],changed)
 # Prove every other module is byte-identical after reversing filename rewrites.
 assert reverse.sub(lambda m:inverse[m.group()],after)==changed
 if name!=manual:assert changed==before
 target=assets/mapping[name];assert not target.exists();target.write_text(after,encoding='utf-8',newline='\n')
 report['files'].append({'before':name,'after':target.name,'original_sha256':hashlib.sha256(before.encode()).hexdigest(),'new_sha256':hashlib.sha256(after.encode()).hexdigest()})
updated=renamer.sub(lambda m:mapping[m.group()],original);assert updated!=original
index.write_text(updated,encoding='utf-8',newline='\n')
report['index_sha256']=hashlib.sha256(updated.encode()).hexdigest();report['old_assets_retained']=True
a.report.write_text(json.dumps(report,indent=2),encoding='utf-8')
print('SCOPED_MANUAL_URL_PATCH',manual,len(reachable))
