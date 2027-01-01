// Both caches retain the last immutable scene array. Compare bit patterns,
// including signed zero. Decide before writing so fallback never writes twice.
export function upload(previous, next, write, maxRuns = 8, fraction = 0.5) {
  if (!previous || previous.length !== next.length) return write(0,next);
  const bits = a => new Uint32Array(a.buffer,a.byteOffset,a.length);
  const a = bits(previous), b = bits(next), limit = next.length*fraction;
  let changed = 0, end = -1;
  const starts = [], ends = [];
  for (let i = 0; i < b.length; i += 16) {
    let j = i;
    while (j < i+16 && a[j] === b[j]) j++;
    if (j === i+16) continue;
    changed += 16;
    if (changed >= limit) return write(0,next);
    if (end !== i) {
      if (starts.length === maxRuns) return write(0,next);
      starts.push(i);
    }
    ends[starts.length-1] = end = i+16;
  }
  for (let r = 0; r < starts.length; r++) {
    write(4*starts[r],next.subarray(starts[r],ends[r]));
  }
}
