// The camera and picks for both builds of Wildlife.
//
// Kern moves its camera only while the doe walks, and palettePlayer draws with
// that camera. An orbit must also work while she listens or the page is paused,
// so the page keeps its view relative to the doe and adds her position here.
import {project} from '../frame.mjs';
import {checkPaletteViews} from '../palette-preflight.mjs';
import {pick} from '../pick.mjs';

const ACTOR = 1; // The group of wildlife/main.kern that carries the doe.
const isDoe = id => id >= 30 && id < 35; // Its five meshes.
const shift = (v, by) => v.map((x,i) => x+by[i]);

// A camera near the doe, moved to where she stands. A tall picture gets a wider
// vertical angle, as in the standard host, or it would cut her off.
export function cameraAt(near, doe, aspect) {
  return {...near, eye:shift(near.eye,doe), target:shift(near.target,doe),
    fov:2*Math.atan(Math.tan(near.fov/2)/Math.min(1,aspect))};
}

// Where the doe stands in a directFrame.
export const doeIn = ({draws}) => draws.find(d => isDoe(d.node.id)).world.slice(12,15);

// The same frame through another camera, which it then names. Shadows cover the whole scene and do
// not depend on the view. PAL1 numbers were checked for the old camera only.
export function seenFrom(frame, camera, aspect, backend) {
  const viewProjection = project(camera,aspect,backend);
  const posed = frame.draws.filter(d => d.node.op === 20);
  if (posed.length) checkPaletteViews(posed,viewProjection,frame.shadow);
  return {...frame,camera,eye:camera.eye,viewProjection};
}

// Picks from a frame on show, since a player keeps its registry private. The
// draws hold the registry's own records, and the doe's group only moves her.
export function pickFrame({draws,camera}, width, height, x, y) {
  const objects = new Map([[ACTOR,{op:1,id:ACTOR,parent:0,
    transform:{translation:doeIn({draws}),rotation:[0,0,0,1],scale:[1,1,1]}}]]);
  for (const {node,geometry,skin,palette} of draws) {
    for (const r of [geometry,skin,palette,node]) if (r) objects.set(r.id,r);
  }
  return pick({objects,camera},width,height,x,y);
}
