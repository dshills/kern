export function trackUploads(forceFallback) {
  if (forceFallback) Object.defineProperty(navigator, 'gpu', {value:undefined});
  window.uploads = 0;
  // Ignore uniform buffer writes. Count real vertex and index transfers.
  for (const name of ['bufferData', 'bufferSubData']) {
    const proto = WebGL2RenderingContext.prototype;
    const orig = proto[name];
    proto[name] = function(target,...args) {
      if (target === this.ARRAY_BUFFER || target === this.ELEMENT_ARRAY_BUFFER) window.uploads++;
      return orig.call(this,target,...args);
    };
  }
  if (window.GPUQueue) {
    const orig = GPUQueue.prototype.writeBuffer;
    GPUQueue.prototype.writeBuffer = function(buffer,...args) {
      if (buffer.usage & (GPUBufferUsage.VERTEX | GPUBufferUsage.INDEX)) window.uploads++;
      return orig.call(this,buffer,...args);
    };
  }
}
