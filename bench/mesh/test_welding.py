"""Tests of welding.py: python3 -m unittest discover bench/mesh"""
import json
from pathlib import Path
import tempfile
import unittest

import welding

HERE = Path(__file__).resolve().parent


def text(rounds=3):
    lines = [" ".join(map(str, ("mesh", size, *grid, *welding.mesh_size(*grid)))) for size, grid in welding.SIZES.items()]
    lines += ["normals small 3200000000 110000000000", "normals large 200000000 27000000000"]
    for i in range(rounds):
        # a burst of load slows all of round 1 threefold
        k = 3 if i == 1 else 1
        lines += [f"time {step} {size} {i} {ns * k}" for step in welding.STEPS for size, ns in (("small", 4096000), ("large", 8192000))]
    return "\n".join(lines + ["done", ""])


class Parsing(unittest.TestCase):
    def test_size_by_hand(self):
        # 3 rings of 3 sides: 9 quads on 9 positions, drawn with 4 x 4 vertices
        self.assertEqual(welding.mesh_size(3, 3), (16, 18, 9, 27))

    def test_whole(self):
        small, large = welding.parse(text(), 3)
        self.assertEqual(small["ns"]["weld"], [4096000, 12288000, 4096000])
        self.assertEqual((large["positions"], large["welded"]), (32768, 0.0002))

    def test_refused(self):
        whole = text()
        for name, bad in {
            "empty": "",
            "cut short": whole.replace("done\n", ""),
            "an error": whole.replace("done", "error an edge is wrong\ndone"),
            "a round missing": whole.replace("time edges large 2 8192000\n", ""),
            "a round twice": whole.replace("time edges large 2", "time edges large 1"),
            "no time passed": whole.replace("weld small 0 4096000", "weld small 0 0"),
            "another step": whole.replace("time weld small 0", "time tangents small 0"),
            "no mesh": whole.replace(whole.splitlines()[0] + "\n", ""),
            "an edge less": whole.replace(" 6144", " 6143"),
            "no normals": whole.replace("normals large 200000000 27000000000\n", ""),
            "normals that do not converge": whole.replace("large 200000000", "large 800000000"),
        }.items():
            with self.subTest(name):
                self.assertNotEqual(bad, whole)
                with self.assertRaises(welding.BadOutput):
                    welding.parse(bad, 3)


class Statistics(unittest.TestCase):
    def test_rounds_cancel_load(self):
        report = {"calls": {"small": 1, "large": 1}, "cases": welding.parse(text(), 3)}
        # twice the time for 16 times the triangles
        self.assertEqual(welding.growth(report, "weld"), [0.125, 0.125, 0.125])


class Report(unittest.TestCase):
    def test_committed(self):
        """The README shows the tables of the samples beside it."""
        report = json.loads((HERE / "m4-pro.json").read_text())
        readme = (HERE / "README.md").read_text()
        for table in welding.tables(report).split("\n\n"):
            self.assertIn(table.strip(), readme)


class Program(unittest.TestCase):
    def test_smoke(self):
        """The real program passes its checks and prints what parse expects."""
        with tempfile.TemporaryDirectory() as tmp:
            binary = welding.compile_welding(Path(tmp), None)
            welding.measure(binary, rounds=2, calls={"small": 2, "large": 1})


if __name__ == "__main__":
    unittest.main()
