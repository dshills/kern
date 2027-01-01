// Exercise the production MET1 scene exports against the native reference.
// node tests/web-graphics/metropolis/replay.mjs [--target wasm32|wasm64] [--quick]
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {parseArgs} from 'node:util';
import {openScene} from '../../../examples/web-graphics/scene-session.mjs';

const {values:{target, quick}} = parseArgs({options:{target:{type:'string'},quick:{type:'boolean'}}});
const fixture = JSON.parse(readFileSync(new URL('traffic.json',import.meta.url)));
const output = new URL('../../../dist/web-graphics/metropolis/',import.meta.url);
const viewport = {width:1440,height:900};
const digest = s => String(BigInt(s.digest_hi) << 32n | BigInt(s.digest_lo));
const fleet = [60,61,62,63,64,65];
const signals = [70,71,72];
const barriers = [91,92];

function checkUpdates(tx, before, after, frame, pinned) {
  assert.ok(tx.bytes <= 512*1024, 'ordinary frame exceeds 512 KiB');
  const moved = after.tick !== before.tick;
  const expected = new Set();
  let current = moved || (!pinned && frame.delta > 0);
  if (current) for (const id of fleet) expected.add(id);
  if (moved) for (const id of signals) expected.add(id);
  if (before.overlay !== after.overlay || (moved && after.overlay)) expected.add(90);
  if (before.selected !== after.selected) expected.add(93);
  if (before.closed !== after.closed) {
    for (const id of barriers) expected.add(id);
  }
  const lighting = Math.floor(after.tick/10) !== Math.floor(before.tick/10);
  for (const record of tx.records) {
    const {op,id} = record;
    if (op === 6) {
      assert.ok(current && id===2407,'unexpected surface transform');
      const phase = (after.tick%2560)*.1;
      const offset = phase-record.translation[2];
      assert.ok(offset>=-.00002 && offset<=.10002, 'river out of step at tick '+after.tick);
      current = false;
    } else if (op === 12) {
      assert.ok(expected.delete(id), 'unexpected or duplicate transform upload '+id);
    } else {
      // Light sources and window materials may change on a whole second.
      assert.ok(lighting && (op === 7 || op === 8 || op === 3), 'unexpected scene record '+op);
    }
  }
  assert.ok(!current,'missing current transform');
  assert.equal(expected.size,0,'missing dynamic transforms '+[...expected]);
}

// Guard the model-space conventions used by the node materials. Mirrored
// bodywork is easy to wind backwards and disappears with face culling.
function checkModels(objects) {
  const geometries = fleet.map(id=>objects.get(id).geometry);
  assert.equal(new Set(geometries).size,6);
  for (const id of geometries) {
    const {vertices:v,indices} = objects.get(id);
    for (let i=0;i<indices.length;i+=3) {
      const a = indices[i]*6, b = indices[i+1]*6, c = indices[i+2]*6;
      const x = v[b]-v[a], y = v[b+1]-v[a+1], z = v[b+2]-v[a+2];
      const u = v[c]-v[a], w = v[c+1]-v[a+1], t = v[c+2]-v[a+2];
      const area = (y*t-z*w)*v[a+3]+(z*u-x*t)*v[a+4]+(x*w-y*u)*v[a+5];
      assert.ok(area>0,'degenerate or reversed triangle in geometry '+id);
    }
  }
  for (const id of geometries.slice(0,4)) {
    // The shader maps the first ten quads to curved screens and side glass.
    const {vertices:v} = objects.get(id);
    for (let i=0;i<40*6;i+=24) {
      assert.ok(v[i+1]>.8 && v[i+1]<v[i+19] && v[i+7]<v[i+13],'invalid glass quad');
    }
  }
  const trim = objects.get(geometries[4]).vertices;
  for (let i=0;i<64*6;i+=6) {
    const r = Math.hypot(Math.abs(trim[i])-1.39,trim[i+1]-.305);
    assert.ok(Math.abs(r-.31)<.0001,'wheel shader and axle disagree');
  }
  assert.equal(trim.length,476*6);
  for (let i=464*6;i<trim.length;i+=6) {
    assert.ok(Math.abs(trim[i+1]-.04)<.0001,'contact patch above lane markings');
  }
  const lamps = objects.get(geometries[5]).vertices;
  const ends = new Set();
  for (let i=0;i<lamps.length;i+=6) {
    assert.ok(Math.abs(lamps[i])>1.9);
    ends.add(Math.sign(lamps[i]));
  }
  assert.equal(ends.size,2,'head and tail lamps must face opposite ends');
  for (const {material,geometry} of objects.values()) {
    if (![1128,1129,1130,1131].includes(material)) continue;
    const {vertices} = objects.get(geometry);
    assert.equal(vertices.length%24,0);
    for (let i=0;i<vertices.length;i+=24) {
      assert.ok(vertices[i+1]===vertices[i+7] && vertices[i+1]<vertices[i+13] &&
        vertices[i+13]===vertices[i+19],'window must start with its lower edge');
    }
  }
}

