// Independent LE fixture writer. Regenerate protocol-vectors.json with
// node tests/web-graphics/protocol-fixtures.mjs > tests/web-graphics/protocol-vectors.json
import {Buffer} from 'node:buffer';
import {pathToFileURL} from 'node:url';

export function words(...items) {
  const bytes = Buffer.alloc(4 * items.length);
  items.forEach((item, i) => bytes.writeUInt32LE(item, i*4));
  return bytes;
}

export function floats(...items) {
  const bytes = Buffer.alloc(4 * items.length);
  items.forEach((item, i) => bytes.writeFloatLE(item, i*4));
  return bytes;
}

export function record(op, id, ...parts) {
  const payload = Buffer.concat(parts);
  return Buffer.concat([words(op, 16 + payload.length, id, 0), payload]);
}

export function frame(...records) {
  const payload = Buffer.concat(records);
  return Buffer.concat([Buffer.from('KSCN'), words(1, 16 + payload.length, records.length), payload]);
}

export const camera = record(9, 8, floats(0,0,5, 0,0,0, 1,0.125,256));
export const triangle = record(2, 2, words(3,3), floats(
  0,0,0, 0,0,1, 1,0,0, 0,0,1, 0,1,0, 0,0,1), words(0,1,2));
export const material = record(3, 3, floats(1,0.5,0, 0.25,0));
export const transform = record(6, 1, floats(1,2,3, 0,0,0,1, 1,1,1));
export function matrices(n, tick) {
  return Buffer.concat(Array.from({length: n}, (_, i) =>
    floats(1,0,0,0, 0,1,0,0, 0,0,1,0, i,tick,0,1)));
}
// A full chain whose red, green, blue and alpha bytes name the level, the wire
// row, the column and a constant, so a test can recognize any misplaced texel.
export function texture(id, width, height) {
  const levels = [];
  for (let level = 0, w = width, h = height;; level++, w = Math.max(1, Math.floor(w/2)), h = Math.max(1, Math.floor(h/2))) {
    levels.push(Buffer.from(Array.from({length: w*h}, (_, i) => [level, Math.floor(i/w), i%w, 200]).flat()));
    if (w === 1 && h === 1) break;
  }
  return record(15, id, words(width, height, 1), ...levels);
}
export const mapped = (id, map) => record(16, id, floats(1,0.5,0, 0.25,0), words(map));
export function writerFrame(tick, pickId = 0) {
  switch (tick) {
    case 0: return frame(
      record(1, 1, words(0)), triangle, material,
      record(4, 4, words(1, 2, 3)),
      record(5, 5, words(1, 2, 3, 1024), matrices(1024, 0)),
      record(7, 6, floats(1,1,1,0.5)),
      record(8, 7, floats(1,1,1,2, 0,-1,0)),
      camera,
      record(10, 9, words(1, 1)));
    case 1: return frame(transform);
    case 2: {
      const batch = matrices(1024, 2);
      batch.writeFloatLE(-1, 0);
      batch.writeFloatLE(-1, 20);
      return frame(record(12, 5, words(1024), batch));
    }
    case 3: return frame(record(11, 9));
    case 6: return frame(record(13, 2, words(3,3), floats(
      0,0,0, 0,0,1, -1,0, 1,0,0, 0,0,1, 2,0, 0,1,0, 0,0,1, 0,1), words(0,1,2)));
    case 7: return frame(record(14, 2, words(3,3), floats(
      0,0,0, 0,0,1, -1,0, 1,0,0,1, 1,0,0, 0,0,1, 2,0, 0.6,0.8,0,-1,
      0,1,0, 0,0,1, 0,1, 0,-1,0,1), words(0,1,2)));
    default: return pickId === 4 ? frame(record(3, 3, floats(0,0.5,1, 0.25,0))) : frame();
  }
}

export function vectors() {
  const reserved = frame(transform);
  reserved.writeUInt32LE(1, 28);
  const setup = frame(record(1, 1, words(0)), camera);
  return {
    valid: {setup, transform: frame(transform), idle: frame()},
    rejected: {
      reserved, truncated: frame(transform).subarray(0, 68),
      missingParent: frame(record(1, 2, words(42))),
      laterFailure: frame(transform, record(11, 8)),
      oversized: frame(record(2, 2, words(0xffffffff, 3))),
      infinite: frame(record(7, 7, floats(1,1,1,Infinity))),
    },
  };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const bytes = vectors();
  for (const group of Object.values(bytes)) {
    for (const name in group) group[name] = group[name].toString('hex');
  }
  console.log(JSON.stringify(bytes, null, 2));
}
