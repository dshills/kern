// Cull and compact the planting on the GPU, then draw it indirectly. Kern
// supplies the boxes once and six planes per camera. No result returns to
// the CPU. Two dispatches keep the original order without atomics:
//   mark     writes one bit per plant, 32 plants in each invocation
//   compact  counts the bits below a visible plant to find its output slot
import {BufferGeometry,IndirectStorageBufferAttribute,InstancedMesh,StorageBufferAttribute,
  StorageInstancedBufferAttribute,Vector4} from 'three/webgpu';
import {Fn,If,Loop,abs,countOneBits,dot,instanceIndex,referenceAttribute,select,storage,uint,uniform} from 'three/tsl';

// A nested mirror is submitted before the pass that contains it. Each pass
// therefore owns its output, or the main view would draw the mirror's plants.
const passes = ['main','reflection'];

export function supportsCompaction(renderer) {
  const {backend} = renderer, limits = backend?.device?.limits;
  return backend?.isWebGPUBackend===true && limits.maxStorageBuffersPerShaderStage>=5 &&
    (limits.maxStorageBuffersInVertexStage ?? 8)>=2;
}

// The plant's index in the original batch, for shading that must not change
// when culling moves it. A compacted mesh lists these indices in a buffer.
export const plantIndex = Fn((_,{object})=>object.userData.plants
  ? referenceAttribute('userData.plants','uint')
  : instanceIndex.add(uniform(0,'uint').onObjectUpdate(({object:o})=>o.userData.first ?? 0)))();