// Trees share their transforms across the wood, core and leaf batches.
// Strip textures rely on four consecutive vertices with a lower edge first.
function checkPlanting(objects) {
  for (const base of [2400,2500,2600]) {
    for (let species=0;species<3;species++) {
      const leaves = objects.get(base+25+species);
      const wood = objects.get(base+48+species);
      const core = objects.get(base+51+species);
      assert.deepEqual(wood?.matrices,leaves?.matrices);
      assert.deepEqual(core?.matrices,leaves?.matrices);
    }
    if (base!==2400) assert.equal(objects.get(base+54).geometry,1054);
  }
  for (const id of [1025,1026,1027,1054]) {
    const {vertices:v,indices} = objects.get(id);
    assert.equal(v.length%24,0);
    assert.equal(indices.length,v.length/4);
    for (let i=0;i<v.length;i+=24) {
      assert.ok(v[i+1]<v[i+19] && v[i+7]<v[i+13],'inverted leaf or grass strip');
    }
  }
}

function compareStats(rows, row, s) {
  for (const key of ['seed','tick','closed','cars','queued','trips','reroutes']) {
    assert.equal(s[key],row[key],key+' differs at tick '+row.tick);
  }
  assert.equal(digest(s),row.digest,'digest differs at tick '+row.tick);
  assert.equal(s.selected,166);
  assert.equal(s.selected_flow,row.centralFlow);
  const expired = rows.find(r => !r.command && r.tick === row.tick-600);
  for (const crossing of ['north','central','south']) {
    assert.equal(s[crossing],row[crossing]-(expired?.[crossing] ?? 0),crossing+' roll at '+row.tick);
  }
}

