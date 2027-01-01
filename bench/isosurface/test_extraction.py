"""Tests of extraction.py: python3 -m unittest discover bench/isosurface"""
import json
import math
from pathlib import Path
import tempfile
import unittest

import extraction

HERE = Path(__file__).resolve().parent
VERTICES = {"small": 1000, "medium": 4000, "large": 16000}
NS = {"small": 359370, "medium": 2746250, "large": 42933780}  # 10 ns a sample, then 20


def text(rounds=3):
    lines = []
    for model, euler in extraction.MODELS.items():
        for i, (size, n) in enumerate(extraction.SIZES.items()):
            v = VERTICES[size]
            lines.append(f"mesh {model} {size} {n} {(n + 1) ** 3} {v // 3} {v} {2 * (v - euler)} {euler} 0 0")
            volume = 4 / 3 * math.pi - 0.01 / 4 ** i
            lines.append(f"accuracy {model} {size} {volume * 1e12:.0f} {2e9 / 4 ** i:.0f} 60000000000 {2e10 / 2 ** i:.0f} {v}")
    for i in range(rounds):
        # a burst of load slows all of round 1 threefold
        k = 3 if i == 1 else 1
        lines += [f"time {step} {model} {size} {i} {NS[size] * k * (2 if step == 'extract' else 1)}"
                  for step in extraction.STEPS for model in extraction.MODELS for size in extraction.SIZES]
    return "\n".join(lines + ["done", ""])


def sphere_mesh(n):
    """Active cells, vertices and triangles of the sphere, straight from its formula.

    Shares no code with std/isosurface, std/sdf or extraction.kern. It counts
    a vertex for each crossed edge, and triangles by how many of each
    tetrahedron's corners are inside. No sample is near enough to the
    surface for a vertex to be shared.
    """
    h = 2.5437 / n
    axis = lambda origin, center: [(origin + i * h - center) ** 2 for i in range(n + 1)]
    xs, ys, zs = axis(-1.2713, 0.013), axis(-1.2681, -0.027), axis(-1.2739, 0.041)
    inside = [[[x + y + z <= 1 for x in xs] for y in ys] for z in zs]
    corners = [(c & 1, c >> 1 & 1, c >> 2) for c in range(8)]
    paths = [(0, 1 << a, 1 << a | 1 << b, 7) for a in range(3) for b in range(3) if a != b]
    active = vertices = triangles = 0
    for k in range(n + 1):
        for j in range(n + 1):
            for i in range(n + 1):
                here = [inside[k + z][j + y][i + x] if max(i + x, j + y, k + z) <= n else None for x, y, z in corners]
                vertices += sum(far is not None and far != here[0] for far in here)
                if None in here or len(set(here)) == 1:
                    continue
                active += 1
                triangles += sum((0, 1, 2, 1, 0)[sum(here[c] for c in path)] for path in paths)
    return active, vertices, triangles


class Parsing(unittest.TestCase):
    def test_whole(self):
        cases = extraction.parse(text(), 3)
        self.assertEqual([(c["model"], c["size"]) for c in cases][2:4], [("sphere", "large"), ("bracket", "small")])
        self.assertEqual(cases[0]["ns"]["sample"], [359370, 1078110, 359370])
        self.assertEqual((cases[5]["triangles"], cases[5]["euler"]), (32020, -10))

    def test_refused(self):
        whole = text()
        first = whole.splitlines()[0]
        for name, bad in {
            "empty": "",
            "cut short": whole.replace("done\n", ""),
            "an error": whole.replace("done", "error the mesh has another genus\ndone"),
            "a blank line": whole.replace("done", "\ndone"),
            "a round missing": whole.replace("time normals bracket large 2 42933780\n", ""),
            "a round twice": whole.replace("time normals bracket large 2", "time normals bracket large 1"),
            "no time passed": whole.replace("sample sphere small 0 359370", "sample sphere small 0 0"),
            "another step": whole.replace("time sample sphere small 0", "time weld sphere small 0"),
            "another model": whole.replace("time sample sphere small 0", "time sample cube small 0"),
            "no mesh": whole.replace(first + "\n", ""),
            "a mesh twice": whole.replace(first, first + "\n" + first),
            "no accuracy": "\n".join(line for line in whole.split("\n") if not line.startswith("accuracy bracket large")),
            "another grid": whole.replace("sphere small 32 35937", "sphere small 31 32768"),
            "a hole fewer": whole.replace("2020 -10 0 0", "2016 -8 0 0"),
            "a triangle less": whole.replace(" 1996 2 0 0", " 1995 2 0 0"),
            "vertices that do not approach the sphere": whole.replace(" 125000000 ", " 400000000 "),
            "normals that do not improve": whole.replace(" 5000000000 16000", " 10000000000 16000"),
        }.items():
            with self.subTest(name):
                self.assertNotEqual(bad, whole)
                with self.assertRaises(extraction.BadOutput):
                    extraction.parse(bad, 3)


class Statistics(unittest.TestCase):
    def setUp(self):
        self.report = {"calls": dict.fromkeys(extraction.SIZES, 1), "cases": extraction.parse(text(), 3)}

    def test_rounds_cancel_load(self):
        for x in extraction.growth(self.report, "sphere", "sample"):
            self.assertAlmostEqual(x, 2)
        self.assertEqual(extraction.passes(self.report, self.report["cases"][0]), [2, 2, 2])

    def test_one_round(self):
        for case in self.report["cases"]:
            case["ns"] = {step: ns[:1] for step, ns in case["ns"].items()}
        self.assertIn("2.00x (2.00 to 2.00)", extraction.tables(self.report))


class Report(unittest.TestCase):
    def setUp(self):
        self.report = json.loads((HERE / "m4-pro.json").read_text())

    def test_committed(self):
        """The README shows the tables of the samples beside it."""
        readme = (HERE / "README.md").read_text()
        for table in extraction.tables(self.report).split("\n\n"):
            self.assertIn(table.strip(), readme)

    def test_sphere_counts(self):
        case = self.report["cases"][0]
        self.assertEqual((case["active"], case["vertices"], case["triangles"]), sphere_mesh(32))


class Program(unittest.TestCase):
    def test_smoke(self):
        """The real program passes its checks and prints what parse expects."""
        with tempfile.TemporaryDirectory() as tmp:
            binary = extraction.compile_extraction(Path(tmp), None)
            cases = extraction.measure(binary, rounds=2, calls={"small": 2, "medium": 1, "large": 1})
        self.assertEqual(tuple(cases[0][k] for k in ("active", "vertices", "triangles")), sphere_mesh(32))


if __name__ == "__main__":
    unittest.main()
