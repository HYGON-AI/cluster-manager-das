#!/usr/bin/env node
// Preserve Vite's CLI arguments while checking source and emitted manuals.
import {spawnSync} from 'node:child_process';
import {createRequire} from 'node:module';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
const here=dirname(fileURLToPath(import.meta.url));
const app=resolve(here,'../../apps/safe');
const run=args=>{const result=spawnSync(process.execPath,args,{cwd:app,stdio:'inherit'});if(result.error)throw result.error;if(result.status!==0)process.exit(result.status||1);};
run([resolve(here,'check.mjs')]);
const require=createRequire(resolve(app,'package.json'));
const vite=resolve(dirname(require.resolve('vite/package.json')),'bin/vite.js');
run([vite,'build',...process.argv.slice(2)]);
run([resolve(here,'check.mjs'),'--dist',resolve(app,'dist')]);
