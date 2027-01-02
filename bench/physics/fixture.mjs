// Inputs, and an oracle that shares no code with either side.
const mask = (1n << 64n) - 1n;

function random(seed) { // splitmix64, as f64 in [0, 1)
  let s = BigInt(seed);
  return () => {
    s = (s + 0x9e3779b97f4a7c15n) & mask;
    let z = s;
    z = ((z ^ (z >> 30n)) * 0xbf58476d1ce4e5b9n) & mask;
    z = ((z ^ (z >> 27n)) * 0x94d049bb133111ebn) & mask;
    return Number((z ^ (z >> 31n)) >> 11n) / 2 ** 53;
  };
}

// damaged is the same model with other flags: intact, sparse (one seeded
// link in about 100) or all.
export function damaged(m, damage) {
  const next = random(43);
  return {...m, broken: m.links.map(() => damage === 'all' || (damage === 'sparse' && next() < 0.01))};
}

// shape is ring64, grid4096 or grid65536.
export function model(shape, damage = 'intact') {
  const next = random(42), p = [], links = [];
  const join = (a, b, rest) => links.push({a, b, rest, stiffness: 10000, limit: 0.02 + 0.06 * next()});
  if (shape === 'ring64') {
    const at = i => { const t = 2 * Math.PI * i / 64; return [Math.cos(t), Math.sin(t), 0]; };
    for (let i = 0; i < 64; i++) p.push(at(i).map(x => x * (1.01 + 0.01 * next())));
    for (let i = 0; i < 64; i++) join(i, (i + 1) % 64, 2 * Math.sin(Math.PI / 64));
  } else {
    const side = Math.sqrt(Number(shape.slice(4))), jitter = () => 0.02 * next() - 0.01;
    for (let y = 0; y < side; y++) for (let x = 0; x < side; x++) p.push([x + jitter(), y + jitter(), jitter()]);
    for (let y = 0; y < side; y++) for (let x = 0; x < side; x++) {
      const i = y * side + x;
      if (x + 1 < side) join(i, i + 1, 1);
      if (y + 1 < side) join(i, i + side, 1);
      if (x + 1 < side && y + 1 < side) join(i, i + side + 1, Math.SQRT2);
    }
  }
  const vector = scale => [0, 0, 0].map(() => scale * (2 * next() - 1));
  return damaged({p, links, seconds: 1e-5, capacity: p.length, v: p.map(() => vector(1)), a: p.map(() => vector(10))}, damage);
}

const up8 = n => Math.ceil(n / 8) * 8;

// encode lays a model out for a target whose usize has word bytes. The
// header is described in native.kern; offsets count from the end of it.
export function encode(m, word) {
  const stride = word === 8 ? 40 : 32;
  const at = {p: 0};
  at.links = 24 * m.p.length;
  at.broken = at.links + stride * m.links.length;
  at.v = at.broken + up8(m.broken.length);
  at.a = at.v + 24 * m.p.length;
  const out = Buffer.alloc(64 + at.a + 24 * m.p.length);
  [m.p.length, m.links.length, m.broken.length, m.capacity].forEach((n, i) => out.writeBigUInt64LE(BigInt(n), 8 * i));
  out.writeDoubleLE(m.seconds, 32);
  const body = out.subarray(64);
  const vectors = (list, from) => list.forEach((q, i) => q.forEach((x, k) => body.writeDoubleLE(x, from + 24 * i + 8 * k)));
  vectors(m.p, at.p);
  vectors(m.v, at.v);
  vectors(m.a, at.a);
  m.links.forEach((l, i) => {
    const o = at.links + stride * i;
    if (word === 8) {
      body.writeBigUInt64LE(BigInt(l.a), o);
      body.writeBigUInt64LE(BigInt(l.b), o + 8);
    } else {
      body.writeUInt32LE(l.a, o);
      body.writeUInt32LE(l.b, o + 4);
    }
    [l.rest, l.stiffness, l.limit].forEach((x, k) => body.writeDoubleLE(x, o + 2 * word + 8 * k));
  });
  m.broken.forEach((b, i) => { body[at.broken + i] = b ? 1 : 0; });
  return {file: out, body, at};
}

