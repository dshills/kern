// Run with Node. KERN may select an absolute driver built with the rig modules.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';

const root = resolve(import.meta.dirname, '../../..');
const dir = mkdtempSync(join(tmpdir(), 'kern-binding-'));
const kern = process.env.KERN || join(dir, 'kern');
const points = [[0,810,340],[0,807,35],[0,812,-285],[0,936,-425],[0,1180,-594],
  [0,1080,-826],[-47,1220,-590],[47,1220,-590],[0,878,495]];
const parents = [-1,0,1,2,3,4,4,4,0];
for (const fore of [true,false]) {
  for (const sign of [-1,1]) {
    const chain = fore ? [[730,-380],[531,-278],[304,-354],[92,-340],[0,-406]]
                       : [[810,340],[572,211],[349,430],[94,380],[0,314]];
    for (const [i,[y,z]] of chain.entries()) {
      parents.push(i ? points.length-1 : fore ? 2 : 0);
      points.push([sign*(fore ? 104 : 108),y,z]);
    }
  }
}
const fixture = `module probe
import "std/scene"
func landmarks() -> [29]scene.Vec3 {
    return [${points.map(p=>`scene.xyz(${p.map(x=>(x/1000).toFixed(3)+'f32').join(', ')})`).join(',\n        ')}]
}
func hierarchy() -> [29]i32 { return [${parents.map(x=>x+'i32').join(', ')}] }
`;
try {
  if (!process.env.KERN) execFileSync('go',['build','-o',kern,'./cmd/kern'],{cwd:root});
  mkdirSync(join(dir,'binding'));
  copyFileSync(join(root,'examples/web-graphics/wildlife/binding/binding.kern'),join(dir,'binding/binding.kern'));
  copyFileSync(join(import.meta.dirname,'probe.kern'),join(dir,'probe.kern'));
  const build = (entry,...args) => {
    writeFileSync(join(dir,'main.kern'),fixture+entry);
    execFileSync(kern,['build','--opt=release',...args,'main.kern','probe.kern'],{cwd:dir,stdio:'inherit'});
  };
  build('func main() -> i32 { return check() }','-o','native');
  execFileSync(join(dir,'native'));
  build('extern "C" func probe() -> i32 { return check() }','--target=wasm32','-o','probe.wasm');
  const {instance} = await WebAssembly.instantiate(readFileSync(join(dir,'probe.wasm')),
    {env:{kern_trap(code){throw Error(String(code));}}});
  assert.equal(instance.exports.probe(),0);
  console.log('PASS native + wasm32 deer binding');
} finally { rmSync(dir,{recursive:true,force:true}); }
