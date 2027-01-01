// The opt-in paired build of wildlife and the metadata that ties it together.
//
//     npm --prefix examples/web-graphics ci
//     node --test tests/skeletal-animation/wildlife-package/package.test.mjs
//
// Needs Go, clang and wasm-ld. KERN names a compiler to use instead of Go.
// Nothing is drawn. wildlife-palette compares the two builds frame by frame.
import test from 'node:test';
import assert from 'node:assert/strict';
import {execFileSync, spawnSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {palettePlayer} from '../../../examples/web-graphics/direct/palette-player.mjs';
import {pick} from '../../../examples/web-graphics/direct/pick.mjs';

const root = resolve(import.meta.dirname,'../../..'), web = join(root,'examples/web-graphics');
const project = join(web,'wildlife');
const dir = mkdtempSync(join(tmpdir(),'kern-wildlife-package-'));
test.after(() => rmSync(dir,{recursive:true,force:true}));
const kern = process.env.KERN || join(dir,'kern');
if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root,stdio:'inherit'});

const sha256 = data => createHash('sha256').update(data).digest('hex');
const size = {width:1200,height:780};
function build(out, options = ['--wildlife-pair'], compiler = kern) {
  return spawnSync(process.execPath,[join(web,'build-scenes.mjs'),'--project',project,'--out',out,...options],
    {env:{...process.env,KERN:compiler},encoding:'utf8'});
}
function built(...args) {
  const r = build(...args);
  assert.equal(r.status,0,r.stdout+r.stderr);
}
// A compiler that runs a shell line first, with the entry (or nothing) in $last.
function wrapper(name, line) {
  const path = join(dir,name);
  writeFileSync(path,'#!/bin/sh\nfor last; do :; done\n'+line+'\nexec "'+kern+'" "$@"\n',{mode:0o755});
  return path;
}

const out = join(dir,'pair');
built(out);
const load = at => {
  const pair = JSON.parse(readFileSync(join(at,'wildlife-pair.json')));
  return {...pair, bytes:Object.fromEntries(['cpu','palette'].map(k => [k,readFileSync(join(at,pair[k].path))]))};
};
const pair = load(out);

test('metadata names both modules, their profiles and one rig', () => {
  assert.deepEqual(readdirSync(out).sort(),['wildlife-cpu.wasm','wildlife-pair.json','wildlife-pal1.wasm']);
  assert.deepEqual([pair.kind,pair.version,pair.target,pair.compiler],['wildlife-pair',1,'wasm32','KERN']);
  assert.deepEqual([pair.cpu.profile,pair.cpu.sceneVersion],[null,1]);
  assert.deepEqual([pair.palette.profile,pair.palette.sceneVersion],['PAL1',4]);
  for (const k of ['cpu','palette']) {
    assert.equal(pair[k].bytes,pair.bytes[k].length);
    assert.equal(pair[k].sha256,sha256(pair.bytes[k]));
  }
  assert.equal(pair.pair,sha256(pair.cpu.sha256+pair.palette.sha256));
  assert.match(pair.sourceSha256,/^[0-9a-f]{64}$/);
  // The bytes "DOE" and revision 1, from wildlife/palette/main.kern.
  assert.deepEqual([pair.rigLow,pair.rigHigh],[Buffer.from('DOE\x01').readUInt32LE(),0]);
});

test('each module opens only under the profile in its entry', () => {
  const open = (bytes,profile) => openScene(bytes,profile ? {profile,preflight:() => true} : {});
  for (const k of ['cpu','palette']) open(pair.bytes[k],pair[k].profile).dispose();
  assert.throws(() => open(pair.bytes.palette,null),/version 4/);
  assert.throws(() => open(pair.bytes.cpu,'PAL1'),/version 1/);
});

test('the PAL1 module plays in the palette player beside the CPU session', async () => {
  let frames = 0;
  const renderer = {backend:'webgpu',dispose() {},
    prepare:async () => ({validate() {},discard() {},submit:async () => { frames++; }})};
  const player = palettePlayer(pair.bytes.palette,renderer,{shadow:true});
  const cpu = openScene(pair.bytes.cpu);
  for (const input of [size,{...size,delta:.1},{...size,delta:.1}]) {
    await player.step(input);
    cpu.step(input).commit();
  }
  assert.equal(frames,3);
  const found = new Set();
  for (let x = -.95; x < 1; x += .1) for (let y = -.95; y < 1; y += .1) {
    const hit = player.pick(x,y);
    assert.equal(hit.id,pick(cpu.registry,size.width,size.height,x,y).id);
    found.add(hit.id);
  }
  assert.ok([...found].some(id => id >= 30 && id < 35),'no pick hit the doe');
  player.dispose();
  cpu.dispose();
});

test('the default build is unchanged and repeated pairs are identical', () => {
  const plain = join(dir,'plain');
  built(plain,[]);
  const names = ['scene-test.html','scene.html','scene.json','scene.wasm'];
  assert.deepEqual(readdirSync(plain).sort(),names);
  const before = names.map(name => sha256(readFileSync(join(plain,name))));
  // The pair's CPU module is the one that the default build ships.
  assert.equal(before[3],pair.cpu.sha256);
  built(plain); // Both builds can share a directory.
  assert.deepEqual(names.map(name => sha256(readFileSync(join(plain,name)))),before);
  assert.deepEqual(load(plain),pair);
});

test('a failed build leaves no metadata, not even an older one', () => {
  const at = join(dir,'failed');
  for (const [name,line,reason] of [
    ['broken','[ "$last" = palette/main.kern ] && { echo no PAL1 today >&2; exit 1; }',/no PAL1 today/],
    // Both entries compile, but PAL1 gets the CPU module.
    ['swapped','[ "$last" = palette/main.kern ] && exec "'+kern+'" "$1" "$2" "$3" "$4" "$5"',/version 1/],
  ]) {
    built(at);
    assert.ok(existsSync(join(at,'wildlife-pair.json')));
    const r = build(at,['--wildlife-pair'],wrapper(name,line));
    assert.notEqual(r.status,0);
    assert.match(r.stderr,reason);
    assert.ok(!existsSync(join(at,'wildlife-pair.json')),name);
  }
});

test('options that a pair would ignore are rejected before anything is built', () => {
  const at = join(dir,'rejected');
  for (const [options,reason] of [
    [['--target','wasm64'],/requires wasm32/], [['--serve'],/--serve/], [['--title','x'],/--title/],
    [['--guide','x'],/--guide/], [['--cutaway'],/--cutaway/], [['--wildlife-inspect'],/--wildlife-inspect/],
    [['--module','x.wasm'],/--module/], [['--project',join(web,'box')],/wildlife project/],
  ]) {
    const r = build(at,['--wildlife-pair',...options],'/nonexistent/kern');
    assert.notEqual(r.status,0);
    assert.match(r.stderr,reason);
  }
  assert.ok(!existsSync(at));
});
