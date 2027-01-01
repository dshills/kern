"""Tests of slicing.py: python3 -m unittest discover bench/section"""
import json
import math
from pathlib import Path
import tempfile
import unittest

import slicing

HERE = Path(__file__).resolve().parent
NS = {"small": 1000, "medium": 4000, "large": 16000}


def text(rounds=3):
    """A run with made-up sections and times whose volumes converge as they must."""
    lines = ["bytes 24 28 24 44"]
    for case in slicing.CASES:
        for i, (size, n) in enumerate(slicing.SIZES.items()):
            volume = 4 / 3 * math.pi - 0.04 / 4 ** i if case == "sphere" else slicing.part_volume(n)
            lines.append(f"mesh {case} {size} {20 * n} {20 * n + 20} {volume * 1e12:.0f}")
            loops = 1.5 if case == "axial" else 1
            for k in slicing.SLICES:
                found = volume * (1 + 0.256 / k ** 2)
                if k == 16 and size == "small":
                    reach = 1.625 if case == "tilted" else 1
                    lines += [f"slice {case} {j} {(j % 2 + 1) if case == 'axial' else 1} {(j % 2 + 1) if case == 'axial' else 1} "
                              f"{(found / reach / 2 + 1) * 1e12:.0f} 1000000000000" for j in range(k)]
                lines.append(f"stack {case} {size} {k} {found * 1e12:.0f} {loops * k:.0f} {loops * k:.0f} {6 * n * k} 0 {8 * n} 4")
    for i in range(rounds):
        # a burst of load slows all of round 1 threefold
        slow = 3 if i == 1 else 1
        lines += [f"time {step} {case} {size} {i} {NS[size] * slow * (2 if step == 'join' else 1)}"
                  for step in slicing.STEPS for case in slicing.CASES for size in slicing.SIZES]
    return "\n".join(lines + ["done", ""])


def drawn_sections(n=64, slices=16, reach=1.625, cells=180):
    """Outlines, holes and areas of the slanted sections of the small part, from a raster.

    Shares no code with slicing.kern or the library. A point is in the part if
    it is in the half section, at the radius that the flat side around it has
    at its corners. Outlines are the connected pieces of solid, and holes the
    pieces of empty space that the edge of the picture does not reach. Sharp
    tips leave loose specks of one or two cells, at any resolution, which do not
    count. The smallest real piece has 11.
    """
    normal, u = (0.48, 0.64, 0.6), (0.8, -0.6, 0.0)
    v = tuple(normal[i - 2] * u[i - 1] - normal[i - 1] * u[i - 2] for i in range(3))
    step, side = 2 * 1.7 / cells, 2 * math.pi / n

    def solid(x, y, z):
        if not -1 < y < 1:
            return False
        r = math.hypot(x, z) * math.cos(math.atan2(-z, x) % side - side / 2) / math.cos(side / 2)
        outside = 1.25 if y < -0.5 else 1 - (y + 0.5) / 6
        channel = y > 0 and 0.4375 - y / 16 < r < 0.5 + y * 3 / 16
        return 0.125 + (y + 1) * 3 / 32 < r < outside and not channel

    found = []
    for i in range(slices):
        d = (i + 0.5) * 2 * reach / slices - reach
        # a border of empty cells joins all the space outside
        cell = {(a, b): False for a in range(-1, cells + 1) for b in range(-1, cells + 1)}
        for a in range(cells):
            for b in range(cells):
                s, t = (a + 0.5) * step - 1.7, (b + 0.5) * step - 1.7
                cell[a, b] = solid(*(d * normal[j] + s * u[j] + t * v[j] for j in range(3)))
        pieces = {True: [], False: []}
        left = dict(cell)
        while left:
            first, kind = left.popitem()
            reached, size = [first], 1
            while reached:
                a, b = reached.pop()
                for other in ((a + 1, b), (a - 1, b), (a, b + 1), (a, b - 1)):
                    if left.get(other) is kind:
                        del left[other]
                        reached.append(other)
                        size += 1
            if size >= 4:
                pieces[kind].append(size * step * step)
        holes = sorted(pieces[False])[:-1]
        found.append([len(pieces[True]), len(holes), sum(pieces[True]) + sum(holes), sum(holes)])
    return found


