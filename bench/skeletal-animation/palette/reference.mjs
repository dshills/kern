// Shared wire budgets and independent pose reference for both benchmarks.
import assert from 'node:assert/strict';

const VERTS = 20000, INDICES = 118206, JOINTS = 64;
const GEOM_PAYLOAD = VERTS*24 + INDICES*4;
const SKIN_PAYLOAD = VERTS*24;
const PALETTE_PAYLOAD = JOINTS*48;
const RETAINED_LIMIT = 64*1024*1024;
const TOL = 1e-5;

const spec = {
  v1: {
    setupBytes: count => 104 + count*(24 + GEOM_PAYLOAD + 28),
    updateBytes: count => 16 + count*(24 + GEOM_PAYLOAD),
    retainedBytes: count => count*GEOM_PAYLOAD,
  },
  pal1: {
    setupBytes: count => 16 + 52 + 36 + (24 + GEOM_PAYLOAD) + (36 + SKIN_PAYLOAD) +
      count*(20 + (32 + PALETTE_PAYLOAD) + 32),
    updateBytes: count => 16 + count*(20 + PALETTE_PAYLOAD),
    retainedBytes: count => GEOM_PAYLOAD + SKIN_PAYLOAD + count*PALETTE_PAYLOAD,
  },
};
const capacity = (mode, count) => Math.max(spec[mode].setupBytes(count), spec[mode].updateBytes(count)) + 1024;

// Independent planar forward kinematics. The k-th pivot is the sum of
// rotated unit links preceding it. Rotate the rest offset about that pivot.
function analyticLinks(tick, actor) {
  const phase = (tick+actor*29)%240;
  const angle = 2*Math.atan(0.0125)*Math.min(phase,240-phase)/120;
  let x=0, z=0;
  return Array.from({length:JOINTS}, (_,j) => {
    x += Math.cos(angle*j)/32;
    z -= Math.sin(angle*j)/32;
    return {x,z,c:Math.cos(angle*(j+1)),s:Math.sin(angle*(j+1))};
  });
}

function checkGridIndices(indices) {
  assert.equal(indices.length, INDICES);
  for (let i=0; i<INDICES; i++) {
    const cell = Math.floor(i/6);
    assert.equal(indices[i], cell+Math.floor(cell/199)+[0,1,201,0,201,200][i%6]);
  }
}

function verifyDeformed(vertices, tick, actor) {
  assert.equal(vertices.length, VERTS*6);
  const links = analyticLinks(tick, actor);
  const min = [Infinity,Infinity,Infinity], max = [-Infinity,-Infinity,-Infinity];
  let maxPos = 0, maxNorm = 0;
  for (let col=0; col<200; col++) {
    let px=0, pz=0, nx=0, nz=0;
    for (const [k,w] of [1/8,3/8,3/8,1/8].entries()) {
      const j = Math.floor(col*61/200)+k, link = links[j];
      const dx = col/100 - (j+1)/32;
      px += w*(link.x+dx*link.c);
      pz += w*(link.z-dx*link.s);
      nx += w*link.s;
      nz += w*link.c;
    }
    const norm = Math.hypot(nx,nz);
    const expN = [nx/norm, 0, nz/norm];
    for (let row=0; row<100; row++) {
      const start = (row*200+col)*6;
      const expP = [px, row/100, pz];
      for (let i=0; i<3; i++) {
        min[i] = Math.min(min[i],vertices[start+i]);
        max[i] = Math.max(max[i],vertices[start+i]);
        const dp = Math.abs(vertices[start+i]-expP[i]);
        const dn = Math.abs(vertices[start+3+i]-expN[i]);
        assert.ok(dp < TOL, 'incorrect position '+(start+i)+' tick '+tick);
        assert.ok(dn < TOL, 'incorrect normal '+(start+3+i)+' tick '+tick);
        if (dp > maxPos) maxPos = dp;
        if (dn > maxNorm) maxNorm = dn;
      }
    }
  }
  return {maxPos, maxNorm, box:{min,max}};
}

// Reconstruct model-space deformed vertices from committed PAL1 registry state
// using the PAL1 3x4 row-dot and linear-blend specification.
function deformFromPal1(geom, skin, palette) {
  const {vertices} = geom, {joints,weights} = skin, {rows} = palette;
  const out = new Float32Array(VERTS*6);
  for (let v=0; v<VERTS; v++) {
    const vi = v*6, ii = v*4;
    const vx = vertices[vi], vy = vertices[vi+1], vz = vertices[vi+2];
    const vnx = vertices[vi+3], vny = vertices[vi+4], vnz = vertices[vi+5];
    let px=0, py=0, pz=0, nx=0, ny=0, nz=0;
    for (let k=0; k<4; k++) {
      const w = weights[ii+k];
      if (!w) continue;
      const r = joints[ii+k]*12;
      px += w*(rows[r]*vx + rows[r+1]*vy + rows[r+2]*vz + rows[r+3]);
      py += w*(rows[r+4]*vx + rows[r+5]*vy + rows[r+6]*vz + rows[r+7]);
      pz += w*(rows[r+8]*vx + rows[r+9]*vy + rows[r+10]*vz + rows[r+11]);
      nx += w*(rows[r]*vnx + rows[r+1]*vny + rows[r+2]*vnz);
      ny += w*(rows[r+4]*vnx + rows[r+5]*vny + rows[r+6]*vnz);
      nz += w*(rows[r+8]*vnx + rows[r+9]*vny + rows[r+10]*vnz);
    }
    const len = Math.hypot(nx,ny,nz);
    out[vi] = px; out[vi+1] = py; out[vi+2] = pz;
    out[vi+3] = nx/len; out[vi+4] = ny/len; out[vi+5] = nz/len;
  }
  return out;
}

export {VERTS, JOINTS, RETAINED_LIMIT, TOL, spec, capacity, analyticLinks, checkGridIndices, verifyDeformed, deformFromPal1, INDICES};
