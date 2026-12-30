"""Validate and execute the CLI artifacts with wasmtime==51.0.0."""

import hashlib
import math
from pathlib import Path
import struct
import sys

import wasmtime as wt


def engine(wide):
    # Restrict the independent validator and runtime to the ABI v1 profile.
    cfg = wt.Config()
    cfg.wasm_memory64 = wide
    cfg.wasm_reference_types = True
    cfg.wasm_bulk_memory = True
    cfg.wasm_multi_value = True
    cfg.wasm_multi_memory = False
    cfg.wasm_gc = False
    cfg.wasm_function_references = False
    cfg.wasm_tail_call = False
    cfg.wasm_exceptions = False
    cfg.wasm_relaxed_simd = False
    cfg.wasm_simd = False
    cfg.wasm_threads = False
    cfg.wasm_component_model = False
    cfg.wasm_stack_switching = False
    cfg.wasm_wide_arithmetic = False
    cfg.wasm_custom_page_sizes = False
    return wt.Engine(cfg)


def compile_module(runtime, path, exports, wide):
    data = path.read_bytes()
    wt.Module.validate(runtime, data)
    module = wt.Module(runtime, data)
    assert next(e.type.is_64 for e in module.exports if e.name == "memory") == wide
    assert {e.name for e in module.exports} == set(exports.split()) | {"memory"}
    assert [(i.module, i.name) for i in module.imports] in ([], [("env", "kern_trap")])
    print(f"Wasmtime {path.name} {len(data)} bytes sha256={hashlib.sha256(data).hexdigest()}")
    return module


class KernTrap(Exception):
    pass


def trap(caller, kind, start, end, file):
    memory = caller.get("memory")
    assert 0 < file < memory.data_len(caller)
    raw = memory.read(caller, file, file + 4096)
    name = raw[:raw.index(0)].decode("utf-8")
    raise KernTrap(kind, start, end, name)


class Host:
    def __init__(self, runtime, module):
        self.store = wt.Store(runtime)
        self.wide = next(e.type.is_64 for e in module.exports if e.name == "memory")
        word = wt.ValType.i64 if self.wide else wt.ValType.i32
        trap_type = wt.FuncType([wt.ValType.i32(), wt.ValType.i64(), wt.ValType.i64(), word()], [])
        imports = [wt.Func(self.store, trap_type, trap, access_caller=True)] if module.imports else []
        self.exports = wt.Instance(self.store, module, imports).exports(self.store)
        self.memory = self.exports["memory"]
        ty = self.memory.type(self.store)
        assert not ty.is_shared and ty.page_size == 65536
        self.base = self.memory.grow(self.store, 3) * 65536

    def call(self, name, *args):
        if self.exports is None:
            raise RuntimeError("retired")
        try:
            return self.exports[name](self.store, *args)
        except Exception:
            self.exports = None
            self.store.close()
            raise


def packet(h):
    def total(data):
        if data:
            h.memory.write(h.store, data, h.base)
        return h.call("packet_sum", h.base, len(data))

    sample = bytes([0, 1, 0, 2, 0, 3, 10, 20, 12])
    assert total(sample) == total(sample + b"extra") == 42
    for size in range(len(sample)):
        assert total(sample[:size]) == (-1 if size < 6 else -2)
    assert total(bytes(6)) == 0
    assert total(b"\xff" * 65541) == 16711425


def slot(h):
    assert h.call("reported") == (16 if h.wide else 8)
    h.call("store_slot", h.base)
    assert struct.unpack("<QI" if h.wide else "<II", h.memory.read(h.store, h.base, h.base + (12 if h.wide else 8))) == (h.base, 42)


def suite(h):
    p = h.base
    assert h.call("run", p, 40) == 42
    assert h.call("run", p, 41) == 0
    assert h.memory.read(h.store, p, p + 4) == b"\x04\0\0\0"
    bits = 0xBCDEABCDEF012345
    assert h.call("layout_record", p, bits - 2**64) == (48 if h.wide else 40)
    encoded = h.memory.read(h.store, p + 8, p + (41 if h.wide else 33))
    assert struct.unpack("<QQQBQ" if h.wide else "<QIIBQ", encoded) == (
        bits, p, p + 1, 9, bits
    )
    assert h.call("choice", 0) == 42 and h.call("choice", 1) == 43
    assert h.call("unsigned32", -1) == -1
    minimum = -2**63 if h.wide else -2**31
    high = bits - 2**64 if h.wide else -12345
    assert h.call("signed_size", minimum) == minimum
    assert h.call("unsigned_size", high) == high
    assert h.call("half", 5.0) == 2.5 and h.call("twice", 21) == 42
    assert h.call("times", -2**63, 1) == -2**63
    assert h.call("times", -3, 14) == -42
    assert h.call("product", 2**32 - 1, 2**32 + 1) == -1
    for name in ("modulo", "modulo32"):
        assert h.call(name, 3.125, 2.0) == 1.125
        assert h.call(name, -3.125, 2.0) == -1.125
        assert math.copysign(1, h.call(name, -4.0, 2.0)) == -1
        assert math.isnan(h.call(name, math.inf, 2.0))
    for _ in range(100):
        assert h.call("recurse", 2, 1) == 3
    data = bytes(range(256)) * 300
    h.memory.write(h.store, data, p)
    for dst, src in ((p + 1, p), (p, p + 1)):
        h.call("shift_bytes", dst, src, len(data))
        assert h.memory.read(h.store, dst, dst + len(data)) == data


def failures(runtime, module):
    source = Path(__file__).with_name("suite.kern").read_bytes()
    for name, args, kind in [
        ("choice", (2,), 0),
        ("times", (-2**63, -1), 1),
        ("product", (-2**63, 2), 1),
        ("frame", (0, 1), 10),
        ("recurse", (128, 1), 10),
    ]:
        h = Host(runtime, module)
        try:
            h.call(name, *args)
        except KernTrap as error:
            k, start, end, file = error.args
            assert k == kind and Path(file).name == "suite.kern", error.args
            # Compare against the exact bytes compiled, without freezing offsets
            # when a comment or another function in the fixture changes.
            decl = source.index(f'extern "C" func {name}('.encode())
            if kind == 10:
                expected = (decl, source.index(b"\n}", decl) + 2)
            else:
                operation = b"values[i]" if kind == 0 else b"x * y"
                at = source.index(operation, decl)
                expected = (at, at + len(operation))
            assert (start, end) == expected, (error.args, expected)
        else:
            raise AssertionError(f"missing trap in {name}")
        try:
            h.call("choice", 0)
        except RuntimeError as error:
            assert str(error) == "retired"
        else:
            raise AssertionError("trapped instance reused")
    assert Host(runtime, module).call("choice", 0) == 42


def main(folder, wide):
    runtime = engine(wide)
    packet(Host(runtime, compile_module(runtime, folder / "packet.wasm", "packet_sum", wide)))
    slot(Host(runtime, compile_module(runtime, folder / "slot.wasm", "reported store_slot", wide)))
    module = compile_module(
        runtime, folder / "suite.wasm",
        "run layout_record frame times product modulo modulo32 choice shift_bytes recurse "
        "unsigned32 signed_size unsigned_size half twice", wide,
    )
    suite(Host(runtime, module))
    failures(runtime, module)
    print("Wasmtime validation, memory, arithmetic, cleanup and trap checks passed")


if __name__ == "__main__":
    if not __debug__:
        sys.exit("Wasmtime qualification requires Python assertions")
    main(Path(sys.argv[1]), "--wasm32" not in sys.argv)
