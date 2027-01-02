// KRF1 has a fixed pass sequence. The adapter only resolves upload spans.
// Retain copies, since even a successful scene update may relocate the arena.
export const packetBytes = 256 + 4096*160 + 80;
function check(ok) {
  if (!ok) throw Error('Invalid Kern Render packet');
}

export function decoder(generation) {
  let cache = new Map(), serial = 0, previous;
  // The owner can attest the arena is unchanged between two plans. Still
  // compare the actual descriptor bytes before reusing any decoded draws.
  return (bytes, arena, unchanged=false) => {
    const next = new Map(), ids = new Set();
    let uploaded = 0;
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.length);
    const u = i => view.getUint32(i,true);
    function floats(i,n) {
      const a = new Float32Array(bytes.buffer,bytes.byteOffset+i,n);
      check(a.every(Number.isFinite));
      return a;
    }
    const word = new DataView(arena.buffer,arena.byteOffset,arena.length);
    const a = i => word.getUint32(i,true);
    function span(i,n) {
      check(i > 0 && !(i%4) && i+n <= arena.length);
    }
    function copy(i,n) {
      span(i,n*4);
      const values = new Float32Array(arena.buffer,arena.byteOffset+i,n).slice();
      check(values.every(Number.isFinite));
      return values;
    }
    function resource(key,revision,make) {
      check(revision > 0);
      let item = next.get(key) ?? cache.get(key);
      if (item?.revision !== revision) {
        check(!next.has(key));
        item = {revision,value:make()};
      }
      next.set(key,item);
      return item.value;
    }
    check(bytes.length >= 256 && u(0)===0x3146524b && u(4)===bytes.length &&
      generation>0 && u(8)===generation && u(12)===serial+1 && u(16) && u(20));
    const flags=u(24), count=u(144), tail=256+160*count;
    check(flags<8 && count<=4096 && bytes.length===tail+((flags&2)?80:0));
    for(let i=240;i<256;i+=4) check(!u(i));
    const words = new Uint32Array(bytes.buffer,bytes.byteOffset+256,count*40);
    let reuse = unchanged && previous?.words.length===words.length;
    if(reuse) {
      for(let i=0;i<words.length;i++) {
        if(words[i]!==previous.words[i]) { reuse=false; break; }
      }
    }
    const draws=reuse?previous.draws:[], stats=reuse?previous.stats:{draws:count,instances:0,triangles:0};
    if(reuse) {
      for(const [key,item] of cache) if(!key.startsWith('e')) next.set(key,item);
    }
    for(let d=256;!reuse && d<tail;d+=160) {
      const node={id:u(d),op:u(d+20)?5:4}, id=u(d+4), p=u(d+8), instances=u(d+16);
      check(node.id && id && !ids.has(node.id) && instances && u(d+24) &&
        !u(d+28) && !u(d+152) && !u(d+156));
      ids.add(node.id);
      span(p,24);
      const stride=({2:6,13:8,14:12})[a(p)], v=a(p+16), n=a(p+20);
      check(stride && a(p+8)===id && v && n && n%3===0 && a(p+4)===24+4*(stride*v+n));
      span(p,a(p+4));
      const geometry=resource('g'+id,u(d+12),()=>{
        const vertices=copy(p+24,v*stride);
        const indices=new Uint32Array(arena.buffer,arena.byteOffset+p+24+v*stride*4,n).slice();
        check(indices.every(index=>index<v));
        uploaded+=vertices.byteLength+indices.byteLength;
        return {id,stride,vertices,indices};
      });
      if(node.op===5) {
        span(u(d+20),instances*64);
        node.matrices=resource('i'+node.id,u(d+24),()=>copy(u(d+20),instances*16));
      } else check(instances===1);
      const [metalness,roughness]=floats(d+144,2);
      draws.push({node,geometry,instances,world:floats(d+32,16),worldNormal:floats(d+96,9),
        albedo:floats(d+132,3),metalness,roughness});
      stats.instances+=instances;
      stats.triangles+=instances*n/3;
    }
    const frame={draws,stats,meshBytes:uploaded,ambient:floats(32,3),toSun:floats(44,12),
      sun:floats(92,12),background:[.13,.17,.23],shading:flags&1?'pbr':'diffuse',
      toneMapping:'none',eye:floats(212,3),target:floats(224,3),viewProjection:floats(148,16)};
    const p=u(140);
    let environment=null;
    if(p) {
      span(p,28);
      const id=a(p+8),width=a(p+16),height=a(p+20);
      check((flags&1) && a(p)===17 && id && width && height && a(p+24)===1 &&
        a(p+4)===28+width*height*12);
      span(p,a(p+4));
      environment=resource('e'+id,u(236),()=>({id,width,height,pixels:copy(p+28,width*height*3)}));
    }
    if(flags&1) frame.photo={gain:floats(28,1)[0],environment};
    if(flags&2) {
      check(u(tail+72)<4 && u(tail+76)===2048);
      frame.shadow={matrix:floats(tail,16),depth:floats(tail+64,2),sun:u(tail+72),size:2048,bias:0.5};
    }
    previous={words,draws,stats};
    cache=next;
    serial++;
    return frame;
  };
}
