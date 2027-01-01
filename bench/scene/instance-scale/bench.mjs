import {readFileSync,mkdtempSync,rmSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {pathToFileURL} from 'node:url';
import {planner,revision} from './experiment.mjs';

const web = process.env.WEB_DEPS || join(import.meta.dirname,'../../../examples/web-graphics');
const {openChrome} = await import(pathToFileURL(join(web,'test/launch.mjs')));
const moduleURL = 'data:text/javascript;base64,'+readFileSync(new URL('./sweep.mjs',import.meta.url)).toString('base64');
const dir = mkdtempSync(join(tmpdir(),'instance-scale-'));
try {
  const index = join(dir,'index.html');
  writeFileSync(index,'<!doctype html><title>Instance scale</title>');
  const browser = await openChrome();
  try {
    const page = await browser.newPage({offline:true});
    await page.goto(pathToFileURL(index).href);
    const result = await page.evaluate(async ([url,planner]) =>
      (await import(url)).sweep(planner),[moduleURL,planner]);
    console.log(JSON.stringify({revision,chrome:browser.version(),...result},null,2));
  } finally { await browser.close(); }
} finally { rmSync(dir,{recursive:true,force:true}); }
