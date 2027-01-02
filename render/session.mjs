import {openLibrary} from '../examples/wasm64/host.mjs';
import {encodeInput, MAX_BYTES} from '../examples/web-graphics/scene-protocol.mjs';
import {decoder, packetBytes} from './packet.mjs';

const align = n => Math.ceil(n/16)*16;
const failures=[null,'invalid frame range','bad magic','bad version','bad record','unknown opcode',
  'unsupported feature','invalid value','invalid ID','missing reference','invalid removal',
  'hierarchy too deep','camera or environment conflict','ID capacity','payload capacity',
  'arena capacity','world transform overflow'];
const arenaSize = 32*1024*1024;

export function session(scene, renderer, photographic=false) {
  const app = openLibrary(scene,{
    scene_version:[],scene_state_bytes:[],scene_output_bytes:[],
    scene_step:['usize','usize','usize','u32'],
  },'wasm32',{scene_version:'u32',scene_state_bytes:'u32',scene_output_bytes:'u32',scene_step:'i32'});
  const stateSize = Math.max(16,align(app.call('scene_state_bytes')));
  const capacity = app.call('scene_output_bytes');
  if(app.call('scene_version')!==1 || capacity<16 || capacity>MAX_BYTES || stateSize>MAX_BYTES)
    throw Error('Expected KSCN v1 within storage limits');
  const state = app.reserve(stateSize+80+capacity), input=state+stateSize, output=input+80;
  const core = openLibrary(renderer,{
    render_diagnostic:['u32'],registry_bytes:[],scratch_bytes:[],render_apply:Array(5).fill('u32'),
    prepare_frame:[...Array(11).fill('u32'),'f32','f32','f32','u32'],
    render_pick:['u32','u32','u32','u32','f32','f32'],
  },'wasm32',{render_diagnostic:'u64',registry_bytes:'u32',scratch_bytes:'u32',render_apply:'i32',prepare_frame:'i32',render_pick:'u64'});
  const registrySize=align(core.call('registry_bytes')),scratchSize=align(core.call('scratch_bytes'));
  const registry=core.reserve(registrySize+scratchSize+arenaSize+packetBytes+capacity);
  const scratch=registry+registrySize, arena=scratch+scratchSize, packet=arena+arenaSize, staging=packet+packetBytes;
  const retained=core.view(arena,arenaSize,16), incoming=core.view(staging,capacity,16);
  let tick=0, generation=0, serial=0, read, frame, stopped=false, copied=0, unchanged=false;
  function ready() {
    if(stopped) throw Error('Kern Render session retired');
  }
  function restart() {
    ready();
    if(++generation>0xffffffff) throw Error('Device generation exhausted');
    serial=0;
    unchanged=false;
    read=decoder(generation);
  }
  restart();
  return {
    restart,
    get tick(){return tick},
    get generation(){return generation},
    get copied(){return copied},
    get memory(){return [incoming.buffer.byteLength,app.view(input,80).buffer.byteLength]},
    step(values) {
      ready();
      // A failed step can already have mutated the application. Never retry it.
      stopped=true;
      encodeInput(app.view(input,80,16),{eye:frame?.eye,target:frame?.target,...values,tick,setup:!tick});
      const length=app.call('scene_step',state,input,output,capacity);
      if(length<16 || length>capacity) throw Error('scene_step returned '+length);
      incoming.set(app.view(output,length,16));
      copied+=length;
      const status=core.call('render_apply',registry,arena,arenaSize,staging,length);
      if(status) {
        const details=core.call('render_diagnostic',registry);
        const id=Number(details>>32n), offset=Number(details&0xffffffffn);
        throw Object.assign(Error('Kern registry tick '+tick+', '+failures[-status]+
          ' at byte '+offset+' (ID '+id+')'),{id,offset,status});
      }
      if(length!==16) unchanged=false;
      tick++;
      stopped=false;
    },
    plan(width,height,backend,{yaw=0,pitch=0,zoom=1,reset=false}={}) {
      ready();
      if(serial===0xffffffff) restart();
      const flags=(backend==='webgl2'?4:0)+(photographic?1:0);
      const n=core.call('prepare_frame',registry,arena,arenaSize,scratch,packet,packetBytes,
        width,height,flags,generation,serial+1,yaw,pitch,zoom,+reset);
      if(n<256 || n>packetBytes) throw Error('Frame planning failed ('+n+')');
      frame=read(core.view(packet,n,16).slice(),retained,unchanged);
      unchanged=true;
      serial++;
      return frame;
    },
    pick(x,y) {
      ready();
      const hit=core.call('render_pick',registry,arena,arenaSize,scratch,x,y);
      return {id:Number(hit&0xffffffffn),instance:Number(hit>>32n)};
    },
    dispose(){stopped=true;read=frame=null},
  };
}
