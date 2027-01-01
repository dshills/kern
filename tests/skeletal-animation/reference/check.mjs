// Run with Node from any directory. KERN selects an absolute driver path.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {copyFileSync, mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';

const dir = mkdtempSync(join(tmpdir(), 'kern-pose-'));
const kern = process.env.KERN || join(dir, 'kern');
const root = resolve(import.meta.dirname, '../../..');
// Independent row-major homogeneous transforms. All expected entries are exact.
const apply = (m, p) => m.map(row => row.reduce((s, a, i) => s + a*p[i], 0));
const actor = [[1,0,0,3],[0,1,0,-2],[0,0,1,5],[0,0,0,1]];
const elbow = [[0,-1,0,1],[1,0,0,0],[0,0,1,0],[0,0,0,1]];
const inverse = [[1,0,0,-1],[0,1,0,0],[0,0,1,0],[0,0,0,1]];
const fixture = JSON.parse(readFileSync(join(import.meta.dirname,'fixtures.json')));
const tip = [2,0,0,1];
for (const i of [2,3]) {
  assert.deepEqual(apply(elbow, [...fixture.bindTranslations[i],1]).slice(0,3),fixture.firstClipEndPositions[i]);
}
const {hip,knee,target,lengths} = fixture.leg;
for (const [i,p] of [hip,target].entries()) {
  assert.equal(Math.hypot(...p.map((x,j)=>x-knee[j])),lengths[i]);
}
const full = apply(elbow, apply(inverse, tip));
const half = full.map((x,i) => (x + tip[i])/2);
assert.deepEqual(full, [1,1,0,1]);
assert.deepEqual(half, [1.5,0.5,0,1]);
const expected = [...apply(actor, full).slice(0,3), ...apply(actor, half).slice(0,3),
  ...apply(elbow, [1,0,0,0]).slice(0,3), ...apply(actor, [0,0,0,1]).slice(0,3)];
const check = `module reference
func check(mode: u32) -> i32 {
    match evaluate(mode) {
        Err(e) => return 99i32
        Ok(values) => {
            want := [${expected.map(x => x.toFixed(1) + 'f64').join(', ')}]
            for i in 0usize..12usize {
                d := values[i] - want[i]
                if !(d >= -0.000000001f64 && d <= 0.000000001f64) { return i32(i) + 1i32 }
            }
            return 0i32
        }
    }
}
`;
try {
  if (!process.env.KERN) execFileSync('go', ['build','-o',kern,'./cmd/kern'], {cwd:root});
  copyFileSync(join(import.meta.dirname,'probe.kern'),join(dir,'probe.kern'));
  writeFileSync(join(dir,'check.kern'),check);
  const run = (...args) => execFileSync(kern,['build','--opt=release',...args,'check.kern','probe.kern'],{cwd:dir,stdio:'inherit'});
  // First differing component, one-based. A failed math call reports 99.
  const codes = [0,1,2,10];
  writeFileSync(join(dir,'native.kern'),`module reference
func main() -> i32 {
${codes.map((code,i)=>`    if check(${i}u32) != ${code}i32 { return ${i+1}i32 }`).join('\n')}
    return 0i32
}
`);
  run('-o','native','native.kern');
  execFileSync(join(dir,'native'));
  writeFileSync(join(dir,'wasm.kern'),'module reference\nextern "C" func probe(mode: u32) -> i32 { return check(mode) }\n');
  run('--target=wasm32','-o','probe.wasm','wasm.kern');
  const {instance} = await WebAssembly.instantiate(readFileSync(join(dir,'probe.wasm')), {env:{kern_trap(code){throw Error(String(code));}}});
  assert.deepEqual(codes.map((_,i)=>instance.exports.probe(i)), codes);
  console.log('PASS native + wasm32: pivot, weights, scene matrix and three negative controls');
} finally { rmSync(dir,{recursive:true,force:true}); }
