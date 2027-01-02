// Reusable 8-direction spatial probe tracing driven by main.kern.
// Packs 1D scanline occupancy bits in JS and delegates ray hit resolution,
// direction geometry and 240 m reach limits to the pure wasm32 Kern module.

export const signatures = {
  probe_directions: ['u32'],
  probe_max_distance: ['f64'],
  probe_dir_x: ['i32', 'u32'],
  probe_dir_z: ['i32', 'u32'],
  probe_step_length: ['f64', 'u32', 'f64'],
  probe_max_steps: ['u32', 'u32', 'f64'],
  probe_distance: ['f64', 'u32', 'f64', 'u32'],
  probe_trace_window: ['i32', 'u32', 'u32', 'u32', 'u32'],
};

const REQUIRED_EXPORTS = Object.keys(signatures);
const FLOATS_PER_DIR = 5;

function requireExports(api) {
  const exports = api?.exports ?? api;
  for (const name of REQUIRED_EXPORTS) {
    if (typeof exports?.[name] !== 'function') {
      throw Error(`Probes export missing: ${name}`);
    }
  }
  return exports;
}

function validateInputs(grid, field) {
  if (!grid || typeof grid !== 'object') {
    throw TypeError('traceProbes requires a grid object {nx, nz, step, x0, z0}');
  }
  const {nx, nz, step, x0, z0} = grid;
  if (!Number.isInteger(nx) || nx <= 0) throw RangeError(`Invalid grid.nx: ${nx}`);
  if (!Number.isInteger(nz) || nz <= 0) throw RangeError(`Invalid grid.nz: ${nz}`);
  if (typeof step !== 'number' || !Number.isFinite(step) || step <= 0) {
    throw RangeError(`Invalid grid.step: ${step}`);
  }
  if (x0 !== undefined && (typeof x0 !== 'number' || !Number.isFinite(x0))) {
    throw RangeError(`Invalid grid.x0: ${x0}`);
  }
  if (z0 !== undefined && (typeof z0 !== 'number' || !Number.isFinite(z0))) {
    throw RangeError(`Invalid grid.z0: ${z0}`);
  }
  const required = nx * nz * 4;
  if (!field || typeof field.length !== 'number' || field.length < required) {
    throw RangeError(`traceProbes field length ${field?.length ?? 0} is smaller than nx*nz*4 (${required})`);
  }
  return {nx, nz, step};
}

function finiteOrZero(v) {
  return Number.isFinite(v) ? v : 0;
}

/**
 * Trace 8-direction spatial probes across a 2D height/albedo grid out to 240 m.
 *
 * @param api renderLibrary(bytes, signatures) or WebAssembly.Instance.exports of main.kern
 * @param grid {{nx: number, nz: number, step: number, x0?: number, z0?: number}}
 * @param field Float32Array stride-4 [height, r, g, b] row-major (z * nx + x); height <= 0 is empty
 * @returns {Float32Array} cell-major, 8 directions, 5 floats per direction:
 *   [distanceMetres, absoluteRoofHeightMetres, linearR, linearG, linearB] (all 0 on miss)
 */
