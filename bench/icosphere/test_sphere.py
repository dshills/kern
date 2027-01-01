"""Tests of sphere.py: python3 -m unittest discover bench/icosphere"""
import itertools
import json
import math
from pathlib import Path
import random
import tempfile
import unittest

import sphere

HERE = Path(__file__).resolve().parent
LEVELS = 4


def dot(a, b):
    return sum(x * y for x, y in zip(a, b))


def cross(a, b):
    return (a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0])


def subtract(a, b):
    return tuple(x - y for x, y in zip(a, b))


def scale(a, k):
    return tuple(x * k for x in a)


def unit(a):
    return scale(a, 1 / math.hypot(*a))


def geodesic(level):
    """Vertices and outward triangles of a unit sphere, in f64.

    Shares no code or tables with std/icosphere. The faces of the
    icosahedron are its triples of nearest corners.
    """
    golden = (1 + math.sqrt(5)) / 2
    points = [unit(p) for a, b in itertools.product((1, -1), (golden, -golden)) for p in ((0, a, b), (a, b, 0), (b, 0, a))]
    edge = min(math.dist(a, b) for a, b in itertools.combinations(points, 2))
    faces = []
    for i, j, k in itertools.combinations(range(12), 3):
        if all(math.dist(points[a], points[b]) < edge * 1.001 for a, b in ((i, j), (j, k), (i, k))):
            out = dot(points[i], cross(points[j], points[k])) > 0
            faces.append((i, j, k) if out else (i, k, j))
    for _ in range(level):
        middles = {}

        def middle(a, b):
            key = min(a, b), max(a, b)
            if key not in middles:
                middles[key] = len(points)
                points.append(unit([x + y for x, y in zip(points[a], points[b])]))
            return middles[key]

        finer = []
        for a, b, c in faces:
            ab, bc, ca = middle(a, b), middle(b, c), middle(c, a)
            finer += [(a, ab, ca), (ab, b, bc), (ca, bc, c), (ab, bc, ca)]
        faces = finer
    return points, faces


def planes(points, faces):
    """Each face's distance from the center, its normal, and its area."""
    for a, b, c in faces:
        n = cross(subtract(points[b], points[a]), subtract(points[c], points[a]))
        twice = math.hypot(*n)
        yield dot(points[a], n) / twice, scale(n, 1 / twice), twice / 2


def outline(s):
    return s / math.sqrt(1 - s * s)


def nearest(points, eye):
    """How near the mesh's outline comes to its center, at focal length 1, seen from eye."""
    distance = math.hypot(*eye)
    forward = scale(eye, -1 / distance)
    right = unit(cross(forward, (0.31, -0.52, 0.79)))
    up = cross(right, forward)
    flat = sorted((dot(p, right) / (distance + dot(p, forward)), dot(p, up) / (distance + dot(p, forward))) for p in points)
    # Andrew's convex hull, as one loop
    hull = []
    for pass_ in (flat, flat[::-1]):
        half = []
        for p in pass_:
            while len(half) > 1 and (half[-1][0] - half[-2][0]) * (p[1] - half[-2][1]) <= (half[-1][1] - half[-2][1]) * (p[0] - half[-2][0]):
                half.pop()
            half.append(p)
        hull += half[:-1]
    return min(abs(a[0] * b[1] - a[1] * b[0]) / math.dist(a, b) for a, b in zip(hull, hull[1:] + hull[:1]))


def text(rounds=3):
    lines = []
    for level in range(LEVELS):
        vertices, triangles = sphere.size(level)
        below = sphere.size(level - 1) if level else (0, 0)
        lines.append(f"mesh {level} {vertices} {triangles} {24 * vertices + 12 * triangles} {24 * below[0] + 48 * below[1]}")
        k = 4 ** level
        fields = (0.25 / k, 3e-8, sphere.AREA - 3 / k, sphere.VOLUME - 1 / k, 1.2 / 2 ** level, 1 / 2 ** level)
        lines.append(f"accuracy {level} " + " ".join(f"{x * 1e12:.0f}" for x in fields))
    for i in range(rounds):
        # a burst of load slows all of round 1 threefold
        lines += [f"time {level} {i} {1000 * 5 ** level * (3 if i == 1 else 1)}" for level in range(LEVELS)]
    return "\n".join(lines + ["done", ""])


