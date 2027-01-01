// Measures nonadjacent triangle-triangle intersections on the actual release
// wasm32 articulation sleeve across its four poses (0°, 45°, 90°, 135°) plus
// the cycled return to 0°.
//
//     node tests/skeletal-animation/articulation-intersections/check.mjs
//     KERN="$(command -v kern)" node tests/skeletal-animation/articulation-intersections/check.mjs

import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';
import {pick} from '../../../examples/web-graphics/direct/pick.mjs';
import {selfCrossings} from '../shoulder/loops.mjs';
import {analyzeMesh, identityGroup, weldByPosition} from './intersect.mjs';

const SIDES = 32;
const SIDE_TRIANGLES = 48 * SIDES * 2; // 3072 side triangles; 3072..3135 are end caps.

function summarizeRegion(report, indices, vertices) {
  if (report.intersections.length === 0) return null;
  const bands = new Set();
  const azimuths = new Set();
  let capPairs = 0;
  let minX = Infinity, maxX = -Infinity;
  let minY = Infinity, maxY = -Infinity;
  let minZ = Infinity, maxZ = -Infinity;
  for (const {a, b} of report.intersections) {
    if (a >= SIDE_TRIANGLES || b >= SIDE_TRIANGLES) capPairs++;
    for (const tri of [a, b]) {
      if (tri < SIDE_TRIANGLES) bands.add(Math.floor(tri / (SIDES * 2)));
      for (let corner = 0; corner < 3; corner++) {
        const vi = indices[tri * 3 + corner];
        if (vi < 49 * SIDES) azimuths.add(vi % SIDES);
        const k = vi * 6;
        minX = Math.min(minX, vertices[k]); maxX = Math.max(maxX, vertices[k]);
        minY = Math.min(minY, vertices[k + 1]); maxY = Math.max(maxY, vertices[k + 1]);
        minZ = Math.min(minZ, vertices[k + 2]); maxZ = Math.max(maxZ, vertices[k + 2]);
      }
    }
  }
  return {
    capPairs,
    stationBands: [...bands].sort((a, b) => a - b),
    azimuthIndices: [...azimuths].sort((a, b) => a - b),
    bbox: {
      x: [+minX.toFixed(6), +maxX.toFixed(6)],
      y: [+minY.toFixed(6), +maxY.toFixed(6)],
      z: [+minZ.toFixed(6), +maxZ.toFixed(6)],
    },
  };
}

