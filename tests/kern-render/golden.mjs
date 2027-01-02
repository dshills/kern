// Independent wire fixture, no imports from either renderer.
export function triangle(x = 0) {
  const bytes = new Uint8Array(416);
  const view = new DataView(bytes.buffer);
  const u = (at,...values) => values.forEach((v,i)=>view.setUint32(at+4*i,v,true));
  const f = (at,...values) => values.forEach((v,i)=>view.setFloat32(at+4*i,v,true));
  const identity = [1,0,0,0,0,1,0,0,0,0,1,0,0,0,0,1];
  bytes.set([75,82,70,49]);
  u(4,416,1,x ? 2 : 1,640,480,0);
  f(28,1,0.25,0.25,0.25);
  u(144,1);
  f(148,...identity);
  f(212,0,0,5);
  u(256,3,1,16,1,1,0,x ? 2 : 1);
  identity[12] = x;
  f(288,...identity);
  f(352,1,0,0,0,1,0,0,0,1);
  f(388,1,0.5,0.25,0,0.5);
  const arena = new Uint8Array(128);
  const words = new Uint32Array(arena.buffer);
  words.set([2,108,1,0,3,3],4);
  new Float32Array(arena.buffer,40,18).set([-1,-1,0,0,0,1,1,-1,0,0,0,1,0,1,0,0,0,1]);
  words.set([0,1,2],28);
  return {bytes,arena};
}
