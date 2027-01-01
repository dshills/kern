// Runs inside the page. bench.mjs passes these functions as text, so they use
// nothing from outside.

// Before the page's own scripts: count the textures that are really allocated.
// This asks the graphics API and not Three.js. Renderbuffers and buffers are
// left out.
export function trackTextures() {
  const live = new Map(); // texture to {bytes, owner}
  window.textures = () => {
    let bytes = 0;
    for (const t of live.values()) bytes += t.bytes;
    return {count: live.size, bytes};
  };
  // Report a gap in this count, and never throw into Three.js.
  function add(texture, owner, width, height, layers, levels, samples, texel, format) {
    if (!texel) window.unknownTextures = format;
    let bytes = 0;
    for (let i = 0; i < levels; i++) bytes += Math.max(1, width >> i) * Math.max(1, height >> i) * layers * samples * texel;
    live.set(texture, {bytes, owner});
  }
  const drop = owner => { for (const [t, {owner: o}] of live) if (o === owner) live.delete(t); };
  if (window.GPUDevice) {
    const sizes = {rgba16float: 8, rg16float: 4, rgba8unorm: 4, 'rgba8unorm-srgb': 4, bgra8unorm: 4, depth24plus: 4, depth32float: 4, 'depth24plus-stencil8': 4};
    const {createTexture, destroy} = GPUDevice.prototype, destroyTexture = GPUTexture.prototype.destroy;
    GPUDevice.prototype.createTexture = function(...args) {
      const t = createTexture.apply(this, args);
      add(t, this, t.width, t.height, t.depthOrArrayLayers, t.mipLevelCount, t.sampleCount, sizes[t.format], t.format);
      return t;
    };
    GPUTexture.prototype.destroy = function() { live.delete(this); return destroyTexture.call(this); };
    GPUDevice.prototype.destroy = function() { drop(this); return destroy.call(this); };
  }
  const gl = WebGL2RenderingContext.prototype, {texStorage2D, deleteTexture} = gl;
  gl.texStorage2D = function(target, levels, format, width, height) {
    const sizes = {[this.RGBA16F]: 8, [this.RG16F]: 4, [this.RGBA8]: 4, [this.SRGB8_ALPHA8]: 4, [this.DEPTH_COMPONENT24]: 4, [this.DEPTH24_STENCIL8]: 4, [this.DEPTH_COMPONENT32F]: 4, [this.DEPTH_COMPONENT16]: 2};
    const cube = target === this.TEXTURE_CUBE_MAP;
    const texture = this.getParameter(cube ? this.TEXTURE_BINDING_CUBE_MAP : this.TEXTURE_BINDING_2D);
    add(texture, this, width, height, cube ? 6 : 1, levels, 1, sizes[format], format);
    return texStorage2D.call(this, target, levels, format, width, height);
  };
  gl.deleteTexture = function(texture) { live.delete(texture); return deleteTexture.call(this, texture); };
  // Allocations that this does not know must not pass unseen.
  for (const name of ['texImage2D', 'texImage3D', 'texStorage3D']) {
    const own = gl[name];
    gl[name] = function(...args) { if (args.length > 6 && args.at(-1) !== null || name !== 'texImage2D') window.unknownTextures = name; return own.apply(this, args); };
  }
}

// After the scene has started and paused: pictures of the same states in every
// mode. Each is the first frame after a change, or a stale binding would hide.
export function installChecks() {
  const ENVIRONMENT = 17, REMOVE = 11;
  const {view} = host, maps = [];
  const ownApply = view.apply;
  view.apply = records => {
    for (const r of records) if (r.op === ENVIRONMENT) maps.push(r);
    return ownApply(records);
  };
  function pixels() { // only in the task that drew them
    const {domElement: canvas} = host.renderer();
    const c = new OffscreenCanvas(canvas.width, canvas.height).getContext('2d', {willReadFrequently: true});
    c.drawImage(canvas, 0, 0);
    const {data} = c.getImageData(0, 0, canvas.width, canvas.height);
    let text = '';
    for (let i = 0; i < data.length; i += 0x8000) text += String.fromCharCode(...data.subarray(i, i + 0x8000));
    return btoa(text);
  }
  // Within one task, every look at a canvas can return the same picture.
  const frame = () => new Promise(requestAnimationFrame);
  async function draw(change) {
    await frame();
    change?.();
    const renderer = host.renderer(), {render} = renderer.info, before = render.drawCalls;
    renderer.render(view.scene, view.camera);
    return {draws: render.drawCalls - before, pixels: pixels(), held: view.reuse?.(), textures: textures()};
  }
  const pictures = {};
  // A palette as a user changes it: the next frame of the host itself.
  let hooked;
  function hook() {
    const renderer = host.renderer(), ownRender = renderer.render;
    let inside = false;
    renderer.render = (...args) => {
      if (inside) return ownRender.apply(renderer, args);
      inside = true;
      const {render} = renderer.info, before = render.drawCalls;
      try { ownRender.apply(renderer, args); } finally { inside = false; }
      const name = hooked;
      hooked = undefined;
      if (name) pictures[name] = {draws: render.drawCalls - before, pixels: pixels(), held: view.reuse?.(), textures: textures()};
    };
  }
  const scaled = (r, k) => ({...r, radiance: r.radiance.map(x => x * k)});
  hook();
  window.checks = {
    pictures, maps, hook,
    expect(name) { hooked = name; },
    point() { // somewhere on an arch or a rail
      const b = host.renderer().domElement.getBoundingClientRect();
      for (let y = .15; y < .85; y += .04) for (let x = .15; x < .85; x += .04) {
        if (view.pick(2 * x - 1, 1 - 2 * y).id) return [b.x + x * b.width, b.y + y * b.height];
      }
    },
    // Only the map changes, no material and no light.
    async map(name, i, k = 1, texel) {
      const record = scaled(maps[i], k);
      if (texel !== undefined) record.radiance[texel] += .5;
      pictures[name] = await draw(() => ownApply([record]));
    },
    // Meshes that are not drawn while the map goes through several changes.
    async hidden() {
      const meshes = [];
      view.scene.traverse(o => { if (o.isMesh) meshes.push(o); });
      const half = meshes.filter((_, i) => i % 2);
      for (const m of half) m.visible = false;
      for (const i of [1, 2, 0, 1]) await draw(() => ownApply([scaled(maps[i], 1)]));
      for (const m of half) m.visible = true;
      pictures.shown = await draw();
      for (let i = 0; i < 2; i++) pictures['still ' + i] = await draw();
      await draw(() => ownApply([scaled(maps[0], 1)]));
    },
    async draw(name) { pictures[name] = await draw(); },
    async remove(name) { pictures[name] = await draw(() => ownApply([{op: REMOVE, id: maps[0].id}])); },
    async lose() { await host.recover(); hook(); },
    async dispose() {
      host.dispose();
      // Three.js disposes a renderer in several steps.
      for (let i = 0; i < 100 && textures().count; i++) await new Promise(done => setTimeout(done, 20));
      return textures();
    },
  };
}
