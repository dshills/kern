// Shared by Node and Chrome. Use raw instances here to observe the actual
// trap arguments, including what happens if the host import returns.
export function testSuite(bytes, arch = "wasm64") {
  if (!["wasm32", "wasm64"].includes(arch)) throw Error("unknown Wasm width");
  const wide = arch === "wasm64";
  const word = wide ? BigInt : Number;
  const stride = wide ? 8 : 4;
  function equal(actual, expected, where) {
    if (!Object.is(actual, expected)) {
      throw new Error(`${where}: expected ${expected}, got ${actual}`);
    }
  }
  const mod = new WebAssembly.Module(bytes);
  const versions = WebAssembly.Module.customSections(mod, "kern.abi");
  equal(versions.length, 1, "ABI sections");
  equal(new Uint8Array(versions[0]).join(), wide ? "1" : "2", "ABI marker");
  const imports = WebAssembly.Module.imports(mod);
  equal(imports.length, 1, "import count");
  equal(imports[0].module, "env", "import module");
  equal(imports[0].name, "kern_trap", "import name");
  const load = (trap = kind => { throw Error(`unexpected trap ${kind}`); }) =>
    new WebAssembly.Instance(mod, {env: {kern_trap: trap}}).exports;
  const e = load();
  const names = ["choice", "frame", "half", "layout_record", "memory", "modulo", "modulo32",
    "product", "recurse", "run", "shift_bytes", "signed_size", "times", "twice", "unsigned32", "unsigned_size"];
  equal(Object.keys(e).sort().join(), names.join(), "public exports");

  // Allocate scratch after all module data and force the host to refresh its view.
  const base = e.memory.buffer.byteLength;
  const p = word(base);
  equal(e.memory.grow(word(2)) * word(65536), p, "initial memory size");
  const v = new DataView(e.memory.buffer, base);
  for (let i = 0; i < 4096; ++i) {
    equal(e.run(p, 40), 42, "closure");
    equal(e.run(p, 41), 0, "fallthrough");
    equal(e.recurse(2, word(1)), 3n, "recursive return");
  }
  equal(v.getUint32(0, true), 16384, "destructor count");
  const bits = 0xfedcba9876543210n;
  equal(e.layout_record(p, bits), word(wide ? 48 : 40), "record size");
  equal(v.getBigUint64(8, true), bits, "union payload");
  const pointer = offset => wide ? v.getBigUint64(offset, true) : v.getUint32(offset, true);
  equal(pointer(16), p, "first pointer");
  equal(pointer(16 + stride), p + word(1), "second pointer");
  equal(v.getUint8(16 + stride * 2), 9, "packed tag");
  equal(v.getBigUint64(17 + stride * 2, true), bits, "unaligned field");

  const buf = new Uint8Array(e.memory.buffer, base);
  for (const [dst, src] of [[7, 0], [0, 7]]) {
    for (let i = 0; i < buf.length; ++i) buf[i] = i;
    const n = buf.length - 7;
    const expected = buf.slice().copyWithin(dst, src, src + n);
    e.shift_bytes(p + word(dst), p + word(src), word(n));
    for (let i = 0; i < buf.length; ++i) equal(buf[i], expected[i], "overlap");
  }
  equal(e.choice(word(0)), 42, "first element");
  equal(e.choice(word(1)), 43, "last element");
  equal(e.times(-3n, 14n), -42n, "signed multiplication");
  equal(BigInt.asUintN(64, e.product(0xffffffffn, 0x100000001n)),
    (1n << 64n) - 1n, "max unsigned product");

  equal(e.unsigned32(0xffffffff) >>> 0, 0xffffffff, "unsigned word");
  const min = wide ? -(1n << 63n) : -(2 ** 31);
  equal(e.signed_size(min), min, "minimum isize");
  if (wide) equal(BigInt.asUintN(64, e.unsigned_size(bits)), bits, "high usize bits");
  else equal(e.unsigned_size(0xfedcba98) >>> 0, 0xfedcba98, "high usize bits");
  equal(e.half(5), 2.5, "f64 division");
  equal(e.twice(21), 42, "i32 multiplication");

  const values = [0, -0, 1, -1, 2, 3.125, -3.125, Infinity, -Infinity,
    NaN, Number.MIN_VALUE, Number.MAX_VALUE, 2 ** -149, 2 ** 127];
  for (const x of values) for (const y of values) {
    equal(e.modulo(x, y), x % y, "f64 remainder");
    equal(e.modulo32(x, y), Math.fround(Math.fround(x) % Math.fround(y)), "f32 remainder");
  }

  // Positions are half-open byte spans in suite.kern, identical at both levels.
  // Allocate a fresh instance per trap and inspect scratch afterwards only.
  function expectTrap(name, args, kind, start, end) {
    const records = [];
    const x = load((...record) => { records.push(record); });
    const offset = x.memory.buffer.byteLength;
    x.memory.grow(word(2));
    const scratch = new Uint8Array(x.memory.buffer, offset);
    scratch.fill(0xab);
    let failure;
    try { x[name](...args); } catch (err) { failure = err; }
    equal(failure instanceof WebAssembly.RuntimeError, true, name + " unreachable");
    equal(records.length, 1, name + " trap count");
    const [k, a, b, file] = records[0];
    equal(k, kind, name + " kind");
    equal(a, start, name + " start");
    equal(b, end, name + " end");
    equal(typeof file, typeof p, name + " file pointer width");
    const data = new Uint8Array(x.memory.buffer);
    const last = data.indexOf(0, Number(file));
    equal(file > word(0) && last > Number(file), true, name + " file pointer");
    const path = new TextDecoder().decode(data.subarray(Number(file), last));
    equal(path.endsWith("suite.kern"), true, name + " file");
    equal(data.subarray(0, 16).every(b => b === 0), true, name + " guard");
    equal(scratch.every(b => b === 0xab), true, name + " scratch");
  }
  expectTrap("choice", [word(2)], 0, 2062n, 2071n);
  expectTrap("times", [-(1n << 63n), -1n], 1, 2129n, 2134n);
  expectTrap("product", [1n << 63n, 2n], 1, 2193n, 2198n);
  expectTrap("frame", [word(0), word(1)], 10, 751n, 882n);
  expectTrap("recurse", [128, word(1)], 10, 884n, 1118n);
  return true;
}
