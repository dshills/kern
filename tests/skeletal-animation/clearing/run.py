# /// script
# dependencies = ["wasmtime==51.0.0"]
# ///
"""Run with uv run tests/skeletal-animation/clearing/run.py."""
import os
from pathlib import Path
import shutil
import struct
import subprocess
import tempfile

import wasmtime as wasm

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
LIMIT = 1536 * 1024
STACK = 65536


def trap(*args):
    raise AssertionError(args)


def run(module, slope, grid, capacity=LIMIT):
    store = wasm.Store(engine)
    exports = wasm.Instance(store, module, [
        wasm.Func(store, module.imports[0].type, trap)
    ]).exports(store)
    mem = exports["memory"]
    base = mem.grow(store, 25) * 65536
    # Kern links --stack-first with 16 bytes reserved below the stack.
    mem.write(store, b"\xa5" * STACK, 16)
    mem.write(store, struct.pack("<6I2f2I6f", 1, 0, 3, 0, 960, 540, slope, grid,
                                 0, 0xffffffff, 0, 0, 5, 0, 0, 0), base + 16)
    size = exports["scene_step"](store, base, base + 16, base + 96, capacity)
    if capacity < LIMIT:
        assert size == -1, size
        return
    assert 16 < size < LIMIT, size
    touched = len(mem.read(store, 16, 16 + STACK).lstrip(b"\xa5"))
    assert 0 < touched < STACK
    return mem.read(store, base + 96, base + 96 + size), touched


def check(data, slope, grid):
    magic, version, total, records = struct.unpack_from("<4sIII", data)
    assert (magic, version, total) == (b"KSCN", 1, len(data))
    seen = {}
    p = 16
    for _ in range(records):
        op, n, key, reserved = struct.unpack_from("<4I", data, p)
        assert reserved == 0 and key not in seen
        if op in (7, 8, 9):
            assert key == op - 6
        else:
            assert 1000 <= key < 2000 and op in (2, 3, 4, 5)
        seen[key] = op
        if op == 2 and key in (1010, 1011, 1012, 1900):
            count, indices = struct.unpack_from("<II", data, p + 16)
            verts = list(struct.iter_unpack("<6f", data[p+24:p+24+count*24]))
            lift = 0.003 if key == 1900 else 0
            assert all(abs(y + z*slope - lift) < 1e-5 and ny > 0
                       for x, y, z, nx, ny, nz in verts)
            if key == 1011:
                assert all(abs(x) >= 0.6 for x, *_ in verts)
                assert {v[2] for v in verts} == {6 - i/2 for i in range(49)}
        if op in (4, 5):
            parent, shape, tint = struct.unpack_from("<3I", data, p+16)
            assert parent == 0 and seen[shape] == 2 and seen[tint] == 3
            if op == 5 and shape != 1035:
                for matrix in struct.iter_unpack("<16f", data[p+32:p+n]):
                    x = matrix[12]
                    assert abs(x) > 0.65
                    if x > 0:
                        assert matrix[5] < 0.09
        p += n
    assert p == len(data)
    assert {1010, 1011, 1012, 1030, 1031, 1032, 1033} <= seen.keys()
    assert (seen.keys() & {1900, 1901, 1902}) == ({1900, 1901, 1902} if grid else set())


engine = wasm.Engine()
with tempfile.TemporaryDirectory() as name:
    tmp = Path(name)
    os.environ["KERN_ROOT"] = str(ROOT)
    shutil.copy(HERE / "main.kern", tmp)
    shutil.copytree(ROOT / "examples/web-graphics/wildlife/clearing", tmp / "clearing")
    (tmp / "kern.mod").write_text('{"entry":"main.kern","target":"wasm32",'
                                  '"caps":{"probe":["ffi"],"scene":["unsafe"]}}')
    subprocess.run(["go", "build", "-o", tmp / "reference", "./cmd/kern"], cwd=ROOT, check=True)
    for driver in (tmp / "reference", os.environ.get("KERN_FRONT", "kern")):
        subprocess.run([driver, "build", "--stack-bytes=65536", "--opt=" + os.getenv("OPT", "debug"),
                        "-o", "scene.wasm"], cwd=tmp, check=True)
        module = wasm.Module.from_file(engine, tmp / "scene.wasm")
        for slope, grid in [(0, False), (0.125, True), (-0.125, False)]:
            data, touched = run(module, slope, grid)
            check(data, slope, grid)
            assert data == run(module, slope, grid)[0]
            print(driver, slope, grid, len(data), "bytes including camera and lights,", touched, "stack bytes touched")
        run(module, 0, False, 1024)
