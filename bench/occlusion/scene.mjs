// Runs the Porcelain gallery and writes its real meshes to one file for
// baking.kern. baking.py calls it:
//
//     node scene.mjs KERN WORK FILE
//
// The gallery stores shade by tilting normals, so a frame has neither true
// normals nor the shade itself. Three patched copies, built in WORK, recover
// them. Each patch must match exactly once, and every copy must make the same
// positions and triangles as the gallery, or this fails.
//
// The file is little-endian 32-bit words; baking.kern reads it in this order:
//
//     magic, parts, frames
//     f32: eye 3, target 3, fov, ambient 3, toward lamp 4x3, lamp 4x3
//     for each part: id, class, exhibit, vertices, indices
//         f32: lift, albedo 3, roughness, metalness
//         f32 for each vertex: position 3, gallery normal 3, true normal 3,
//             gallery occlusion, lamp light kept by the floor's fade
//         indices
//     f32 for each frame: x and z of the four stands
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {cpSync, mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {openScene} from '../../examples/web-graphics/scene-session.mjs';
import {collectLights} from '../../examples/web-graphics/direct/scene.mjs';

export const MAGIC = 0x3143434f; // "OCC1"
const source = resolve(import.meta.dirname,'../../examples/web-graphics/porcelain');
const EXHIBITS = 4, PIECES = 6, SKIN = 0, HOLLOW = 1, LIP = 2, PLINTH = 3, FLOOR = 4;

// Text in dim, which shades the vessels and the sides of the plinths, and in
// level_normal and daylight, which shade level surfaces.
const DIM = '    if occlusion <= 0.0f64 { return n }\n';
const LEVEL = '    at := math.clamp(fraction, 0.0f64, 1.0f64) * f64(LEANS - 1usize)\n';
const DAY = '    return (1.0f64 - 0.55f64 * contact) * (1.0f64 - 0.62f64 * shadow)\n';
const FADE = 'open := 1.0f64 - ramp(1.5f64, 8.2f64, away)\n';
// An angle survives normalizing. So a value v becomes (cos v, sin v, 0).
const encoded = value => `q := linalg.sin_cos(${value})\n`;
const tellDim = `    if occlusion < 9.0f64 {\n        ${encoded('occlusion')}        return v3(q.cos, q.sin, 0.0f64)\n    }\n`;
const tellLevel = `    if fraction < 9.0f64 {\n        ${encoded('1.0f64 - math.clamp(fraction, 0.0f64, 1.0f64)')}        return scene.normalized(mesh.narrow(v3(q.cos, q.sin, 0.0f64)))\n    }\n`;
export const variants = {
  gallery: [],
  physical: [['kiln.kern',DIM,'    if occlusion < 9.0f64 { return n }\n'],
    ['room.kern',LEVEL,'    if fraction < 9.0f64 { return scene.xyz(0.0f32, 1.0f32, 0.0f32) }\n'+LEVEL]],
  // Contact alone: without the lamps' cast shadow or the fade.
  contact: [['kiln.kern',DIM,tellDim],['room.kern',LEVEL,tellLevel+LEVEL],
    ['room.kern',DAY,'    return (1.0f64 - 0.55f64 * contact) * (1.0f64 - 0.0f64 * shadow)\n'],
    ['room.kern',FADE,'open := 1.0f64 - 0.0f64 * away\n']],
  fade: [['room.kern',LEVEL,tellLevel+LEVEL],['room.kern',DAY,'    return 1.0f64 - 0.0f64 * contact * shadow\n']],
};

export function patched(text, from, to) {
  assert.equal(text.split(from).length,2,'The gallery has changed. Update the patches in bench/occlusion/scene.mjs for: '+from.trim());
  return text.replace(from,() => to);
}

function compile(kern, work, name) {
  const dir = join(work,name), wasm = join(work,name+'.wasm');
  mkdirSync(dir,{recursive:true});
  for (const file of ['kern.mod','main.kern','vessel.kern','kiln.kern','room.kern']) cpSync(join(source,file),join(dir,file));
  for (const [file,from,to] of variants[name]) writeFileSync(join(dir,file),patched(readFileSync(join(dir,file),'utf8'),from,to));
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',wasm],{cwd:dir,stdio:['ignore','inherit','inherit']});
  return openScene(readFileSync(wasm));
}

const size = {width:1440,height:900};
const stands = ({objects}) => Array.from({length:EXHIBITS},(_,i) => objects.get(100+i).transform.translation);

// Where the stands are in every frame of three glides at 60 frames a second.
function glides(session) {
  const all = [stands(session.registry)];
  for (const id of [310,330,300]) {
    for (let k = 0; k < 220; k++) {
      session.step({...size,delta:1/60,...k ? {} : {pick:{id}}}).commit();
      const now = stands(session.registry);
      if (now.some((p,i) => p.some((x,r) => x !== all.at(-1)[i][r]))) all.push(now);
      else if (k > 1) break;
    }
  }
  return all;
}

export function collect(kern, work) {
  const sessions = Object.fromEntries(Object.keys(variants).map(name => [name,compile(kern,work,name)]));
  let bytes;
  for (const [name,session] of Object.entries(sessions)) {
    const result = session.step(size);
    result.commit();
    if (name === 'gallery') bytes = result.bytes;
  }
  const {objects, camera} = sessions.gallery.registry, parts = [];
  const add = (node, kind, exhibit, lift) => {
    const {geometry, material} = objects.get(node), {color, roughness, metalness} = objects.get(material);
    const made = Object.fromEntries(Object.entries(sessions).map(([name,s]) => [name,s.registry.objects.get(geometry)]));
    const count = made.gallery.vertices.length/6, rows = new Float32Array(11*count);
    for (const [name,{vertices,indices,stride}] of Object.entries(made)) {
      assert.equal(stride,6);
      assert.equal(vertices.length,6*count,name+' changes the mesh of node '+node);
      assert.deepEqual(indices,made.gallery.indices,name+' changes the triangles of node '+node);
    }
    const told = (name, i) => Math.atan2(made[name].vertices[6*i+4],made[name].vertices[6*i+3]);
    for (let i = 0; i < count; i++) {
      for (let r = 0; r < 3; r++) {
        const x = made.gallery.vertices[6*i+r];
        for (const name of Object.keys(made)) assert.equal(made[name].vertices[6*i+r],x,name+' moves a vertex of node '+node);
        rows[11*i+r] = x;
        rows[11*i+3+r] = made.gallery.vertices[6*i+3+r];
        rows[11*i+6+r] = made.physical.vertices[6*i+3+r];
      }
      rows[11*i+9] = told('contact',i);
      rows[11*i+10] = kind === FLOOR ? 1-told('fade',i) : 1;
    }
    parts.push({id:node,kind,exhibit,lift,color,roughness,metalness,rows,indices:made.gallery.indices});
  };
  for (let i = 0; i < EXHIBITS; i++) {
    const lift = objects.get(130+i).transform.translation[1];
    for (let j = 0; j < PIECES; j++) add(300+10*i+j,j < 4 ? SKIN : j === 4 ? HOLLOW : LIP,i,lift);
    add(120+i,PLINTH,i,0);
  }
  add(12,FLOOR,0,0);
  const lights = collectLights(objects), frames = glides(sessions.gallery);
  for (const s of Object.values(sessions)) s.dispose();
  return {camera,lights,parts,frames,bytes};
}

export function encode({camera, lights, parts, frames}) {
  const chunks = [], u32 = (...v) => chunks.push(new Uint32Array(v)), f32 = (...v) => chunks.push(new Float32Array(v));
  u32(MAGIC,parts.length,frames.length);
  f32(...camera.eye,...camera.target,camera.fov,...lights.ambient,...lights.toSun,...lights.sun);
  for (const p of parts) {
    u32(p.id,p.kind,p.exhibit,p.rows.length/11,p.indices.length);
    f32(p.lift,...p.color,p.roughness,p.metalness);
    chunks.push(p.rows,new Uint32Array(p.indices));
  }
  for (const at of frames) f32(...at.flatMap(([x,y,z]) => [x,z]));
  return Buffer.concat(chunks.map(c => Buffer.from(c.buffer,c.byteOffset,c.byteLength)));
}

if (import.meta.main) {
  const [kern, work, file] = process.argv.slice(2), scene = collect(resolve(kern),resolve(work));
  writeFileSync(file,encode(scene));
  // For baking.py: the setup frame is most of the size of the gallery.
  console.log(JSON.stringify({frame_bytes:scene.bytes,wasm_bytes:readFileSync(join(work,'gallery.wasm')).length,frames:scene.frames.length}));
}