// items: {layers,count,bounds}, with eight floats of bounds per plant.
export function createCompaction(scene, items) {
  let words = 0;
  const firstWord = items.map(({count})=>{
    const first = words;
    words += Math.ceil(count/32);
    return first;
  });
  const bounds = new StorageBufferAttribute(new Float32Array(words*32*8),4);
  const source = new StorageBufferAttribute(new Float32Array(words*32*16),16);
  const masks = new StorageBufferAttribute(new Uint32Array(words),1);
  // A negative half extent marks an empty place at the end of a batch.
  for (let i=4;i<bounds.array.length;i+=8) bounds.array.fill(-1,i,i+3);
  items.forEach(({layers,bounds:boxes},b)=>{
    bounds.array.set(boxes,firstWord[b]*32*8);
    source.array.set(layers[0].instanceMatrix.array,firstWord[b]*32*16);
  });

  const outputs = passes.map(name=>{
    const args = new IndirectStorageBufferAttribute(5*items.reduce((n,b)=>n+b.layers.length,0),1);
    let slot = 0;
    const batches = items.map(({layers,count})=>{
      const matrices = new StorageInstancedBufferAttribute(count,16);
      const plants = new StorageInstancedBufferAttribute(count,1,Uint32Array);
      const first = slot;
      const meshes = layers.map(layer=>{
        const geometry = new BufferGeometry();
        for (const [key,value] of Object.entries(layer.geometry.attributes)) geometry.setAttribute(key,value);
        geometry.setIndex(layer.geometry.index);
        geometry.boundingBox = layer.geometry.boundingBox;
        geometry.boundingSphere = layer.geometry.boundingSphere;
        // indexCount, instanceCount, firstIndex, baseVertex, firstInstance
        args.array[slot] = geometry.index.count;
        geometry.setIndirect(args,4*slot);
        slot += 5;
        const mesh = new InstancedMesh(geometry,layer.material,0);
        mesh.instanceMatrix = matrices;
        mesh.count = count;
        mesh.userData.plants = plants;
        mesh.receiveShadow = layer.receiveShadow;
        mesh.frustumCulled = mesh.matrixAutoUpdate = mesh.visible = false;
        scene.add(mesh);
        return mesh;
      });
      return {matrices,plants,meshes,first};
    });
    return {name,args,batches,planes:Array.from({length:6},()=>new Vector4())};
  });

  let renderer;
  // Pipelines belong to one device. The CPU copies of the buffers survive it,
  // and Three uploads them again when a new device first uses them.
  function connect(device) {
    renderer = device;
    for (const output of outputs) {
      const planes = output.planes.map(p=>uniform(p));
      output.mark = Fn(()=>{
        const box = storage(bounds,'vec4').toReadOnly();
        const word = uint(0).toVar();
        Loop({start:uint(0),end:uint(32),type:'uint',condition:'<'},({i})=>{
          const at = instanceIndex.mul(32).add(i).mul(2);
          const center = box.element(at).xyz.toVar(), half = box.element(at.add(1)).xyz.toVar();
          const inside = planes.map(p=>dot(p.xyz,center).add(p.w).add(dot(abs(p.xyz),half)).greaterThanEqual(0))
            .reduce((a,b)=>a.and(b),half.x.greaterThanEqual(0));
          word.bitOrAssign(select(inside,uint(1).shiftLeft(i),uint(0)));
        });
        storage(masks,'uint').element(instanceIndex).assign(word);
      })().compute(words);
      output.batches.forEach((batch,b)=>{
        const {count,layers} = items[b];
        batch.compact = Fn(()=>{
          const mask = storage(masks,'uint').toReadOnly();
          const first = uint(firstWord[b]), end = uint(firstWord[b]+Math.ceil(count/32));
          If(instanceIndex.equal(0),()=>{
            const total = uint(0).toVar();
            Loop({start:first,end,type:'uint',condition:'<'},({i})=>{ total.addAssign(countOneBits(mask.element(i))); });
            const args = storage(output.args,'uint');
            layers.forEach((_,i)=>args.element(uint(batch.first+5*i+1)).assign(total));
          });
          const at = first.add(instanceIndex.div(32)).toVar(), bit = uint(1).shiftLeft(instanceIndex.mod(32)).toVar();
          const word = mask.element(at).toVar();
          If(word.bitAnd(bit).notEqual(0),()=>{
            const slot = countOneBits(word.bitAnd(bit.sub(1))).toVar();
            Loop({start:first,end:at,type:'uint',condition:'<'},({i})=>{ slot.addAssign(countOneBits(mask.element(i))); });
            // Keep this bound. Three r188 does not count an index on the left
            // of an assignment as a read, and would drop the loop above.
            If(slot.lessThan(uint(count)),()=>{
              storage(batch.plants,'uint').element(slot).assign(instanceIndex);
              storage(batch.matrices,'mat4').element(slot)
                .assign(storage(source,'mat4').toReadOnly().element(first.mul(32).add(instanceIndex)));
            });
          });
        })().compute(count);
      });
    }
  }

  return {
    connect,
    // Encode the work for one camera. shown[b] says which batches to draw.
    run(pass, planes, shown) {
      const {mark,batches,planes:uniforms} = outputs[pass];
      uniforms.forEach((p,i)=>p.fromArray(planes,4*i));
      const work = [mark,...batches.filter((_,b)=>shown[b]).map(b=>b.compact)];
      renderer.compute(work);
      return work.length;
    },
    show(pass, b, wanted) { outputs[pass].batches[b].meshes.forEach((mesh,i)=>{ mesh.visible = wanted[i]; }); },
    hide() { for (const {batches} of outputs) for (const {meshes} of batches) for (const mesh of meshes) mesh.visible = false; },
    // Tests only. Every copy is queued before this returns its promise, so a
    // later frame cannot change the result.
    async read(pass, shown) {
      const {args,batches} = outputs[pass], live = renderer;
      const [data,...plants] = (await Promise.all([args,...batches.map((x,b)=>shown[b] && x.plants)]
        .map(x=>x && live.getArrayBufferAsync(x)))).map(x=>x && new Uint32Array(x));
      return batches.map(({first},b)=>shown[b] && {
        counts:items[b].layers.map((_,i)=>data[first+5*i+1]),
        plants:[...plants[b].subarray(0,data[first+1])],
      });
    },
    dispose() {
      for (const {args,batches} of outputs) {
        for (const {meshes,plants} of batches) {
          for (const mesh of meshes) {
            mesh.removeFromParent();
            mesh.dispose();
            mesh.geometry.dispose();
          }
          plants.dispose();
        }
        args.dispose();
      }
      for (const buffer of [bounds,source,masks]) buffer.dispose();
      outputs.length = 0;
    },
  };
}
