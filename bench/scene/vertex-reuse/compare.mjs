// Times ways to compare two equal arrays, in Chrome or in jsc, the shell of
// Safari's engine. Use a new page or process for each call of measure: what an
// engine learns from one kind of data changes its code for the next.
import {sameWords} from './words.mjs';

function loop(View) {
  return Function('View',`return (a, b) => {
    const x = new View(a.buffer), y = new View(b.buffer);
    for (let i = 0; i < x.length; i++) if (x[i] !== y[i]) return false;
    return true;
  }`)(View);
}
export const METHODS = {
  'BigUint64, as sameIndices':() => loop(BigUint64Array),
  'BigInt64':() => loop(BigInt64Array),
  'Uint32':() => loop(Uint32Array),
  'sameWords':() => sameWords,
};
// As many words as the grid of 64 cells. Half of its normals and positions are
// negative.
export const DATA = {
  indices:() => Uint32Array.from({length:24576},(_,i) => i%4225),
  vertices:() => Float32Array.from({length:25350},(_,i) => Math.sin(i)),
};

// Returns the first batch and the median of the later ones, in us a call.
export function measure(method, data, now) {
  const same = METHODS[method](), ring = Array.from({length:12},DATA[data]), samples = [];
  for (let r = 0; r < 60; r++) {
    const from = now();
    for (let i = 0; i < 48; i++) if (!same(ring[i%12],ring[(i+1)%12])) throw Error('Not equal');
    samples.push(1000*(now()-from)/48);
  }
  const first = samples[0], late = samples.slice(30).sort((a,b) => a-b);
  return [first,late[15]].map(x => +x.toFixed(1));
}