class Parsing(unittest.TestCase):
    def test_whole(self):
        cases = sphere.parse(text(), 3, LEVELS)
        self.assertEqual([c["triangles"] for c in cases], [20, 80, 320, 1280])
        self.assertEqual(cases[2]["ns"], [25000, 75000, 25000])

    def test_refused(self):
        whole = text()
        first = whole.splitlines()[0]
        for name, bad in {
            "empty": "",
            "cut short": whole.replace("done\n", ""),
            "an error": whole.replace("done", "error build failed\ndone"),
            "a blank line": whole.replace("done", "\ndone"),
            "a round missing": whole.replace("time 3 2 125000\n", ""),
            "a round twice": whole.replace("time 3 2", "time 3 1"),
            "no time passed": whole.replace("time 0 0 1000", "time 0 0 0"),
            "a level too many": whole.replace("time 3 2", "time 4 0 1\ntime 3 2"),
            "a negative number": whole.replace("time 0 0 1000", "time 0 0 -1000"),
            "no mesh": whole.replace(first + "\n", ""),
            "a mesh twice": whole.replace(first, first + "\n" + first),
            "no accuracy": "\n".join(line for line in whole.split("\n") if not line.startswith("accuracy 2")),
            "a triangle less": whole.replace("mesh 1 42 80", "mesh 1 42 79"),
            "larger output": whole.replace("80 1968 1248", "80 1972 1248"),
            "larger scratch": whole.replace("80 1968 1248", "80 1968 1252"),
            "triangles that do not approach the sphere": whole.replace("accuracy 3 3906250000", "accuracy 3 9906250000"),
        }.items():
            with self.subTest(name):
                self.assertNotEqual(bad, whole)
                with self.assertRaises(sphere.BadOutput):
                    sphere.parse(bad, 3, LEVELS)


class Statistics(unittest.TestCase):
    def setUp(self):
        self.report = {"calls": [1] * LEVELS, "cases": sphere.parse(text(), 3, LEVELS)}

    def test_rounds_cancel_load(self):
        self.assertEqual(sphere.growth(self.report, 2), [5, 5, 5])

    def test_one_round(self):
        for case in self.report["cases"]:
            case["ns"] = case["ns"][:1]
        self.assertIn("5.00x (5.00 to 5.00)", sphere.tables(self.report))

    def test_radii_round_down(self):
        self.assertEqual([sphere.radius_text(x) for x in (2.4349, 28.19, 439.96, 1755.5)], ["2.4", "28.1", "439", "1,750"])


class Outlines(unittest.TestCase):
    """The screen-space rule in README.md, on real projections of f64 meshes."""

    def test_bound_holds_and_is_reached(self):
        draw = random.Random(20270101)
        for level in range(LEVELS):
            points, faces = geodesic(level)
            inner, normal, _ = min(planes(points, faces))
            for distance in (1.05, 1.5, 4, 1000):
                bound = outline(inner / distance)
                with self.subTest(level=level, distance=distance):
                    for _ in range(20):
                        eye = scale(unit([draw.gauss(0, 1) for _ in range(3)]), distance)
                        self.assertGreaterEqual(nearest(points, eye), bound * (1 - 1e-9))
                    # an eye in the plane of the deepest triangle sees it edge on
                    along = unit(cross(normal, (0.6, 0.1, -0.3)))
                    eye = [inner * n + math.sqrt(distance ** 2 - inner ** 2) * a for n, a in zip(normal, along)]
                    self.assertAlmostEqual(nearest(points, eye) / bound, 1, places=6)


class Report(unittest.TestCase):
    def setUp(self):
        self.report = json.loads((HERE / "m4-pro.json").read_text())
        self.readme = (HERE / "README.md").read_text()

    def test_committed(self):
        """The README shows the tables of the samples beside it."""
        for table in sphere.tables(self.report).split("\n\n"):
            self.assertIn(table.strip(), self.readme)

    def test_rule(self):
        """The README's functions are the ones the program checks."""
        source = (HERE / "sphere.kern").read_text()
        rule = source[source.index("// outline is"):source.index("// ---- storage")].strip()
        self.assertIn(f"```kern\n{rule}\n```", self.readme)


class Program(unittest.TestCase):
    def test_smoke(self):
        """The real program passes its checks, and agrees with a sphere made here."""
        with tempfile.TemporaryDirectory() as tmp:
            binary = sphere.compile_sphere(Path(tmp), None)
            cases = sphere.measure(binary, 2, [2, 1, 1, 1, 1])
        for case in cases:
            points, faces = geodesic(case["level"])
            found = list(planes(points, faces))
            edges = [math.dist(points[f[i]], points[f[i - 1]]) for f in faces for i in range(3)]
            with self.subTest(level=case["level"]):
                self.assertEqual((case["vertices"], case["triangles"]), (len(points), len(faces)))
                for name, here in {"depth": 1 - min(found)[0], "area": sum(f[2] for f in found),
                                   "volume": sum(f[0] * f[2] for f in found) / 3,
                                   "longest": max(edges), "shortest": min(edges)}.items():
                    # f32 positions are off by up to 1.2e-7, and a volume by three times that part
                    self.assertAlmostEqual(case[name], here, delta=4e-7 * max(here, 1), msg=name)


if __name__ == "__main__":
    unittest.main()