class Parsing(unittest.TestCase):
    def test_whole(self):
        sizes, cases = slicing.parse(text(), 3)
        self.assertEqual(sizes, {"vertex": 24, "segment": 28, "path": 24, "link": 44})
        self.assertEqual([(c["case"], c["size"]) for c in cases][2:4], [("axial", "large"), ("tilted", "small")])
        self.assertEqual(cases[0]["ns"]["join"], [2000, 6000, 2000])
        self.assertAlmostEqual(slicing.error(cases[4], 64), 0.256 / 64 ** 2)

    def test_part_volume(self):
        # cones and cylinders of the drawing, added up by hand
        cone = lambda a, b, h: math.pi * h * (a * a + a * b + b * b) / 3
        smooth = (cone(1.25, 1.25, 0.5) + cone(1, 0.75, 1.5) - cone(0.125, 0.3125, 2)
                  - cone(0.5, 0.6875, 1) + cone(0.4375, 0.375, 1))
        self.assertAlmostEqual(slicing.part_volume(10 ** 7), smooth, places=9)

    def test_refused(self):
        whole = text()
        lines = whole.splitlines()
        first = next(line for line in lines if line.startswith("mesh"))
        stack = next(line for line in lines if line.startswith("stack axial large 256"))
        kept = next(line for line in lines if line.startswith("slice sphere 15"))
        changed = lambda line, place, value: whole.replace(line, " ".join(value if i == place else x for i, x in enumerate(line.split())))
        volume = int(stack.split()[4])
        for name, bad in {
            "empty": "",
            "cut short": whole.replace("done\n", ""),
            "an error": whole.replace("done", "error a loop runs the wrong way for its place\ndone"),
            "a blank line": whole.replace("done", "\ndone"),
            "a round missing": whole.replace("time mass sphere large 2 16000\n", ""),
            "a round twice": whole.replace("time mass sphere large 2", "time mass sphere large 1"),
            "no time passed": whole.replace("cut axial small 0 1000", "cut axial small 0 0"),
            "another step": whole.replace("time cut axial small 0", "time weld axial small 0"),
            "another case": whole.replace("time cut axial small 0", "time cut cube small 0"),
            "no sizes": whole.replace(lines[0] + "\n", ""),
            "no mesh": whole.replace(first + "\n", ""),
            "a mesh twice": whole.replace(first, first + "\n" + first),
            "no stack": whole.replace(stack + "\n", ""),
            "a stack twice": whole.replace(stack, stack + "\n" + stack),
            "a section missing": whole.replace(kept + "\n", ""),
            "another mesh": changed(first, 3, "1278"),
            "another volume by mass.measure": changed(first, 5, str(int(first.split()[5]) + 2000000)),
            "a hole that became an outline": changed(stack, 5, "385"),
            "a segment lost": changed(stack, 7, str(int(stack.split()[7]) - 1)),
            "a peak too low": changed(stack, 9, "100"),
            "holes added to the volume": changed(stack, 4, str(volume + 10 ** 12)),
            "slicing that stops converging": changed(stack, 4, str(volume + 10 ** 8)),
            "sections that do not add up": changed(kept, 6, "0"),
        }.items():
            with self.subTest(name):
                self.assertNotEqual(bad, whole)
                with self.assertRaises(slicing.BadOutput):
                    slicing.parse(bad, 3)


class Statistics(unittest.TestCase):
    def setUp(self):
        sizes, cases = slicing.parse(text(), 3)
        self.report = {"calls": dict.fromkeys(slicing.SIZES, 2), "quick": 4, "bytes": sizes, "cases": cases}

    def test_rounds_cancel_load(self):
        self.assertEqual(slicing.ratio(self.report, self.report["cases"][0], "join", "cut"), [2, 2, 2])

    def test_quick_steps_make_more_calls(self):
        self.assertEqual(slicing.each_call(self.report, self.report["cases"][0], "mass"), [125, 375, 125])
        self.assertEqual(slicing.each_call(self.report, self.report["cases"][0], "cut"), [500, 1500, 500])

    def test_storage(self):
        # 1,280 triangles, 1,300 vertices, and sections of 512 segments in 4 loops
        self.assertEqual(slicing.storage(self.report, self.report["cases"][0]),
                         {"mesh": 46560, "any": 158720, "timed": 72800, "least": 51296})

    def test_one_round(self):
        for c in self.report["cases"]:
            c["ns"] = {step: ns[:1] for step, ns in c["ns"].items()}
        self.assertIn("2.0x (2.0 to 2.0)", slicing.tables(self.report))


class Report(unittest.TestCase):
    def test_committed(self):
        """The README shows the tables of the samples beside it."""
        readme = (HERE / "README.md").read_text()
        for table in slicing.tables(json.loads((HERE / "m4-pro.json").read_text())).split("\n\n"):
            self.assertIn(table.strip(), readme)


class Program(unittest.TestCase):
    def test_smoke(self):
        """The real program passes its checks, and its slanted sections are the ones drawn."""
        with tempfile.TemporaryDirectory() as tmp:
            binary = slicing.compile_slicing(Path(tmp), None)
            _, cases = slicing.measure(binary, rounds=2, calls={"small": 2, "medium": 1, "large": 1}, quick=2)
        sections = next(c["sections"] for c in cases if (c["case"], c["size"]) == ("tilted", "small"))
        for i, (got, drawn) in enumerate(zip(sections, drawn_sections(), strict=True)):
            with self.subTest(section=i):
                self.assertEqual(got[:2], drawn[:2])
                self.assertAlmostEqual(got[2], drawn[2], delta=0.01)
                self.assertAlmostEqual(got[3], drawn[3], delta=0.01)


if __name__ == "__main__":
    unittest.main()
