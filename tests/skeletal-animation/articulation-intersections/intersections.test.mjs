import test from 'node:test';
import assert from 'node:assert/strict';
import {analyzeMesh, classifyTrianglePair, makeExactTriangle} from './intersect.mjs';
import {inspectArticulation} from './check.mjs';

test('exact triangle-triangle classifier distinguishes transverse, coplanar and boundary cases', () => {
  const base = makeExactTriangle([0, 0, 0], [1, 0, 0], [0, 1, 0]);

  const parallel = makeExactTriangle([0, 0, 0.25], [1, 0, 0.25], [0, 1, 0.25]);
  assert.equal(classifyTrianglePair(base, parallel), 'disjoint');

  const piercing = makeExactTriangle([0.25, 0.25, -0.5], [0.25, 0.25, 0.5], [0.75, 0.25, 0]);
  assert.equal(classifyTrianglePair(base, piercing), 'transverse_interior');

  // Edge-edge crossing on z=0 where interiors stay on opposite sides of z=0.
  const plusZ = makeExactTriangle([0, 0, 0], [1, 0, 0], [0.5, 0, 1]);
  const minusZ = makeExactTriangle([0.5, -0.5, 0], [0.5, 0.5, 0], [0.5, 0, -1]);
  assert.equal(classifyTrianglePair(plusZ, minusZ), 'boundary_point');

  // Single vertex resting on the interior of the other face without penetrating.
  const vertexTouch = makeExactTriangle([0.25, 0.25, 0], [0.25, 0.25, 1], [0.5, 0.25, 1]);
  assert.equal(classifyTrianglePair(base, vertexTouch), 'boundary_point');

  // Edge resting along the face interior without crossing to the negative side.
  const edgeRest = makeExactTriangle([0.1, 0.1, 0], [0.4, 0.1, 0], [0.25, 0.1, 1]);
  assert.equal(classifyTrianglePair(base, edgeRest), 'boundary_segment');

  // Coplanar positive-area overlap vs coplanar boundary-only contact.
  const coplanarOverlap = makeExactTriangle([0.25, 0.25, 0], [1.25, 0.25, 0], [0.25, 1.25, 0]);
  assert.equal(classifyTrianglePair(base, coplanarOverlap), 'coplanar_interior');

  const coplanarEdgeTouch = makeExactTriangle([0, 0, 0], [0, 1, 0], [-1, 0, 0]);
  assert.equal(classifyTrianglePair(base, coplanarEdgeTouch), 'coplanar_boundary');

  const coplanarDisjoint = makeExactTriangle([2, 0, 0], [3, 0, 0], [2, 1, 0]);
  assert.equal(classifyTrianglePair(base, coplanarDisjoint), 'disjoint');

  const degenerate = makeExactTriangle([0, 0, 0], [1, 0, 0], [2, 0, 0]);
  assert.equal(classifyTrianglePair(base, degenerate), 'degenerate');
});

test('articulation sleeve nonadjacent triangle intersections across four poses', () => {
  const result = inspectArticulation();
  assert.equal(result.vertices, 1634);
  assert.equal(result.weldedVertices, 1570);
  assert.equal(result.triangles, 3136);

  // Without welding the duplicated end-cap rim vertices, the 64 cap triangles
  // touch their neighboring side triangles along 64 rim edges and 256 rim corners.
  assert.deepEqual(result.bindRawUnwelded, {
    closedIntersections: 320,
    transverseInterior: 0,
    boundarySegment: 64,
    boundaryPoint: 256,
  });

  const byPose = Object.fromEntries(result.poses.map(p => [p.pose, p]));

  for (const pose of result.poses) {
    assert.equal(pose.nonadjacentPairs, 4896192, `${pose.pose}: unexpected nonadjacent pair count`);
    assert.equal(pose.maxWeldedGap, 0, `${pose.pose}: welded end-cap vertices separated`);
    assert.equal(pose.degenerateTriangles, 0, `${pose.pose}: degenerate triangle found`);
  }

  for (const label of ['0deg', '45deg', '90deg', '0deg-cycled']) {
    const p = byPose[label];
    assert.equal(p.closedIntersections, 0, `${label}: unexpected closed intersection`);
    assert.equal(p.transverseInterior, 0, `${label}: unexpected transverse intersection`);
    assert.equal(p.loopsSelfCrossings, 0, `${label}: loops.mjs detected unexpected crossing`);
    assert.equal(p.oneSharedVertexPiercings, 0, `${label}: unexpected cusp piercing`);
    assert.equal(p.flippedTriangles, 0, `${label}: unexpected inverted triangle`);
    assert.ok(p.minNonadjacentDistance > 0, `${label}: non-positive clearance`);
  }

  // Clearance narrows monotonically as the elbow bends up to 90°.
  assert.ok(byPose['0deg'].minNonadjacentDistance > byPose['45deg'].minNonadjacentDistance);
  assert.ok(byPose['45deg'].minNonadjacentDistance > byPose['90deg'].minNonadjacentDistance);
  assert.ok(Math.abs(byPose['90deg'].minNonadjacentDistance - 0.006739) < 1e-4);
  assert.equal(byPose['0deg-cycled'].maxBindDiff, 0);

  // At 135° the inner crease both folds over locally and intersects nonadjacent walls.
  const folded = byPose['135deg'];
  assert.equal(folded.closedIntersections, 92);
  assert.equal(folded.transverseInterior, 90);
  assert.equal(folded.boundaryPoint, 2);
  assert.equal(folded.boundarySegment, 0);
  assert.equal(folded.coplanarInterior, 0);
  assert.equal(folded.coplanarBoundary, 0);
  assert.equal(folded.loopsSelfCrossings, 91);
  assert.equal(folded.uniqueIntersectingTriangles, 92);
  assert.equal(folded.oneSharedVertexPiercings, 2);
  assert.equal(folded.flippedTriangles, 39);
  assert.deepEqual(folded.flippedBands, {23: 19, 24: 20});
  assert.equal(folded.minNonadjacentDistance, 0);
  assert.equal(folded.region.capPairs, 0);
  assert.deepEqual(folded.region.stationBands, [
    15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32,
  ]);
  assert.deepEqual(folded.region.azimuthIndices, [0, 1, 2, 3, 4, 5, 6, 26, 27, 28, 29, 30, 31]);

  // Positive control on the clean 90° mesh: pushing one inner-crease vertex
  // across the opposite side of the notch must trigger nonadjacent intersections.
  const pushed90 = result.snapshots['90deg'].slice();
  const innerCreaseVertex = 23 * 32 + 0; // station j=23, azimuth i=0
  pushed90[innerCreaseVertex * 6] += 0.12;
  pushed90[innerCreaseVertex * 6 + 1] += 0.12;
  const control = analyzeMesh(pushed90, result.indices, result.group, {computeDistance: false});
  assert.ok(control.counts.transverse_interior > 0, 'pushed 90° crease vertex went undetected');
});
