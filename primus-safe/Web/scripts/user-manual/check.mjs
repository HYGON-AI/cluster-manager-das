#!/usr/bin/env node
// Standard-library-only checks used by pnpm, Docker builds and offline packaging.
import {readFileSync,existsSync,readdirSync,mkdirSync,writeFileSync,copyFileSync} from 'node:fs';
import {resolve,dirname,basename,join} from 'node:path';
import {fileURLToPath} from 'node:url';
import {createHash} from 'node:crypto';
const args=process.argv.slice(2);
const option=name=>{const i=args.indexOf(name);if(i<0)return null;if(!args[i+1]||args[i+1].startsWith('--'))throw Error('Missing value: '+name);return resolve(args[i+1]);};
const root=option('--web-root')||resolve(dirname(fileURLToPath(import.meta.url)),'../..');
const read=p=>readFileSync(p);const sha=b=>createHash('sha256').update(b).digest('hex');
const requireCheck=(ok,message)=>{if(!ok)throw Error(message);};
try{
 const dataBytes=read(join(root,'scripts/user-manual/guide-data.json'));
 const generatorBytes=read(join(root,'scripts/user-manual/generate.py'));
 const data=JSON.parse(dataBytes);
 const manifest=JSON.parse(read(join(root,'apps/safe/src/pages/Manuals/user-manual-version.json')));
 requireCheck(manifest.schemaVersion===1,'Unknown manual manifest schema');
 const digest=sha(Buffer.concat([Buffer.from('primus-manual-v1\0'),dataBytes,Buffer.from('\0'),generatorBytes]));
 const revision=data.release+'-'+digest.slice(0,12);
 requireCheck(manifest.revision===revision,'Manual source changed: run python3 Web/scripts/user-manual/generate.py');
 requireCheck(/^[A-Za-z0-9-]+$/.test(revision),'Invalid manual revision');
 const vue=read(join(root,'apps/safe/src/pages/Manuals/index.vue')).toString();
 requireCheck(vue.includes("import { revision as userManualRevision } from './user-manual-version.json'")&&vue.includes('?v=${userManualRevision}')&&!/\?v=[A-Za-z0-9]/.test(vue),'Manual iframe must use the generated revision, not a separately maintained literal');
 for(const [path,hash] of Object.entries(manifest.inputs))requireCheck(sha(read(join(root,path)))===hash,'Stale source manifest: '+path);
 const zh=data.locales.zh,en=data.locales.en;
 requireCheck(zh.cards.length===47&&en.cards.length===47,'Both languages must retain all 47 routes');
 for(const field of ['cards','sections']){
  const key=field==='cards'?'path':'id';
  requireCheck(JSON.stringify(zh[field].map(c=>c[key]))===JSON.stringify(en[field].map(c=>c[key])),'Language coverage mismatch: '+field);
  requireCheck(new Set(zh[field].map(c=>c[key])).size===zh[field].length,'Duplicate '+key);
 }
 const htmlNames=['index.html','index.en.html'];
 requireCheck(Object.keys(manifest.html).sort().join('|')===htmlNames.slice().sort().join('|'),'Incomplete HTML manifest');
 for(const name of htmlNames){
  const bytes=read(join(root,'apps/safe/public/manuals/user',name));
  requireCheck(sha(bytes)===manifest.html[name],'Stale/mixed manual: '+name+'; regenerate both languages');
  requireCheck(bytes.includes(Buffer.from('name="primus-user-manual-version" content="'+revision+'"')),'Wrong HTML version: '+name);
 }
 for(const config of ['nginx.safe.conf.template','nginx.conf']){
  const text=read(join(root,config)).toString();
  for(const location of ['location ^~ /manuals/','location = /index.html']){
   const start=text.indexOf(location);requireCheck(start>=0,'Missing cache location: '+config+' '+location);
   const block=text.slice(start,text.indexOf('}',start));
   requireCheck(block.includes('no-store, no-cache, must-revalidate')&&block.includes('etag off;')&&block.includes('if_modified_since off;'),'Unsafe HTML cache policy: '+config+' '+location);
  }
 }
 const dist=option('--dist');
 if(dist){
  const paths=['index.html',...htmlNames.map(n=>'manuals/user/'+n)];
  for(const name of htmlNames)requireCheck(sha(read(join(dist,'manuals/user',name)))===manifest.html[name],'Built dist contains stale/mixed manual: '+name);
  const entries=new Map(readdirSync(join(dist,'assets')).filter(n=>n.endsWith('.js')).map(n=>[n,join(dist,'assets',n)]));
  const tokens=s=>(s.match(/[A-Za-z0-9_@.-]+\.js/g)||[]).filter(n=>entries.has(n));
  const pending=tokens(read(join(dist,'index.html')).toString());requireCheck(pending.length>0,'No Vite entry module');
  const reachable=new Set();let manual=null;
  while(pending.length){const name=pending.pop();if(reachable.has(name))continue;reachable.add(name);
   const text=read(entries.get(name)).toString();pending.push(...tokens(text).filter(n=>!reachable.has(n)));
   if(text.includes('manualPath')&&text.includes('manual-page')){requireCheck(!manual,'Multiple active manual components');manual=text;}
  }
  requireCheck(manual&&manual.includes(revision),'Built application uses a different manual version; rebuild the application');
  paths.push(...[...reachable].sort().map(n=>'assets/'+n));
  const receipt=option('--receipt-dir');
  if(receipt){
   mkdirSync(receipt,{recursive:true});
   writeFileSync(join(receipt,'assets.sha256'),paths.map(p=>sha(read(join(dist,p)))+'  '+p).join('\n')+'\n');
   writeFileSync(join(receipt,'nginx.sha256'),sha(read(join(root,'nginx.safe.conf.template')))+'  safe.conf.template\n');
   writeFileSync(join(receipt,'revision'),revision+'\n');
   copyFileSync(join(root,'scripts/user-manual/verify-image.sh'),join(receipt,'verify-image.sh'));
  }
 }else requireCheck(!option('--receipt-dir'),'--receipt-dir requires --dist');
 console.log('USER_MANUAL_BUILD_CHECK_PASSED '+revision+(dist?' dist verified':''));
}catch(error){console.error('USER_MANUAL_BUILD_CHECK_FAILED: '+error.message);process.exitCode=1;}
