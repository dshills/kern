// Print the tables used in README.md from a full run.
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';

const {runs,parity,pairs,frames,warm} = JSON.parse(readFileSync(process.argv[2],'utf8'));
assert.deepEqual([pairs,frames,warm,runs.length,parity.length],[5,1000,120,20,10]);

const fmt = n => n.toLocaleString('en-US');
console.log('| Actors | Mode | State bytes | Output capacity | Wasm linear memory | Setup bytes | Update bytes | Retained payload |');
console.log('|---:|---|---:|---:|---:|---:|---:|---:|');
for (const count of [1,4]) {
  for (const mode of ['v1','pal1']) {
    const r = runs.find(x => x.count === count && x.mode === mode);
    console.log('| '+[count,mode,fmt(r.state),fmt(r.capacity),fmt(r.memory),
      fmt(r.setupBytes),fmt(r.updateBytes),fmt(r.retainedBytes)].join(' | ')+' |');
  }
}

console.log('');
console.log('| Actors | Mode | Evaluate | Deform | Submit | CPU | Registry | Step |');
console.log('|---:|---|---:|---:|---:|---:|---:|---:|');
for (const count of [1,4]) {
  for (const mode of ['v1','pal1']) {
    const group = runs.filter(r => r.count === count && r.mode === mode);
    assert.deepEqual(group.map(r => r.pair),[1,2,3,4,5]);
    const cells = ['evaluate','deform','submit','cpu','registry','step'].map(key => {
      if (mode === 'pal1' && key === 'deform') return '—';
      return ['median','p95'].map(stat => {
        const values = group.map(r => r.ms[key][stat]);
        assert.ok(values.every(Number.isFinite));
        return values.sort((a,b) => a-b)[2].toFixed(3);
      }).join(' / ');
    });
    console.log('| '+[count,mode,...cells].join(' | ')+' |');
  }
}

const maxPos = Math.max(...runs.map(r => r.checks.maxPosError));
const maxNorm = Math.max(...runs.map(r => r.checks.maxNormError));
const maxPal = Math.max(...runs.filter(r => r.mode === 'pal1').map(r => r.checks.maxPaletteError));
const maxParityPos = Math.max(...parity.map(p => p.maxPosDiff));
const maxParityNorm = Math.max(...parity.map(p => p.maxNormDiff));
console.log('');
console.log(`Correctness: max analytic error pos=${maxPos.toExponential(2)} norm=${maxNorm.toExponential(2)} palette=${maxPal.toExponential(2)}; max v1/pal1 parity diff pos=${maxParityPos.toExponential(2)} norm=${maxParityNorm.toExponential(2)}`);
