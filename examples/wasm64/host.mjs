// A synchronous host for trusted Kern wasm32 and wasm64 libraries. The caller supplies
// the argument types (Wasm itself loses signedness and pointer types).
const kinds = ["bounds", "overflow", "div_zero", "shift", "conversion",
  "generation", "vacant", "identity", "disjoint", "oom", "stack",
  "explicit", "unreachable"];

function scalar(type, wide) {
  if (type === "usize") return wide ? "u64" : "u32";
  if (type === "isize") return wide ? "i64" : "i32";
  return type;
}

function checkArgument(type, x) {
  switch (type) {
    case "i32": return Number.isInteger(x) && (x | 0) === x;
    case "u32": return Number.isInteger(x) && (x >>> 0) === x;
    case "i64": return typeof x === "bigint" && BigInt.asIntN(64, x) === x;
    case "u64": return typeof x === "bigint" && BigInt.asUintN(64, x) === x;
    case "f32": case "f64": return typeof x === "number";
    default: return false;
  }
}

// The JS Module API only exposes export names and kinds. Ask the engine
// to type-check a function as an import of a tiny, code-free Wasm module.
// This works for precompiled modules too, without calling the function.
function verifyFunction(fn, params, result) {
  const codes = {i32:127, u32:127, i64:126, u64:126, f32:125, f64:124};
  const type = name => {
    if (!Object.hasOwn(codes, name)) throw TypeError("Unknown Kern type " + name);
    return codes[name];
  };
  function length(n) {
    const bytes = [];
    while (n >= 128) {
      bytes.push((n & 127) | 128);
      n >>>= 7;
    }
    return [...bytes, n];
  }
  const signature = [1, 96, ...length(params.length), ...params.map(type), ...(result ? [1, type(result)] : [0])];
  const witness = new WebAssembly.Module(new Uint8Array([
    0,97,115,109,1,0,0,0, 1,...length(signature.length),...signature,
    2,7,1,1,109,1,102,0,0 // import m.f as type 0
  ]));
  new WebAssembly.Instance(witness, {m:{f:fn}});
}

export function openLibrary(input, signatures, target = "wasm64", results = null) {
  if (target !== "wasm32" && target !== "wasm64") throw Error("Unknown Wasm target");
  const wide = target === "wasm64";
  const version = wide ? 1 : 2;
  const word = wide ? BigInt : Number;
  const module = input instanceof WebAssembly.Module ? input : new WebAssembly.Module(input);
  const versions = WebAssembly.Module.customSections(module, "kern.abi");
  if (versions.length !== 1 || versions[0].byteLength !== 1 || new Uint8Array(versions[0])[0] !== version)
    throw Error("Expected Kern ABI v" + version);
  const imports = WebAssembly.Module.imports(module);
  if (imports.length > 1 || imports.some(i =>
      i.module !== "env" || i.name !== "kern_trap" || i.kind !== "function"))
    throw Error("Unexpected Kern library import");

  let memory, active = false, retired = false;
  function trap(kind, start, end, ptr) {
    const name = kinds[kind] ?? "unknown";
    let file = "";
    ptr = wide ? BigInt.asUintN(64, ptr) : ptr >>> 0;
    if (ptr > 0n && ptr < BigInt(memory.buffer.byteLength)) {
      const offset = Number(ptr);
      const bytes = new Uint8Array(memory.buffer, offset,
        Math.min(65536, memory.buffer.byteLength - offset));
      const stop = bytes.indexOf(0);
      if (stop >= 0) file = new TextDecoder().decode(bytes.subarray(0, stop));
    }
    throw Object.assign(Error(`Kern ${name} at ${file}[${start}..${end})`),
      {kind: name, start, end, file});
  }
  const {exports} = new WebAssembly.Instance(module, {env: {kern_trap: trap}});
  memory = exports.memory;
  if (!(memory instanceof WebAssembly.Memory) || typeof memory.grow(word(0)) !== typeof word(0))
    throw Error("Expected memory for " + target);
  const params = new Map();
  for (const [name, types] of Object.entries(signatures)) {
    if (typeof exports[name] !== "function" || exports[name].length !== types.length)
      throw Error("Unexpected Kern export: " + name);
    const args = types.map(t => scalar(t, wide));
    params.set(name, args);
    if (results) {
      if (!Object.hasOwn(results, name)) throw Error("Missing Kern result type: " + name);
      verifyFunction(exports[name], args, scalar(results[name], wide));
    }
  }
  const scratch = BigInt(memory.buffer.byteLength);
  function ready() {
    if (retired || active) throw Error(retired ? "Retired Kern instance" : "Reentrant Kern call");
  }

  function view(ptr, size, alignment = 1) {
    ready();
    if (typeof ptr !== typeof word(0) || !Number.isSafeInteger(Number(ptr)) || ptr < scratch ||
        (!wide && ptr > 0xffffffff) ||
        !Number.isSafeInteger(size) || size < 0 || !Number.isSafeInteger(alignment) ||
        alignment <= 0 || (BigInt(alignment) & (BigInt(alignment)-1n)) !== 0n ||
        BigInt(ptr) % BigInt(alignment) || BigInt(ptr) + BigInt(size) > BigInt(memory.buffer.byteLength))
      throw RangeError("Invalid host memory range");
    return new Uint8Array(memory.buffer, Number(ptr), size);
  }

  return {
    // Old typed arrays become stale on growth. Call view() again to refresh.
    reserve(size) {
      ready();
      if (!Number.isSafeInteger(size) || size <= 0) throw RangeError("Invalid allocation size");
      const pages = (BigInt(size) + 65535n) / 65536n;
      const end = BigInt(memory.buffer.byteLength) + pages * 65536n;
      if (end > (wide ? BigInt(Number.MAX_SAFE_INTEGER) : 1n << 32n))
        throw RangeError("Allocation exceeds addressable memory");
      return memory.grow(word(pages)) * word(65536);
    },
    view,
    call(name, ...args) {
      ready();
      const fn = exports[name];
      if (!params.has(name))
        throw Error("Unknown Kern function");
      const types = params.get(name);
      if (fn.length !== args.length || types.length !== args.length ||
          !types.every((type, i) => checkArgument(type, args[i])))
        throw TypeError("Invalid Kern arguments");
      active = true;
      try {
        const value = fn(...args);
        const result = results && scalar(results[name], wide);
        if (result === "u32") return value >>> 0;
        if (result === "u64") return BigInt.asUintN(64, value);
        return value;
      } catch (error) {
        retired = true;
        throw error;
      } finally {
        active = false;
      }
    }
  };
}