export const filler = 0xa5;
export const KIND = {shape: 1, short: 2, endpoint: 3, parameter: 4, nonfinite: 5, coincident: 6};
export const code = (kind, detail, id) => (BigInt(kind) << 56n) | (BigInt(detail) << 48n) | BigInt(id);

// forces follows SPEC.md. exact is false when a length needed rescaling,
// where only closeness can be asked of Math.hypot.
export function forces(m) {
  const n = m.p.length, bad = x => !Number.isFinite(x);
  const out = new Float64Array(3 * (m.capacity + 2));
  new Uint8Array(out.buffer).fill(filler);
  const fail = (...args) => ({code: code(...args), out, exact: true});
  if (m.broken.length !== m.links.length) return {...fail(KIND.shape, 0, m.broken.length), untouched: true};
  if (m.capacity < n) return {...fail(KIND.short, 0, m.capacity), untouched: true};
  for (const [i, l] of m.links.entries()) {
    const early = (...args) => ({...fail(...args), untouched: true});
    if (!(l.a < n && l.b < n && l.a !== l.b)) return early(KIND.endpoint, 0, i);
    if (bad(l.rest) || l.rest <= 0) return early(KIND.parameter, 1, i);
    if (bad(l.stiffness) || l.stiffness <= 0) return early(KIND.parameter, 2, i);
    if (bad(l.limit) || l.limit < 0) return early(KIND.parameter, 3, i);
    if (bad(l.limit * l.rest)) return early(KIND.parameter, 4, i);
  }
  const wild = m.p.findIndex(q => q.some(bad));
  if (wild >= 0) return {...fail(KIND.nonfinite, 1, wild), untouched: true};
  out.fill(0, 0, 3 * n);
  let exact = true;
  for (const [i, l] of m.links.entries()) {
    if (m.broken[i]) continue;
    const d = [0, 1, 2].map(k => m.p[l.b][k] - m.p[l.a][k]);
    const square = d[0] * d[0] + d[1] * d[1] + d[2] * d[2];
    let length = Math.sqrt(square);
    if (square < 1e-30 || bad(square)) { length = Math.hypot(...d); exact = false; }
    if (bad(length)) return fail(KIND.nonfinite, 2, i);
    if (length === 0) return fail(KIND.coincident, 0, i);
    const tension = l.stiffness * (length - l.rest), k = tension / length;
    let f = d.map(x => x * k);
    if (bad(k) || Math.abs(k) < 2 ** -1022 || length < 2 ** -1022) {
      // Normalize independently of the rounded physical length.
      const scale = Math.max(...d.map(Math.abs)), unit = d.map(x => x / scale);
      const norm = Math.hypot(...unit);
      f = unit.map(x => bad(tension) ? (x / norm * l.stiffness) * (length - l.rest) : x / norm * tension);
      exact = false;
    }
    if (f.some(bad)) return fail(KIND.nonfinite, 3, i);
    f.forEach((x, c) => { out[3 * l.a + c] += x; out[3 * l.b + c] -= x; });
  }
  for (let i = 0; i < n; i++) if ([0, 1, 2].some(c => bad(out[3 * i + c]))) return {...fail(KIND.nonfinite, 4, i), exact};
  return {code: 0n, out, exact};
}

export function points(m, calls) {
  const p = Float64Array.from(m.p.flat()), v = Float64Array.from(m.v.flat()), a = Float64Array.from(m.a.flat());
  for (let c = 0; c < calls; c++) for (let i = 0; i < p.length; i++) {
    v[i] += a[i] * m.seconds;
    p[i] += v[i] * m.seconds;
  }
  return {p, v};
}

