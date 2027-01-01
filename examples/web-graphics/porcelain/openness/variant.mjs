// Makes the gallery with true normals and baked ambient openness. The gallery
// itself stays as it is: this patches a copy of its source, as
// bench/occlusion/scene.mjs does for its measurements. Each patch must fit
// exactly once.
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {cpSync, existsSync, mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {collect, encode, patched} from '../../../../bench/occlusion/scene.mjs';

const here = import.meta.dirname, gallery = resolve(here,'..'), bench = resolve(here,'../../../../bench/occlusion');
const EXHIBITS = 4, PROFILE = 65, DISTANCE = 2, SAMPLES = 256;
// Fewer levels than a byte has almost halve the download, and are off by 0.008 at most.
const LEVELS = 63;

// The bake ends with the floor's profiles, which the benchmark keeps to itself.
const WRITE = '    match io.write_file(path, bytes.as_view()) {\n        Ok(u) => return true\n        Err(e) => return fail("cannot write the bake")\n';
const PROFILES = `    around := profiles_of(s, distance)
    for i in 0usize..exhibits {
        for k in 0usize..steps + 1usize { bytes.push(byte_of(around[i].value[k])) }
    }
`;

const SPIN = '        s.group(scene.node(TURNTABLES + id), scene.node(STANDS + id))?\n';
const PLINTH = '        s.mesh(scene.node(PLINTH_NODES + id), scene.node(STANDS + id), scene.geometry(PLINTH_SHAPES + id), scene.material(PLINTH_FINISH))?\n';
const patches = [
  ['kern.mod','"room.kern"]','"room.kern", "openness.kern", "baked.kern"]'],
  // True normals on the vessels. The floor and the sides of the plinths keep
  // the turned ones: openness dims ambient light alone, and three of the lamps
  // cast no shadow, so without them the plinths seem to float.
  ['kiln.kern','        lit := dim(n, shade(f, part, p, n))\n        vertices[i] = scene.vertex(mesh.narrow(p), scene.normalized(mesh.narrow(lit)))\n',
    '        vertices[i] = scene.vertex(mesh.narrow(p), scene.normalized(mesh.narrow(n)))\n'],
  ['kiln.kern','    sum: [8192]mesh.Sum\n','    sum: [8192]mesh.Sum\n    uv: [40960]scene.Vec2\n'],
  ['kiln.kern','func fire(s: edit[scene.Writer], k: edit[Kiln], f: view[Form], part: Part, id: scene.Geometry,',
    'func fire(s: edit[scene.Writer], k: edit[Kiln], f: view[Form], part: Part, which: u32,'],
  ['kiln.kern','    return s.indexed(id, k.vertex[0usize:size.vertices], k.index[0usize:size.indices])\n',
    '    return send(s, k, scene.geometry(which), usize(which - SHAPES) / 10usize, usize(which - SHAPES) % 10usize, size.vertices, size.indices)\n'],
  ['kiln.kern','Skin, scene.geometry(first + u32(i)),','Skin, first + u32(i),'],
  ['kiln.kern','Hollow, scene.geometry(first + u32(SLABS)),','Hollow, first + u32(SLABS),'],
  ['kiln.kern','Lip, scene.geometry(first + u32(SLABS) + 1u32),','Lip, first + u32(SLABS) + 1u32,'],
  // The top of a plinth turns, so its shade may not point away from a lamp.
  ['room.kern','level_normal(d, daylight(d, p.x, p.z, foot, 0.30f64, 0.55f64))','scene.xyz(0.0f32, 1.0f32, 0.0f32)'],
  ['room.kern','func plinth(s: edit[scene.Writer], k: edit[Kiln], d: view[Dimmer], id: scene.Geometry,',
    'func plinth(s: edit[scene.Writer], k: edit[Kiln], d: view[Dimmer], which: usize,'],
  ['room.kern','    return s.indexed(id, k.vertex[0usize:count], k.index[0usize:n])\n',
    '    return send(s, k, scene.geometry(PLINTH_SHAPES + u32(which)), which, MESHES - 1usize, count, n)\n'],
  ['main.kern','st.dimmer, scene.geometry(PLINTH_SHAPES + id), plinth_height(i)','st.dimmer, i, plinth_height(i)'],
  ['room.kern','    return s.indexed(id, k.vertex[0usize:side * side], k.index[0usize:n])\n','    return send_floor(s, k, id, at, side * side, n)\n'],
  // A plinth carries the contact of its vessel, so the two turn together.
  ['main.kern',PLINTH,''],
  ['main.kern',SPIN,SPIN+PLINTH.replace('STANDS','TURNTABLES')
    +'        s.transform(scene.node(PLINTH_NODES + id), moved(v3(0.0f64, 0.0f64 - plinth_height(i), 0.0f64)))?\n'],
];

const literal = bytes => '"'+Array.from(bytes,b => '\\x'+b.toString(16).padStart(2,'0')).join('')+'"';

// variant returns the module, and the meshes and bytes that it was made of. The bake takes half a
// minute of processor time, so it is kept in work until its input changes.
export function variant(kern, work) {
  mkdirSync(work,{recursive:true});
  const scene = collect(kern,work), input = encode(scene);
  const source = patched(readFileSync(join(bench,'baking.kern'),'utf8'),WRITE,PROFILES+WRITE);
  const key = createHash('sha256').update(input).update(source).update(readFileSync(resolve(bench,'../../std/occlusion.kern')))
    .update(`${DISTANCE} ${SAMPLES}`).digest('hex').slice(0,16);
  const file = join(work,`bake-${key}.bin`);
  if (!existsSync(file)) {
    writeFileSync(join(work,'scene.bin'),input);
    writeFileSync(join(work,'baking.kern'),source);
    execFileSync(kern,['build','--opt=release','-o',join(work,'baking'),join(work,'baking.kern')],{stdio:'inherit'});
    execFileSync(join(work,'baking'),['bake',join(work,'scene.bin'),DISTANCE*1e6,SAMPLES,4,file].map(String),{stdio:['ignore','ignore','inherit']});
  }
  const baked = readFileSync(file).map(b => Math.round(Math.round(b*LEVELS/255)*255/LEVELS)), meshes = scene.parts.slice(0,-1), first = [0];
  for (const {rows} of meshes) first.push(first.at(-1)+rows.length/11);
  assert.equal(baked.length,first.at(-1)+EXHIBITS*PROFILE,'The bake does not match the gallery');

  const dir = join(work,'openness');
  mkdirSync(dir,{recursive:true});
  for (const name of ['kern.mod','main.kern','vessel.kern','kiln.kern','room.kern']) cpSync(join(gallery,name),join(dir,name));
  cpSync(join(here,'openness.kern.in'),join(dir,'openness.kern'));
  for (const [name,from,to] of patches) writeFileSync(join(dir,name),patched(readFileSync(join(dir,name),'utf8'),from,to));
  writeFileSync(join(dir,'baked.kern'),`// Generated by openness/variant.mjs.\nmodule porcelain\n\n`
    +`const FIRST: [${first.length}]usize = [${first.map(n => n+'usize').join(', ')}]\nconst BAKED: view[]u8 = ${literal(baked)}\n`);
  const wasm = join(work,'openness.wasm');
  execFileSync(kern,['build','--target=wasm32','--opt=release','-o',wasm],{cwd:dir,stdio:'inherit'});
  return {wasm:readFileSync(wasm),meshes,baked,first};
}
