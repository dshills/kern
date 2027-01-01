"""Tests of sweeping.py: python3 -m unittest discover bench/sweep"""
import json
from pathlib import Path
import tempfile
import unittest

import sweeping

HERE = Path(__file__).resolve().parent


def text(shape="rib", rounds=3):
    size = sweeping.SHAPES[shape] + sweeping.mesh_size(*sweeping.SHAPES[shape])
    lines = [" ".join(map(str, ("shape", shape, *size))), "sizes 104 24 8"]
    lines += [f"normals {k} 2000" for k in sweeping.EQUALS]
    for i in range(rounds):
        # a burst of load slows all of round 1 threefold
        k = 3 if i == 1 else 1
        lines += [f"path {s} {i} {500 * k}" for s in sweeping.stages(shape)]
        lines += [f"mesh {name} {i} {1000 * (j + 1) * k}" for j, name in enumerate(sweeping.KINDS)]
    return "\n".join(lines + ["done", ""])


class Sizes(unittest.TestCase):
    def test_by_hand(self):
        # a box: 4 sides of 4 vertices and 2 caps of 4; 12 triangles
        self.assertEqual(sweeping.mesh_size(2, 0, 4), (24, 36, 12))
        # the array lengths in Spline Flight's emit_track
        self.assertEqual(sweeping.mesh_size(144, 1, 6), (1740, 5184, 0))

    def test_memory(self):
        case = sweeping.parse(text(), "rib", 3)
        self.assertEqual(sweeping.memory(case), {"output": 608 * 32 + 1764 * 4, "scratch": 96, "frames": 3848, "uniform": 296, "axes": 592})


class Parsing(unittest.TestCase):
    def test_whole(self):
        for shape in sweeping.SHAPES:
            case = sweeping.parse(text(shape), shape, 3)
            self.assertEqual(case["mesh_ns"]["uniform-one"], [2000, 6000, 2000])
            self.assertEqual(set(case["path_ns"]), set(sweeping.stages(shape)))
            self.assertEqual(case["normals"]["axes-one"], 2e-9)

    def test_refused(self):
        whole = text()
        for name, bad in {
            "empty": "",
            "cut short": whole.replace("done\n", ""),
            "an error": whole.replace("done", "error a position is wrong\ndone"),
            "a round missing": whole.replace("mesh axes 2 6000\n", ""),
            "a round twice": whole.replace("mesh axes 2", "mesh axes 1"),
            "no time passed": whole.replace("mesh plain 0 1000", "mesh plain 0 0"),
            "a path time missing": whole.replace("path frames 2 500\n", ""),
            "another stage": whole.replace("path frames 0", "path table 0"),
            "no comparison": whole.replace("normals axes-one 2000\n", ""),
            "no shape": whole.replace("shape rib 37 0 8 608 1764 24\n", ""),
            "another shape": whole.replace("shape rib", "shape deck"),
            "fewer vertices": whole.replace(" 608 ", " 607 "),
            "more scratch": whole.replace(" 1764 24", " 1764 25"),
        }.items():
            with self.subTest(name):
                self.assertNotEqual(bad, whole)
                with self.assertRaises(sweeping.BadOutput):
                    sweeping.parse(bad, "rib", 3)


class Statistics(unittest.TestCase):
    def test_rounds_cancel_load(self):
        case = sweeping.parse(text(), "rib", 3)
        self.assertEqual(sweeping.ratios(case, "axes-one", "plain"), [3, 3, 3])
        self.assertEqual(sweeping.ratio_text([1, 1.256, 2]), "1.26x (1.00 to 2.00)")

    def test_one_round(self):
        case = sweeping.parse(text(rounds=1), "rib", 1)
        self.assertEqual(sweeping.ratios(case, "axes", "plain"), [6, 6, 6])


class Report(unittest.TestCase):
    def test_committed(self):
        """The README shows the tables of the samples beside it."""
        report = json.loads((HERE / "m4-pro.json").read_text())
        self.assertEqual([c["shape"] for c in report["cases"]], list(sweeping.SHAPES))
        readme = (HERE / "README.md").read_text()
        for table in sweeping.tables(report).split("\n\n"):
            self.assertIn(table.strip(), readme)


class Program(unittest.TestCase):
    def test_smoke(self):
        """The real program passes its checks and prints what parse expects."""
        with tempfile.TemporaryDirectory() as tmp:
            binary = sweeping.compile_sweeping(Path(tmp), None)
            cases = sweeping.measure(binary, rounds=2, calls=2)
        for case in cases:
            self.assertEqual(case["normals"]["uniform-one"], 0)


if __name__ == "__main__":
    unittest.main()
