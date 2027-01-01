import {execFileSync} from 'node:child_process';
import {mkdtempSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {resolve} from 'node:path';

const root = resolve(import.meta.dirname,'../../..');

export function buildScratch(prefix) {
  const dist = mkdtempSync(resolve(tmpdir(),prefix));
  try {
    // --out isolates the page and modules, but build-scenes defaults to dist/kern-scenes.
    const kern = process.env.KERN || resolve(dist,'kern-scenes');
    if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});
    execFileSync(process.execPath,[resolve(root,'examples/web-graphics/direct/wildlife-demo/build.mjs'),'--out',dist],
      {stdio:'inherit',env:{...process.env,KERN:kern}});
    return dist;
  } catch (error) {
    rmSync(dist,{recursive:true,force:true});
    throw error;
  }
}
