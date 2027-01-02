"""Tests of sweeping_wasm.py: python3 -m unittest discover bench/sweep/wasm"""
import json
from pathlib import Path
import tempfile
import unittest

import sweeping_wasm as wasm

HERE = Path(__file__).resolve().parent
ROUNDS = 2


def text(engine, shape="rib"):
    lines = ["sizes 104 24 8"]
    if engine == "native":
        size = wasm.SHAPES[shape] + wasm.sweeping.mesh_size(*wasm.SHAPES[shape])
        lines += [" ".join(map(str, ("shape", shape, *size)))] + [f"normals {k} 0" for k in wasm.sweeping.EQUALS]
    else:
        lines += ["first axes 9000", "memory 10 100"]
    for i in range(ROUNDS):
        lines += [f"mesh {k} {i} {1000 * (j + 1)}" for j, k in enumerate(wasm.KINDS)]
    return "\n".join(lines + ["done", ""])


class Parsing(unittest.TestCase):
    def test_whole(self):
        for shape in wasm.SHAPES:
            for engine in wasm.ENGINES:
                run = wasm.parse(text(engine, shape), engine, shape, ROUNDS)
                self.assertEqual(run["mesh_ns"]["uniform-one"], [2000, 2000])
        self.assertEqual((run["first"], run["memory"]), (["axes", 9000], [10, 100]))

    def test_refused(self):
        both = {
            "cut short": ("done\n", ""),
            "an error": ("done", "error a sweep failed\ndone"),
            "a round missing": ("mesh axes 1 6000\n", ""),
            "a round twice": ("mesh axes 1", "mesh axes 0"),
            "no time passed": ("mesh plain 0 1000", "mesh plain 0 0"),
            "no number": ("mesh plain 0 1000", "mesh plain 0 x"),
            "another kind": ("mesh plain 0", "mesh other 0"),
            "another layout": ("sizes 104", "sizes 112"),
            "no sizes": ("sizes 104 24 8\n", ""),
        }
        native = {"fewer vertices": (" 608 ", " 607 "), "another shape": ("shape rib", "shape deck"), "no comparison": ("normals axes-one 0\n", "")}
        module = {"no first call": ("first axes 9000\n", ""), "no memory": ("memory 10 100\n", ""), "two first calls": ("memory", "first axes 1\nmemory")}
        for engine, more in (("native", native), ("wasm32", module)):
            whole = text(engine)
            for name, (old, new) in {**both, **more}.items():
                with self.subTest(engine + ", " + name):
                    bad = whole.replace(old, new)
                    self.assertNotEqual(bad, whole, "the case changes nothing")
                    with self.assertRaises(wasm.BadOutput):
                        wasm.parse(bad, engine, "rib", ROUNDS)
        for engine, other in (wasm.ENGINES, wasm.ENGINES[::-1]):
            with self.assertRaises(wasm.BadOutput):
                wasm.parse(text(engine), other, "rib", ROUNDS)


class Comparing(unittest.TestCase):
    def test_any_bit_counts(self):
        vertices, indices, _ = wasm.sweeping.mesh_size(*wasm.SHAPES["rib"])
        kind = 32 * (vertices + 1) + 4 * (indices + 1)
        good = bytes(6 * kind)
        wasm.compare(good, bytes(6 * kind), "rib")
        for at, why in ((0, "plain: vertex 0 "), (24 * (vertices + 1), "plain: texture coordinate 0 "),
                        (kind - 1, f"plain: index {indices} "), (5 * kind + 25, "axes: vertex 1 ")):
            bad = bytearray(good)
            bad[at] ^= 1
            with self.subTest(why), self.assertRaisesRegex(wasm.BadOutput, why):
                wasm.compare(good, bytes(bad), "rib")
        with self.assertRaisesRegex(wasm.BadOutput, "size"):
            wasm.compare(good, good[:-4], "rib")


class Statistics(unittest.TestCase):
    def test_turns_cancel_load(self):
        # the second turn of both engines met three times the load
        samples = {e: [{"mesh_ns": {k: [ns * load, ns * load] for k in wasm.KINDS}} for load in (1, 3, 1)]
                   for e, ns in (("native", 100), ("wasm32", 150))}
        case = {"samples": samples}
        self.assertEqual(wasm.against_native(case, "axes"), [1.5] * 3)
        self.assertEqual(wasm.together(case, "native")["mesh_ns"]["plain"], [100, 100, 300, 300, 100, 100])


class Report(unittest.TestCase):
    def test_readme_matches_samples(self):
        report = json.loads((HERE / "m4-pro.json").read_text())
        self.assertEqual([c["shape"] for c in report["cases"]], list(wasm.SHAPES))
        readme = (HERE / "README.md").read_text()
        for table in wasm.tables(report).strip().split("\n\n"):
            self.assertIn(table, readme)
        self.assertIn(f"{report['module_bytes']:,} bytes", readme)


# Takes the place of native.kern's main, to try its Block.equal.
EQUAL_MAIN = """
contract { requires "nothing" }
func main() -> i32 {
    unsafe {
        a := Block.new(13usize)
        b := Block.new(13usize)
        if !a.equal(b) { return 1i32 }
        for i in 0usize..13usize {
            ptr_store(ptr_offset(b.base, isize(i)), 0u8)
            if a.equal(b) || b.equal(a) { return 2i32 }
            ptr_store(ptr_offset(b.base, isize(i)), filler)
            if !a.equal(b) { return 3i32 }
        }
        if a.equal(Block.new(12usize)) { return 4i32 }
    }
    print_str("done")
    println()
    return 0i32
}
"""


class Programs(unittest.TestCase):
    def test_block_equal(self):
        """Equal bytes in two blocks are equal, and any other byte or size is not."""
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            wasm.prepare(work, None)
            native = work / "source/native.kern"
            source, main = native.read_text(), "\nfunc main() -> i32 {"
            self.assertEqual(source.count(main), 1)
            native.write_text(source.replace(main, "\nfunc native_main() -> i32 {") + EQUAL_MAIN)
            for opt in ("debug", "release"):
                with self.subTest(opt):
                    program = work / ("equal-" + opt)
                    wasm.block.call([work / "kern", "build", "--opt=" + opt, "-o", program, "native.kern", "mesh.kern", "sweeping.kern"],
                                    native.parent)
                    self.assertEqual(wasm.block.call([program]), "done\n")

    def test_small_run(self):
        """The real programs agree, and a changed output is noticed."""
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            wasm.prepare(work, None)
            for shape in wasm.SHAPES:
                native, _ = wasm.check(work, shape)
                case = wasm.measure(work, shape, native, turns=1, rounds=2, calls=2, firsts=1)
                self.assertTrue(all(len(ns) == 1 for ns in case["first_ns"].values()))
            bad = bytearray(native)
            bad[0] ^= 1
            with self.assertRaisesRegex(wasm.BadOutput, "plain: vertex 0 "):
                wasm.measure(work, shape, bytes(bad), turns=1, rounds=1, calls=1, firsts=1)


if __name__ == "__main__":
    unittest.main()
