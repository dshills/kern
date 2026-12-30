// One ORB1 control sample per frame, followed by an ordinary scene input.
// Neither side relies on host struct padding or pointer width.
const magic = 0x3142524f;
export const telemetryBytes = 384;

export function encodeControls(bytes, {jet = 0, cmd = 0} = {}) {
  if (!Number.isInteger(jet) || jet < 0 || jet > 127 ||
      !Number.isInteger(cmd) || cmd < 0 || cmd === 9 || cmd > 13) throw Error('Invalid ORB1 controls');
  const v = new DataView(bytes.buffer,bytes.byteOffset,16);
  [magic,jet,cmd,0].forEach((word,i)=>v.setUint32(4*i,word,true));
}

export function telemetry(bytes) {
  const v = new DataView(bytes.buffer,bytes.byteOffset,telemetryBytes);
  const [tag,ticks,mission,status,pilot,speed,camera,pause] =
    Array.from({length:8},(_,i)=>v.getUint32(i*4,true));
  const floats = Array.from({length:88},(_,i)=>v.getFloat32(32+i*4,true));
  if (tag !== magic || mission > 3 || status > 4 || pilot > 2 || ![1,4,120].includes(speed) || (speed===120 && (mission!==3 || pilot!==0)) ||
      camera > 2 || pause > 1 || !floats.every(Number.isFinite) ||
      floats[9] < 0 || floats[9] > 12+mission*6) throw Error('Invalid ORB1 telemetry');
  const [eta,hitX,hitY,closing,outcome,interval] = floats.splice(82);
  if (eta<0 || eta>interval*24+.001 || ![0,1,2,3].includes(outcome) || interval<2.5 || interval>232) throw Error('Invalid coast prediction');
  const [x,y,z,vx,vy,vz,ax,ay,az,reserve,...path] = floats;
  return Object.freeze({ticks,mission,status,pilot,speed,camera,pause,
    x,y,z,vx,vy,vz,ax,ay,az,reserve,eta,hitX,hitY,closing,outcome,interval,path:Object.freeze(path)});
}
