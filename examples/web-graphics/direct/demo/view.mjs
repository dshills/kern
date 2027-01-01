// The camera for a picture of any shape.
export const ease = t => t**3*(t*(6*t-15)+10);

// Taken apart, the parts reach 1.08 times the half width of a square picture
// at the widest point of their sway. Step back by up to a fifth to fit them in
// a narrow one. Kern draws its lines for this eye, so they keep their width.
// Apart runs from 0 to 1.
export function eyeFor({eye, target}, aspect, apart) {
  const narrow = Math.min(1,Math.max(0,(1.17-aspect)/.17));
  const back = 1+.2*narrow*ease(apart);
  return eye.map((x,i) => target[i]+(x-target[i])*back);
}

// Kern sizes its lines for a host that widens the view of a tall picture, as
// the Three.js host does. The direct projection has a fixed vertical angle.
export function cameraFor(camera, aspect, apart) {
  const fov = 2*Math.atan(Math.tan(camera.fov/2)/Math.min(1,aspect));
  return {...camera,eye:eyeFor(camera,aspect,apart),fov};
}
