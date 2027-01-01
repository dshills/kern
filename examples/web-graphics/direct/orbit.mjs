// Optional orbit and zoom input for a directly rendered scene. Speeds, limits
// and gestures follow the OrbitControls setup in scene-host.mjs, without Three.
const SLOP = 4; // CSS pixels a tap may wander, as in the standard host
const POLE = 1e-6; // radians kept between the eye and the vertical axis
// An eye on its target has no direction, and the scene input must fit in f32.
const NEAREST = 1e-6, FARTHEST = 1e30;
const clamp = (x, low, high) => Math.max(low, Math.min(high, x));

function checkLimits({minDistance = 0, maxDistance = Infinity, maxPolarAngle = Math.PI}) {
  if (!(minDistance >= 0 && minDistance <= maxDistance && minDistance <= FARTHEST && maxDistance >= NEAREST)) {
    throw Error('Invalid orbit distance');
  }
  if (!(maxPolarAngle > 0 && maxPolarAngle <= Math.PI)) throw Error('Invalid orbit polar angle');
  return {minDistance, maxDistance, maxPolarAngle};
}

// Turns an eye around its target and scales the distance between them. Theta
// grows around +Y, phi grows from the pole above the target. Returns the same
// eye if nothing moves, so that an untouched camera stays exact.
export function orbitEye(eye, target, {theta = 0, phi = 0, scale = 1} = {}, options = {}) {
  const {minDistance, maxDistance, maxPolarAngle} = checkLimits(options);
  const [x, y, z] = eye.map((v, i) => v - target[i]);
  const distance = Math.hypot(x, y, z), polar = Math.atan2(Math.hypot(x, z), y);
  const radius = clamp(distance*scale, Math.max(minDistance, NEAREST), Math.min(maxDistance, FARTHEST));
  const tilt = clamp(polar + phi, POLE, Math.max(POLE, Math.min(maxPolarAngle, Math.PI - POLE)));
  if (!theta && radius === distance && tilt === polar) return eye;
  const turn = Math.atan2(x, z) + theta, across = radius*Math.sin(tilt);
  return [target[0] + across*Math.sin(turn), target[1] + radius*Math.cos(tilt), target[2] + across*Math.cos(turn)];
}

export function createOrbit(canvas, {
  onChange = () => {}, onTap = () => {}, resetButton, ...options
} = {}) {
  const limits = checkLimits(options);
  const lifetime = new AbortController(), pointers = new Map();
  let record, eye, target, home; // the last camera record and the pose it set
  let events, touchAction, base, moved, control = false;

  function move(change) {
    if (!eye) return;
    const next = orbitEye(eye, target, change, limits);
    if (next.every((v, i) => v === eye[i])) return;
    eye = next;
    onChange();
  }
  // One pointer turns and two touches zoom. Measure from here after a finger
  // is added or lifted, so that the view does not jump.
  function rebase() {
    const [a, b] = pointers.values();
    base = b ? {span:Math.hypot(a.x - b.x, a.y - b.y)} : a && {...a};
  }
  function release() {
    const ids = [...pointers.keys()];
    pointers.clear();
    for (const id of ids) if (canvas.hasPointerCapture(id)) canvas.releasePointerCapture(id);
  }
  function down(e) {
    const touch = e.pointerType === 'touch';
    if (pointers.size ? !touch || !pointers.values().next().value.touch : !touch && e.button !== 0) return;
    canvas.setPointerCapture(e.pointerId);
    moved = pointers.size > 0 || !e.isPrimary;
    // The standard host reserves these for panning, which it turns off.
    const still = !touch && (e.ctrlKey || e.metaKey || e.shiftKey);
    pointers.set(e.pointerId, {x:e.clientX, y:e.clientY, touch, still});
    rebase();
  }
  function track(e) {
    const p = pointers.get(e.pointerId);
    if (!p) return;
    p.x = e.clientX;
    p.y = e.clientY;
    if (pointers.size === 1) {
      const dx = p.x - base.x, dy = p.y - base.y;
      // A wandering tap must not turn the view it is about to pick from. A
      // drag makes up for the held distance as soon as it passes the limit.
      if (!moved && Math.hypot(dx, dy) <= SLOP) return;
      moved = true;
      rebase();
      const speed = 2*Math.PI/canvas.clientHeight; // yes, height for both
      if (!p.still && canvas.clientHeight) move({theta:-dx*speed, phi:-dy*speed});
    } else if (pointers.size === 2) {
      const {span} = base;
      rebase();
      if (span && base.span) move({scale:span/base.span});
    }
  }
  function up(e) {
    if (!pointers.has(e.pointerId)) return;
    track(e);
    // A change callback may have reset or disposed the orbit.
    if (!pointers.delete(e.pointerId)) return;
    rebase();
    if (moved) return;
    const rect = canvas.getBoundingClientRect();
    onTap(2*(e.clientX - rect.left)/rect.width - 1, 1 - 2*(e.clientY - rect.top)/rect.height);
  }
  function cancel(e) { if (pointers.delete(e.pointerId)) rebase(); }
  function wheel(e) {
    e.preventDefault();
    if (pointers.size) return;
    // Browsers report a trackpad pinch as a wheel with a Control key that
    // nobody pressed, in much smaller steps.
    const unit = [1, 16, 100][e.deltaMode] * (e.ctrlKey && !control ? 10 : 1);
    move({scale:0.95**(-e.deltaY*unit/100)});
  }
  function disconnect() {
    if (!events) return;
    events.abort();
    events = undefined;
    release();
    control = false;
    canvas.style.touchAction = touchAction;
  }
  // Moves the input to another canvas and keeps the view, for a renderer that
  // replaces a lost one.
  function connect(next) {
    if (lifetime.signal.aborted) throw Error('Disposed orbit');
    disconnect();
    canvas = next;
    events = new AbortController();
    const {signal} = events, page = canvas.ownerDocument;
    canvas.addEventListener('pointerdown', down, {signal});
    canvas.addEventListener('pointermove', track, {signal});
    canvas.addEventListener('pointerup', up, {signal});
    canvas.addEventListener('pointercancel', cancel, {signal});
    canvas.addEventListener('lostpointercapture', cancel, {signal});
    canvas.addEventListener('contextmenu', e => e.preventDefault(), {signal});
    canvas.addEventListener('wheel', wheel, {signal, passive:false});
    for (const type of ['keydown', 'keyup']) {
      page.addEventListener(type, e => { if (e.key === 'Control') control = type === 'keydown'; }, {signal, capture:true});
    }
    page.defaultView.addEventListener('blur', () => { control = false; }, {signal});
    touchAction = canvas.style.touchAction;
    canvas.style.touchAction = 'none'; // or the browser scrolls and cancels
  }
  // Returns to the last camera the scene set, and ends a drag in progress.
  function reset() {
    if (lifetime.signal.aborted) return;
    release();
    if (!eye || eye.every((v, i) => v === home[i])) return;
    eye = home;
    onChange();
  }
  // The committed scene, seen from here. A new camera record moves the view
  // and the reset position, even if it repeats the previous values.
  function view({objects, environment, camera}) {
    if (camera && camera !== record) {
      record = camera;
      target = [...camera.target];
      eye = home = orbitEye([...camera.eye], target, {}, limits);
    }
    return {objects, environment, camera:camera && {...camera, eye, target}};
  }

  connect(canvas);
  resetButton?.addEventListener('click', reset, {signal:lifetime.signal});
  return {
    view, connect, reset,
    get eye() { return eye && [...eye]; },
    get target() { return target && [...target]; },
    dispose() {
      disconnect();
      lifetime.abort();
    },
  };
}
