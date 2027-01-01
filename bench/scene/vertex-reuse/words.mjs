// Whether a buffer that holds a can also serve b. Compares bits, not numbers:
// 0 and -0 differ here. Four words at a time are fast in Chrome and in Safari's
// engine, which 64-bit views are not. See compare.mjs.
export function sameWords(a, b) {
  if (a === b) return true;
  if (a?.byteLength !== b.byteLength) return false;
  const x = new Int32Array(a.buffer,a.byteOffset,a.length), y = new Int32Array(b.buffer,b.byteOffset,b.length);
  const n = x.length, fours = n-n%4;
  for (let i = 0; i < fours; i += 4) {
    if ((x[i]^y[i])|(x[i+1]^y[i+1])|(x[i+2]^y[i+2])|(x[i+3]^y[i+3])) return false;
  }
  for (let i = fours; i < n; i++) if (x[i] !== y[i]) return false;
  return true;
}
