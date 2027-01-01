// Print the table used in README.md from a full run.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';

const {runs,pairs,frames,warm} = JSON.parse(readFileSync(process.argv[2],'utf8'));
assert.deepEqual([pairs,frames,warm,runs.length],[5,1000,120,20]);
console.log('| Actors | Target | Evaluate | Deform | Submit | CPU | Registry | Step |');
console.log('|---:|---|---:|---:|---:|---:|---:|---:|');
for (const count of [1,4]) {
  for (const target of ['native','wasm32']) {
    const group = runs.filter(r=>r.count===count && r.target===target);
    assert.deepEqual(group.map(r=>r.pair),[1,2,3,4,5]);
    const cells = ['evaluate','deform','submit','cpu','registry','step'].map(key=>{
      if (target==='native' && ['registry','step'].includes(key)) return '—';
      return ['median','p95'].map(stat=>{
        const values = group.map(r=>r.ms[key][stat]);
        assert.ok(values.every(Number.isFinite));
        return values.sort((a,b)=>a-b)[2].toFixed(3);
      }).join(' / ');
    });
    console.log('| '+[count,target,...cells].join(' | ')+' |');
  }
}
