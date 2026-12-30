// A synchronous host for trusted Kern ABI v1 libraries. The caller supplies
// the argument types (Wasm itself loses signedness and pointer types).
const kinds = ["bounds", "overflow", "div_zero", "shift", "conversion",
  "generation", "vacant", "identity", "disjoint", "oom", "stack",
  "explicit", "unreachable"];

function checkArgument(type, x) {
  switch (type) {
    case "i32": return Number.isInteger(x) && (x | 0) === x;
    case "u32": return Number.isInteger(x) && (x >>> 0) === x;
    case "i64": case "isize": return typeof x === "bigint" && BigInt.asIntN(64, x) === x;
    case "u64": case "usize": return typeof x === "bigint" && BigInt.asUintN(64, x) === x;
    case "f32": case "f64": return typeof x === "number";
    default: return false;
  }
}

export function openLibrary(input, signatures) {
  const module = input instanceof WebAssembly.Module ? input : new WebAssembly.Module(input);
  const versions = WebAssembly.Module.customSections(module, "kern.abi");
  if (versions.length !== 1 || versions[0].byteLength !== 1 || new Uint8Array(versions[0])[0] !== 1)
    throw Error("Expected Kern ABI v1");
  const imports = WebAssembly.Module.imports(module);
  if (imports.length > 1 || imports.some(i =>
      i.module !== "env" || i.name !== "kern_trap" || i.kind !== "function"))
    throw Error("Unexpected Kern library import");

  let memory, active = false, retired = false;
  function trap(kind, start, end, ptr) {
    const name = kinds[kind] ?? "unknown";
    let file = "";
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
  if (!(memory instanceof WebAssembly.Memory) || typeof memory.grow(0n) !== "bigint")
    throw Error("Expected a Memory64 export");
  const scratch = BigInt(memory.buffer.byteLength);
  function ready() {
    if (retired || active) throw Error(retired ? "Retired Kern instance" : "Reentrant Kern call");
  }

  function view(ptr, size, alignment = 1) {
    ready();
    if (typeof ptr !== "bigint" || ptr < scratch || !Number.isSafeInteger(Number(ptr)) ||
        !Number.isSafeInteger(size) || size < 0 || !Number.isSafeInteger(alignment) ||
        alignment <= 0 || (BigInt(alignment) & (BigInt(alignment)-1n)) !== 0n ||
        ptr % BigInt(alignment) || ptr + BigInt(size) > BigInt(memory.buffer.byteLength))
      throw RangeError("Invalid host memory range");
    return new Uint8Array(memory.buffer, Number(ptr), size);
  }

  return {
    // Old typed arrays become stale on growth. Call view() again to refresh.
    reserve(size) {
      ready();
      if (!Number.isSafeInteger(size) || size <= 0) throw RangeError("Invalid allocation size");
      return memory.grow((BigInt(size) + 65535n) / 65536n) * 65536n;
    },
    view,
    call(name, ...args) {
      ready();
      const fn = exports[name];
      if (!Object.hasOwn(signatures, name) || typeof fn !== "function")
        throw Error("Unknown Kern function");
      const types = signatures[name];
      if (fn.length !== args.length || types.length !== args.length ||
          !types.every((type, i) => checkArgument(type, args[i])))
        throw TypeError("Invalid Kern arguments");
      active = true;
      try {
        return fn(...args);
      } catch (error) {
        retired = true;
        throw error;
      } finally {
        active = false;
      }
    }
  };
}
