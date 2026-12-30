// Three's WebGPURenderer may initialize a WebGL backend. Inspect the context,
// including in forced mode, before handing ownership to the application.
export async function selectRenderer(mode, create) {
  if (!['auto', 'webgpu', 'webgl2'].includes(mode)) throw Error('Unknown rendering mode');
  let failure;
  for (const forceWebGL of mode === 'auto' ? [false, true] : [mode === 'webgl2']) {
    let renderer;
    try {
      renderer = create(forceWebGL);
      await renderer.init();
      const context = renderer.getContext();
      const backend = typeof GPUCanvasContext !== 'undefined' && context instanceof GPUCanvasContext
        ? 'webgpu' : typeof WebGL2RenderingContext !== 'undefined' && context instanceof WebGL2RenderingContext
          ? 'webgl2' : null;
      if (!backend || (mode !== 'auto' && mode !== backend))
        throw Error('Requested ' + mode + ', received ' + (backend ?? 'no graphics context'));
      return {renderer, backend, reason: failure?.message ??
        (mode === 'auto' && backend === 'webgl2' ? 'Three.js selected WebGL 2' : '')};
    } catch (error) {
      // Some releases cannot fully dispose an incompletely initialized device.
      try { renderer?.dispose(); } catch { /* preserve the initialization error */ }
      if (mode !== 'auto') throw error;
      if (failure) throw new AggregateError([failure, error], failure.message + ' / ' + error.message);
      failure = error;
    }
  }
}