export function inspectArticulation({kernPath = process.env.KERN} = {}) {
  const root = resolve(import.meta.dirname, '../../..');
  const scratch = mkdtempSync(join(tmpdir(), 'articulation-intersections-'));
  try {
    const kern = kernPath ? resolve(kernPath) : join(scratch, 'kern');
    if (!kernPath) {
      execFileSync('go', ['build', '-o', kern, './cmd/kern'], {cwd: root, stdio: ['ignore', 'ignore', 'inherit']});
    }
    const wasm = join(scratch, 'scene.wasm');
    execFileSync(kern, ['build', '--opt=release', '--target=wasm32', '-o', wasm], {
      cwd: join(root, 'examples/web-graphics/articulation'),
      env: {...process.env, KERN_ROOT: root},
      stdio: ['ignore', 'ignore', 'inherit'],
    });
    const session = openScene(readFileSync(wasm));
    try {
      const width = 1200, height = 780;
      const step = hit => {
        const frame = session.step({width, height, delta: 0, pick: hit});
        frame.commit();
        return frame.bytes;
      };
      step();
      const {registry} = session;
      const sleeve = () => registry.objects.get(4);
      const bindVertices = sleeve().vertices.slice();
      const indices = sleeve().indices.slice();
      const {group, uniqueCount} = weldByPosition(bindVertices);
      const triangles = [];
      for (let i = 0; i < indices.length; i += 3) {
        triangles.push({v: [indices[i], indices[i + 1], indices[i + 2]]});
      }
      const hit = pick(registry, width, height, 0.39, -0.22);
      assert.equal(hit.id, 5, 'initial pick must hit the articulation sleeve (node 5)');

      // Measure raw (unwelded) bind-pose adjacency to document end-cap rim duplication.
      const bindRaw = analyzeMesh(bindVertices, indices, identityGroup(bindVertices.length / 6), {computeDistance: false});

      const poses = [];
      const snapshots = {};
      for (const label of ['0deg', '45deg', '90deg', '135deg', '0deg-cycled']) {
        if (label !== '0deg') step(hit);
        const {vertices, indices: now} = sleeve();
        assert.deepEqual(now, indices, `${label}: triangle index topology changed`);
        const report = analyzeMesh(vertices, indices, group, {computeDistance: true});
        const loopsCrossings = selfCrossings(triangles, vertices, group);
        const flippedBands = {};
        for (const t of report.flippedTriangles) {
          const band = t < SIDE_TRIANGLES ? Math.floor(t / (SIDES * 2)) : 'cap';
          flippedBands[band] = (flippedBands[band] || 0) + 1;
        }
        let maxBindDiff = null;
        if (label === '0deg-cycled') {
          maxBindDiff = 0;
          for (let i = 0; i < bindVertices.length; i++) {
            maxBindDiff = Math.max(maxBindDiff, Math.abs(vertices[i] - bindVertices[i]));
          }
        }
        if (label === '90deg' || label === '135deg') snapshots[label] = vertices.slice();
        poses.push({
          pose: label,
          nonadjacentPairs: report.nonadjacentPairs,
          aabbOverlaps: report.aabbOverlaps,
          closedIntersections: report.closedIntersections,
          transverseInterior: report.counts.transverse_interior,
          coplanarInterior: report.counts.coplanar_interior,
          coplanarBoundary: report.counts.coplanar_boundary,
          boundarySegment: report.counts.boundary_segment,
          boundaryPoint: report.counts.boundary_point,
          loopsSelfCrossings: loopsCrossings,
          uniqueIntersectingTriangles: report.involvedTriangles.length,
          oneSharedVertexPiercings: report.oneSharedPiercings.length,
          degenerateTriangles: report.degenerateTriangles,
          flippedTriangles: report.flippedTriangles.length,
          flippedBands,
          maxWeldedGap: report.maxWeldedGap,
          minNonadjacentDistance: +report.minNonadjacentDistance.toFixed(6),
          minNonadjacentPair: report.minNonadjacentPair,
          region: summarizeRegion(report, indices, vertices),
          maxBindDiff,
          intersections: report.intersections,
          oneSharedPiercings: report.oneSharedPiercings,
        });
      }

      return {
        compiler: kernPath ? kern : 'go-seed (./cmd/kern)',
        vertices: bindVertices.length / 6,
        weldedVertices: uniqueCount,
        triangles: indices.length / 3,
        bindRawUnwelded: {
          closedIntersections: bindRaw.closedIntersections,
          transverseInterior: bindRaw.counts.transverse_interior,
          boundarySegment: bindRaw.counts.boundary_segment,
          boundaryPoint: bindRaw.counts.boundary_point,
        },
        poses,
        indices,
        group,
        snapshots,
      };
    } finally {
      session.dispose();
    }
  } finally {
    rmSync(scratch, {recursive: true, force: true});
  }
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  const result = inspectArticulation();
  const table = result.poses.map(p => ({
    pose: p.pose,
    closed: p.closedIntersections,
    transverse: p.transverseInterior,
    boundary_pt: p.boundaryPoint,
    coplanar: p.coplanarInterior + p.coplanarBoundary,
    loops_mjs: p.loopsSelfCrossings,
    unique_tris: p.uniqueIntersectingTriangles,
    one_shared: p.oneSharedVertexPiercings,
    flipped: p.flippedTriangles,
    min_dist: p.minNonadjacentDistance,
  }));
  console.log(`Articulation sleeve (${result.vertices} raw -> ${result.weldedVertices} welded vertices, ${result.triangles} triangles, compiler: ${result.compiler})`);
  console.log('Unwelded 0deg end-cap rim contacts:', result.bindRawUnwelded);
  console.table(table);
  for (const p of result.poses) {
    if (p.region) {
      console.log(`${p.pose} intersection localization:`, p.region);
      console.log(`${p.pose} flipped bands:`, p.flippedBands);
      console.log(`${p.pose} boundary-point pairs:`, p.intersections.filter(x => x.kind === 'boundary_point'));
      console.log(`${p.pose} 1-shared-vertex cusp piercings:`, p.oneSharedPiercings);
    }
  }
}