function replay(binary, target, name) {
  const rows = fixture[name];
  const session = openScene(binary,{target,profile:'MET1',seed:42});
  const setup = session.step(viewport);
  setup.commit();
  const {objects,retainedBytes} = session.registry;
  const size = objects.size;
  checkModels(objects);
  checkPlanting(objects);
  for (const id of fleet) {
    assert.equal(objects.get(id).matrices.length/16,id < 64 ? 512 : 2048);
  }
  let peak = 0;
  function update(frame = {}, pinned = false) {
    const before = session.summary;
    const tx = session.step({...viewport,...frame});
    tx.commit();
    checkUpdates(tx,before,session.summary,frame,pinned);
    assert.equal(session.registry.objects.size,size);
    assert.equal(session.registry.retainedBytes,retainedBytes);
    assert.equal(session.summary.cars,2048);
    peak = Math.max(peak,tx.bytes);
    return session.summary;
  }
  function command(op,arg,expected=0) {
    const s = update({command:{op,arg}});
    assert.equal(s.result,expected);
    return s;
  }
  try {
    // Paused camera and resize frames must carry only the MET1 and v1 headers.
    const initial = session.summary;
    assert.deepEqual(update({eye:[23,7,84],target:[0,0,-60]}),initial);
    assert.deepEqual(update({width:390,height:844,resize:true}),initial);
    // Cover the first and last instance of the road and vehicle batches.
    assert.equal(update({pick:{id:0}}).selected,0);
    for (const id of [2000,2001,2002]) {
      for (const instance of [0,74,165,286,346]) {
        assert.equal(update({pick:{id,instance}}).selected,instance+1);
      }
    }
    for (const [base,road] of [[2100,75],[2200,166],[2300,287]]) {
      const spans = [...objects].filter(([id])=>id>=base && id<base+100);
      assert.ok(spans.length);
      for (const [id,mesh] of spans) {
        for (const instance of [0,mesh.matrices.length/16-1]) {
          assert.equal(update({pick:{id,instance}}).selected,road);
        }
      }
    }
    for (const id of [60,61,62,63]) {
      for (const instance of [0,511]) {
        const road = update({pick:{id,instance}}).selected;
        assert.ok(road>0);
        for (const detail of [64,65]) {
          assert.equal(update({pick:{id:detail,instance:(id-60)*512+instance}}).selected,road);
        }
      }
    }
    command(2,348,1);
    command(3,0,1);
    command(4,166,1);
    command(2,166);
    if (name === 'intervention') command(6,1);
    for (const row of rows) {
      if (row.command) {
        const before = session.summary;
        assert.equal(before.tick,row.tick);
        const s = command(row.op==='close' ? 3 : 4,row.road);
        assert.equal(s.reroutes-before.reroutes,row.changedExits);
        assert.equal(digest(s),digest(before));
        if (s.closed) {
          command(3,75,2);
          command(4,75,1);
          for (const id of [91,92]) {
            command(2,75);
            assert.equal(update({pick:{id,instance:0}}).selected,166);
          }
        }
        continue;
      }
      if (row.tick > 0) {
        const speed = quick ? 4 : [1,2,4][(row.tick/300)%3];
        command(5,speed);
        // Exercise manual steps, fractional animation, and normal playback.
        command(7,0);
        const stepped = session.summary;
        assert.deepEqual(update({delta:0.05/speed},true),stepped);
        assert.equal(update({delta:0.05/speed}).tick,stepped.tick+1);
        while (session.summary.tick < row.tick) {
          const old = session.summary.tick;
          const ticks = quick ? Math.min(speed,row.tick-old) : 1;
          assert.equal(update({delta:ticks*0.1/speed}).tick,old+ticks);
        }
      }
      compareStats(rows,row,session.summary);
      if (quick && row.tick === 900) break;
    }
    if (quick) command(4,166);
    console.log(target,name,'through',session.summary.tick,'ticks, peak',peak,'bytes,',
      session.memoryBytes,'bytes Wasm memory');
  } finally {
    session.dispose();
  }
}

for (const width of target ? [target] : ['wasm32','wasm64']) {
  assert.ok(['wasm32','wasm64'].includes(width),'unknown WebAssembly target');
  // A minimal memory64 module distinguishes unsupported engines from bad output.
  if (width==='wasm64' && !WebAssembly.validate(Uint8Array.of(0,97,115,109,1,0,0,0,5,3,1,4,1))) {
    if (target) throw Error('Memory64 required');
    console.log('Skipping wasm64 on an engine without Memory64');
    continue;
  }
  const file = width==='wasm64' ? 'metropolis64.wasm' : 'metropolis.wasm';
  const binary = new WebAssembly.Module(readFileSync(new URL(file,output)));
  // Setup holds the first pose until the first tick. Check that normal
  // interpolation resumes even on frames where the tick stays the same.
  const startup = openScene(binary,{target:width,profile:'MET1',seed:42});
  try {
    startup.step(viewport).commit();
    for (let i=1; i<=8; i++) {
      const before = startup.summary;
      const frame = {...viewport,delta:1/60};
      const tx = startup.step(frame);
      tx.commit();
      assert.equal(startup.summary.tick,Math.floor(i/6));
      checkUpdates(tx,before,startup.summary,frame,i<6);
    }
  } finally { startup.dispose(); }
  if (!quick) replay(binary,width,'control');
  replay(binary,width,'intervention');
}