export function traceProbes(api, grid, field) {
  const exports = requireExports(api);
  const {nx, nz, step} = validateInputs(grid, field);

  const dirs = exports.probe_directions();
  const out = new Float32Array(nx * nz * dirs * FLOATS_PER_DIR);

  // Query direction steps, max step counts and per-step distances from Kern.
  const dirMaxSteps = new Uint32Array(dirs);
  const distTables = new Array(dirs);
  const dirStepX = new Int32Array(dirs);
  const dirStepZ = new Int32Array(dirs);

  let anyReach = false;
  for (let k = 0; k < dirs; k++) {
    const dx = exports.probe_dir_x(k);
    const dz = exports.probe_dir_z(k);
    dirStepX[k] = dx;
    dirStepZ[k] = dz;
    const gridLimit = dx === 0 ? nz - 1 : dz === 0 ? nx - 1 : Math.min(nx, nz) - 1;
    const maxSteps = Math.min(exports.probe_max_steps(k, step), gridLimit);
    dirMaxSteps[k] = maxSteps;
    if (maxSteps > 0) anyReach = true;
    const table = new Float32Array(maxSteps + 1);
    for (let s = 1; s <= maxSteps; s++) {
      table[s] = exports.probe_distance(k, step, s);
    }
    distTables[k] = table;
  }

  if (!anyReach) return out;

  const traceWindow = exports.probe_trace_window;
  const maxLine = Math.max(nx, nz);
  // Extra 3 guard words keep shifted 64-bit window reads in bounds and zero-padded.
  const fwdWords = new Uint32Array(((maxLine + 31) >>> 5) + 3);
  const revWords = new Uint32Array(((maxLine + 31) >>> 5) + 3);

  function findHit(words, startBit, limit, inside) {
    let state = inside;
    for (let base = 0; base < limit; base += 64) {
      const count = limit - base < 64 ? limit - base : 64;
      const bitPos = startBit + base;
      const w = bitPos >>> 5;
      const b = bitPos & 31;
      let lo;
      let hi;
      if (b === 0) {
        lo = words[w];
        hi = count > 32 ? words[w + 1] : 0;
      } else {
        const inv = 32 - b;
        lo = ((words[w] >>> b) | (words[w + 1] << inv)) >>> 0;
        hi = count > 32 ? (((words[w + 1] >>> b) | (words[w + 2] << inv)) >>> 0) : 0;
      }
      const r = traceWindow(lo, hi, count, state);
      if (r > 0) return base + r;
      state = r < 0 ? 1 : 0;
    }
    return 0;
  }

  function traceLine(startCell, cellStride, length, kFwd, kRev) {
    if (length <= 1) return;
    const maxFwd = dirMaxSteps[kFwd];
    const maxRev = dirMaxSteps[kRev];
    if (maxFwd === 0 && maxRev === 0) return;

    const wordCount = ((length + 31) >>> 5) + 3;
    fwdWords.fill(0, 0, wordCount);
    revWords.fill(0, 0, wordCount);

    let anyOccupied = false;
    for (let p = 0, cell = startCell; p < length; p++, cell += cellStride) {
      const h = field[cell * 4];
      if (h > 0 && h < Infinity) {
        anyOccupied = true;
        fwdWords[p >>> 5] |= 1 << (p & 31);
        const rp = length - 1 - p;
        revWords[rp >>> 5] |= 1 << (rp & 31);
      }
    }
    if (!anyOccupied) return;

    const fwdDist = distTables[kFwd];
    const revDist = distTables[kRev];
    const strideOut = dirs * FLOATS_PER_DIR;
    const fwdDirOff = kFwd * FLOATS_PER_DIR;
    const revDirOff = kRev * FLOATS_PER_DIR;

    for (let p = 0, cell = startCell; p < length; p++, cell += cellStride) {
      const inside = (fwdWords[p >>> 5] >>> (p & 31)) & 1;
      const cellOut = cell * strideOut;

      const availFwd = length - 1 - p;
      const limitFwd = availFwd < maxFwd ? availFwd : maxFwd;
      if (limitFwd > 0) {
        const hit = findHit(fwdWords, p + 1, limitFwd, inside);
        if (hit > 0) {
          const fOff = (cell + hit * cellStride) * 4;
          const oOff = cellOut + fwdDirOff;
          out[oOff] = fwdDist[hit];
          out[oOff + 1] = field[fOff];
          out[oOff + 2] = finiteOrZero(field[fOff + 1]);
          out[oOff + 3] = finiteOrZero(field[fOff + 2]);
          out[oOff + 4] = finiteOrZero(field[fOff + 3]);
        }
      }

      const limitRev = p < maxRev ? p : maxRev;
      if (limitRev > 0) {
        const rp = length - 1 - p;
        const hit = findHit(revWords, rp + 1, limitRev, inside);
        if (hit > 0) {
          const fOff = (cell - hit * cellStride) * 4;
          const oOff = cellOut + revDirOff;
          out[oOff] = revDist[hit];
          out[oOff + 1] = field[fOff];
          out[oOff + 2] = finiteOrZero(field[fOff + 1]);
          out[oOff + 3] = finiteOrZero(field[fOff + 2]);
          out[oOff + 4] = finiteOrZero(field[fOff + 3]);
        }
      }
    }
  }

  // Pair 0/4: (+1, 0) and (-1, 0) along rows.
  const stride0 = dirStepX[0] + dirStepZ[0] * nx;
  for (let z = 0; z < nz; z++) {
    traceLine(z * nx, stride0, nx, 0, 4);
  }

  // Pair 2/6: (0, +1) and (0, -1) along columns.
  const stride2 = dirStepX[2] + dirStepZ[2] * nx;
  for (let x = 0; x < nx; x++) {
    traceLine(x, stride2, nz, 2, 6);
  }

  // Pair 1/5: (+1, +1) and (-1, -1) along main diagonals.
  const stride1 = dirStepX[1] + dirStepZ[1] * nx;
  for (let x0 = 0; x0 < nx; x0++) {
    traceLine(x0, stride1, Math.min(nx - x0, nz), 1, 5);
  }
  for (let z0 = 1; z0 < nz; z0++) {
    traceLine(z0 * nx, stride1, Math.min(nx, nz - z0), 1, 5);
  }

  // Pair 3/7: (-1, +1) and (+1, -1) along anti-diagonals.
  const stride3 = dirStepX[3] + dirStepZ[3] * nx;
  for (let x0 = 0; x0 < nx; x0++) {
    traceLine(x0, stride3, Math.min(x0 + 1, nz), 3, 7);
  }
  for (let z0 = 1; z0 < nz; z0++) {
    traceLine(z0 * nx + (nx - 1), stride3, Math.min(nx, nz - z0), 3, 7);
  }

  return out;
}