// hash matches Block.hash in native.kern.
export function hash(array) {
  let h = 14695981039346656037n;
  for (const w of new BigUint64Array(array.buffer, array.byteOffset, array.byteLength / 8)) h = ((h ^ w) * 1099511628211n) & mask;
  return h;
}

// Every error kind, both rescaled lengths, and the edges that must pass.
export function cases() {
  const make = change => { const m = model('ring64'); change(m); return m; };
  const link = (i, fields) => m => Object.assign(m.links[i], fields);
  const pair = (distance, l, more = {}) => ({
    p: [[0, 0, 0], [distance, 0, 0]], links: [{a: 0, b: 1, rest: 1, stiffness: 1, limit: 0.5, ...l}],
    broken: [false], capacity: 2, seconds: 0.5, v: [[1, 2, 3], [0, 0, 0]], a: [[0, -9.8, 0], [0, 0, 0]], ...more,
  });
  const empty = {p: [], links: [], broken: [], capacity: 0, seconds: 1, v: [], a: []};
  const list = {
    empty, 'no links': {...pair(1, {}), links: [], broken: []},
    'all broken': model('ring64', 'all'), 'spare capacity': make(m => { m.capacity += 3; }),
    compression: pair(0.5, {}), 'parallel links': make(m => { m.links[9] = {...m.links[8]}; }), 'reversed link': make(m => { const l = m.links[5]; [l.a, l.b] = [l.b, l.a]; }),
    'broken coincident': {...pair(0, {}), broken: [true]}, 'tiny length': pair(1e-200, {rest: 1e-200, stiffness: 3}),
    'huge length': pair(1e200, {stiffness: 1e-10}), 'zero limit': pair(1, {limit: 0}),
    'flags short': make(m => m.broken.pop()), 'flags long': make(m => m.broken.push(false)), 'output short': make(m => { m.capacity -= 1; }),
    'endpoint a': make(link(3, {a: 64})), 'endpoint b': make(link(63, {b: 2 ** 32 - 1})), 'self link': make(link(0, {a: 1, b: 1})),
    'limit overflow': make(link(7, {limit: 1e200, rest: 1e200})),
    'broken link is still checked': make(m => { m.broken[4] = true; m.links[4].rest = -1; }),
    'first error wins': make(m => { link(40, {rest: 0})(m); link(20, {limit: -1})(m); m.p[0][0] = NaN; }),
    coincident: make(m => { m.p[30] = [...m.p[31]]; }), 'length overflow': pair(0, {}, {p: [[-1.7e308, 0, 0], [1.7e308, 0, 0]]}),
    'subnormal diagonal': pair(0, {stiffness: 8}, {p: [[0, 0, 0], [Number.MIN_VALUE, -Number.MIN_VALUE, 0]]}),
    'overflowing scale': pair(2 ** -1000, {stiffness: 2 ** 100}),
    'finite components': pair(0, {stiffness: 2 ** 1023, rest: 4, limit: 0}, {p: [[0, 0, 0], [1, 1, 1]]}),
    'force overflow': pair(1e10, {stiffness: 1e300}),
    'sum overflow': {
      p: [[0, 0, 0], [2, 0, 0], [2, 0, 0]], capacity: 3, broken: [false, false], seconds: 1,
      links: [1, 2].map(b => ({a: 0, b, rest: 1, stiffness: 1.5e308, limit: 1})), v: [[0, 0, 0], [0, 0, 0], [0, 0, 0]], a: [[0, 0, 0], [0, 0, 0], [0, 0, 0]],
    },
  };
  for (const [field, values] of [['rest', [0, -1, NaN, Infinity]], ['stiffness', [0, -1, NaN, Infinity]], ['limit', [-0.1, NaN, Infinity]]])
    for (const x of values) list[field + ' ' + x] = make(link(11, {[field]: x}));
  for (const [k, x] of [NaN, Infinity, -Infinity].entries()) list['position ' + x] = make(m => { m.p[63 - k][k] = x; });
  return list;
}
