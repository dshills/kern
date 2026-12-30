// Optional scene v2 envelope. The nested v1 payload is still validated by
// the ordinary scene registry. Keep the city-specific fields out of it.
const magic = 0x3154454d; // MET1 in little endian
const fields = [
  'seq', 'result', 'seed', 'tick', 'selected', 'closed', 'cars', 'queued',
  'trips', 'reroutes', 'selected_queue', 'selected_flow', 'north', 'central',
  'south', 'speed', 'overlay', 'digest_lo', 'digest_hi',
];

export const commandBytes = 16, summaryBytes = 96;
const u32 = value => Number.isInteger(value) && value >= 0 && value <= 0xffffffff;

// Leave out-of-domain arguments to Kern for a sequenced rejection.
export function validCommand(op, arg, paused) {
  return u32(op) && op >= 2 && op <= 7 && u32(arg) && (op !== 7 || (paused && !arg));
}

export function encodeCommand(bytes, seed, previous, {command, pick, delta = 0}) {
  if (!u32(seed) || (command != null && (!previous || pick != null ||
      !validCommand(command.op, command.arg ?? 0, delta === 0)))) {
    throw Error('Invalid MET1 command');
  }
  const op = previous ? command?.op ?? 0 : 1;
  const arg = previous ? command?.arg ?? 0 : seed;
  const seq = (previous?.seq ?? 0) + (op ? 1 : 0);
  if (!u32(seq)) throw Error('MET1 sequence exhausted');
  const input = new DataView(bytes.buffer, bytes.byteOffset, commandBytes);
  input.setUint32(0, magic, true);
  input.setUint32(4, op ? seq : 0, true);
  input.setUint32(8, op, true);
  input.setUint32(12, arg, true);
  return {op, arg, seq, seed, delta};
}

export function decodeSummary(bytes, {op, arg, seq, seed, delta}, previous) {
  if (bytes.length < summaryBytes) throw Error('Truncated MET1 summary');
  const data = new DataView(bytes.buffer, bytes.byteOffset, summaryBytes);
  if (data.getUint32(0, true) !== magic) throw Error('Invalid MET1 profile');
  const s = {};
  let offset = 4;
  for (const name of fields) {
    s[name] = data.getUint32(offset, true);
    offset += 4;
  }
  for (; offset < summaryBytes; offset += 4) {
    if (data.getUint32(offset, true)) throw Error('Nonzero MET1 reserved field');
  }
  if (s.seq !== seq || s.result > 3 || s.seed !== seed ||
      (!op && s.result !== previous.result) || (op === 1 && s.result)) {
    throw Error('Invalid MET1 acknowledgment');
  }
  const elapsed = s.tick - (previous?.tick ?? 0);
  if (elapsed < 0 || elapsed > 4 || (op === 7 ? elapsed !== 1 : (!previous || !delta) && elapsed)) {
    throw Error('Invalid MET1 tick');
  }
  if (s.selected > 347 || s.closed > 347 || s.cars !== 2048 || s.queued > s.cars ||
      s.selected_queue > s.queued || (!s.selected && (s.selected_queue || s.selected_flow)) ||
      s.trips > 192 * 600 || Math.max(s.north, s.central, s.south, s.selected_flow) > 2 * 600 ||
      ![1,2,4].includes(s.speed) || s.overlay > 1) {
    throw Error('Invalid MET1 statistics');
  }
  if (!s.result && ((op === 2 && s.selected !== arg) || (op === 3 && (!arg || s.closed !== arg)) ||
      (op === 4 && s.closed) || (op === 5 && s.speed !== arg) || (op === 6 && s.overlay !== arg))) {
    throw Error('Inconsistent MET1 command result');
  }
  return Object.freeze(s);
}
