// An independent image of the scene for the diagnostic tests. Transforms and
// camera come from the production Three.js view, never from the diagnostic.
// A double precision software rasterizer resolves visibility per pixel.
import {createRequire} from 'node:module';
import {pathToFileURL} from 'node:url';
import {createSceneView} from '../../../examples/web-graphics/scene-view.mjs';

const require = createRequire(new URL('../../../examples/web-graphics/package.json',import.meta.url));
const T = await import(pathToFileURL(require.resolve('three/webgpu')));

// 'shade' replaces the flat lighting. See diagnostic-pbr-oracle.mjs.
export function createOracle(width, height, shade) {
  const view = createSceneView();
  const {scene, camera} = view;
  const srgb = x => 255*(x <= .0031308 ? 12.92*x : 1.055*x**(1/2.4)-.055);

  // The tender is node 1 and the station is node 3.
  const vehicle = node => [1,3].find(id => view.get(id) === node.parent);
  const named = (from, to, item) => { for (let id = from; id < to; id++) if (view.get(id) === item) return id; };

  function render() {
    // mountScene applies the same aspect and portrait zoom.
    camera.aspect = width/height;
    camera.zoom = Math.min(1,camera.aspect);
    camera.updateProjectionMatrix();
    scene.updateMatrixWorld(true);
    const suns = [], ambient = new T.Color(0,0,0), viewProjection = new T.Matrix4()
      .multiplyMatrices(camera.projectionMatrix,camera.matrixWorldInverse);
    scene.traverse(node => {
      if (node.isAmbientLight) ambient.add(node.color.clone().multiplyScalar(node.intensity/Math.PI));
      if (node.isDirectionalLight) suns.push({to:node.position.clone().normalize(),
        color:node.color.clone().multiplyScalar(node.intensity/Math.PI).toArray()});
    });
    const depth = new Float64Array(width*height).fill(Infinity);
    const owner = new Int32Array(width*height); // 0 is the background.
    const color = new Float64Array(width*height*3);
    for (let i = 0; i < width*height; i++) color.set([.13*255,.17*255,.23*255],3*i);
    let surface = 0;
    // What each pixel shows, for the shadow tests: its inputs to 'shade' and
    // world position, and every surface's world triangles and part, from index 1.
    const inputs = shade && new Array(width*height), surfaces = [undefined];
    const matrix = new T.Matrix4(), v = new T.Vector4(), n = new T.Vector3();

    function triangle(a, b, c, material) {
      const albedo = material.color.toArray();
      const inv = [a,b,c].map(p => 1/p.clip[3]);
      const [[ax,ay],[bx,by],[cx,cy]] = [a,b,c].map((p,i) =>
        [(p.clip[0]*inv[i]+1)*width/2,(1-p.clip[1]*inv[i])*height/2]);
      const area = (bx-ax)*(cy-ay)-(by-ay)*(cx-ax);
      if (!(area < 0)) return; // Y points down, so front faces are negative.
      const left = Math.max(0,Math.ceil(Math.min(ax,bx,cx)-.5)), right = Math.min(width-1,Math.floor(Math.max(ax,bx,cx)-.5));
      const top = Math.max(0,Math.ceil(Math.min(ay,by,cy)-.5)), bottom = Math.min(height-1,Math.floor(Math.max(ay,by,cy)-.5));
      for (let y = top; y <= bottom; y++) for (let x = left; x <= right; x++) {
        const px = x+.5, py = y+.5;
        const s = ((bx-px)*(cy-py)-(by-py)*(cx-px))/area, t = ((cx-px)*(ay-py)-(cy-py)*(ax-px))/area, u = 1-s-t;
        if (s < 0 || t < 0 || u < 0) continue;
        const weights = [s*inv[0],t*inv[1],u*inv[2]], w = 1/(weights[0]+weights[1]+weights[2]), i = y*width+x;
        if (w >= depth[i]) continue;
        depth[i] = w;
        owner[i] = surface;
        const at = (key,k) => w*(a[key][k]*weights[0]+b[key][k]*weights[1]+c[key][k]*weights[2]);
        const normal = [0,1,2].map(k => at('normal',k)), eye = camera.position.toArray().map((e,k) => e-at('world',k));
        const size = Math.hypot(...normal), dot = d => Math.max(0,normal[0]*d[0]+normal[1]*d[1]+normal[2]*d[2])/size;
        if (shade) {
          const scale = (v, size) => v.map(x => x/size);
          const input = {normal:scale(normal,size),view:scale(eye,Math.hypot(...eye)),albedo,
            metalness:material.metalness,roughness:material.roughness,ambient:ambient.toArray(),
            suns:suns.map(sun => ({to:sun.to.toArray(),color:sun.color}))};
          inputs[i] = {...input,world:[0,1,2].map(k => at('world',k))};
          color.set(shade(input).map(x => 255*x),3*i);
          continue;
        }
        const fill = .25*dot(eye)/Math.hypot(...eye), lit = suns.map(sun => dot(sun.to.toArray()));
        for (let k = 0; k < 3; k++) {
          const light = ambient.toArray()[k]+fill+suns.reduce((sum,sun,j) => sum+sun.color[k]*lit[j],0);
          color[3*i+k] = srgb(Math.min(1,albedo[k]*light));
        }
      }
    }
    // Clip against the near plane only. Pixel bounds handle the others.
    function clipped(points, material) {
      const near = p => p.clip[2]+p.clip[3], out = [];
      for (let i = 0; i < 3; i++) {
        const a = points[i], b = points[(i+1)%3], da = near(a), db = near(b);
        if (da > 0) out.push(a);
        if ((da > 0) !== (db > 0)) {
          const f = da/(da-db), mix = (p,q) => p.map((x,k) => x+f*(q[k]-x));
          out.push({clip:mix(a.clip,b.clip),world:mix(a.world,b.world),normal:mix(a.normal,b.normal)});
        }
      }
      for (let i = 2; i < out.length; i++) triangle(out[0],out[i-1],out[i],material);
    }

    scene.traverse(node => {
      if (!node.isMesh) return;
      const {position, normal} = node.geometry.attributes, index = node.geometry.index.array;
      for (let j = 0; j < (node.isInstancedMesh ? node.count : 1); j++) {
        surface++;
        matrix.copy(node.matrixWorld);
        if (node.isInstancedMesh) {
          const instance = new T.Matrix4();
          node.getMatrixAt(j,instance);
          matrix.multiply(instance);
        }
        const normals = new T.Matrix3().getNormalMatrix(matrix), points = [];
        for (let i = 0; i < position.count; i++) {
          v.fromBufferAttribute(position,i).setW(1).applyMatrix4(matrix);
          const world = [v.x,v.y,v.z];
          n.fromBufferAttribute(normal,i).applyMatrix3(normals).normalize();
          points.push({world,normal:n.toArray(),clip:v.applyMatrix4(viewProjection).toArray()});
        }
        if (shade) surfaces.push({index,part:j,points:points.map(p => p.world),vehicle:vehicle(node),plume:node.material === view.get(32),
          matrix:matrix.toArray(),material:named(20,33,node.material),geometry:named(10,16,node.geometry)});
        for (let i = 0; i < index.length; i += 3) {
          clipped([points[index[i]],points[index[i+1]],points[index[i+2]]],node.material);
        }
      }
    });
    return {width,height,owner,color,inputs,surfaces};
  }
  return {apply:records => view.apply(records),render,dispose:() => view.dispose()};
}

// Both images are point samples, so compare every pixel. Surfaces that meet
// the background color by chance still count in `shade`, never in `outline`.
export function compare({width, height, owner, color}, pixels) {
  const sky = [.13*255,.17*255,.23*255];
  const result = {covered:0,outline:0,shade:0};
  for (let y = 0; y < height; y++) for (let x = 0; x < width; x++) {
    const i = y*width+x, j = 4*((height-1-y)*width+x); // readPixels starts at the bottom.
    const off = target => Math.max(...[0,1,2].map(k => Math.abs(pixels[j+k]-target[k])));
    const expected = color.subarray(3*i,3*i+3);
    if (owner[i]) result.covered++;
    const wrong = off(expected) > 3;
    if (wrong) result.shade++;
    if (wrong && !owner[i] !== (off(sky) <= 1)) result.outline++;
  }
  return result;
}
