// Sample the highest triangle at each probe, in world metres. Vertical faces
// have zero projected area. color(vertex) supplies a linear RGB reflectance.
export function roofField({nx, nz, step, x0, z0}, geometry, color) {
  if (![nx, nz].every(n => Number.isInteger(n) && n > 0) ||
      ![x0, z0, step].every(Number.isFinite) || step <= 0) throw RangeError('Invalid probe grid');
  const field = new Float32Array(nx * nz * 4);
  const p = geometry.attributes.position;
  const index = geometry.index.array;
  for (let i = 0; i < index.length; i += 3) {
    const a = index[i], b = index[i + 1], c = index[i + 2];
    const ax = (p.getX(a) - x0) / step, az = (p.getZ(a) - z0) / step;
    const bx = (p.getX(b) - x0) / step, bz = (p.getZ(b) - z0) / step;
    const cx = (p.getX(c) - x0) / step, cz = (p.getZ(c) - z0) / step;
    const det = (bx - ax) * (cz - az) - (bz - az) * (cx - ax);
    if (Math.abs(det) < 1e-9) continue;
    const left = Math.max(0, Math.ceil(Math.min(ax, bx, cx)));
    const right = Math.min(nx - 1, Math.floor(Math.max(ax, bx, cx)));
    const top = Math.max(0, Math.ceil(Math.min(az, bz, cz)));
    const bottom = Math.min(nz - 1, Math.floor(Math.max(az, bz, cz)));
    for (let z = top; z <= bottom; z++) {
      for (let x = left; x <= right; x++) {
        const u = ((x - ax) * (cz - az) - (z - az) * (cx - ax)) / det;
        const v = ((z - az) * (bx - ax) - (x - ax) * (bz - az)) / det;
        if (u < -1e-6 || v < -1e-6 || u + v > 1.000001) continue;
        const height = (1 - u - v) * p.getY(a) + u * p.getY(b) + v * p.getY(c);
        const at = (z * nx + x) * 4;
        if (height <= field[at]) continue;
        field[at] = height;
        field.set(color(a), at + 1);
      }
    }
  }
  return field;
}

// One RGBA8 volume fits the fallback sampler budget. Repeat sector zero at
// both seams so hardware interpolates across north without mixing the bands.
export function packProbes({nx, nz}, samples, diffuse, reflected) {
  const cells = nx * nz;
  const data = new Uint8ClampedArray(cells * 18 * 4);
  let hits = 0;
  for (let k = 0; k <= 8; k++) {
    for (let i = 0; i < cells; i++) {
      const ray = i * 8 + k % 8;
      const d = (k * cells + i) * 4, r = d + 9 * cells * 4;
      for (let channel = 0; channel < 3; channel++) {
        data[d + channel] = diffuse[ray * 3 + channel] * 127;
        data[r + channel] = reflected[ray * 4 + channel] * 255;
      }
      data[d + 3] = samples[ray * 5];
      data[r + 3] = reflected[ray * 4 + 3];
      if (k < 8 && data[d + 3]) hits++;
    }
  }
  return {bytes: new Uint8Array(data.buffer), hits};
}
