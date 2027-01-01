"""Tests of raycaster.py, which need neither Node nor Three.js:
python3 -m unittest discover bench/bvh/block"""
import json
from pathlib import Path
import struct
import unittest

import raycaster

HERE = Path(__file__).resolve().parent
LIMITS = [0.5, 100.0]
# 0 and 1 share an edge at y = 0, 2 is 1 farther, 3 is level with 0, and 4 is an instance of 2
TRIANGLES = [
    [(0, 0, 5), (1, 0, 5), (0, 1, 5)], [(0, 0, 5), (0, -1, 5), (1, 0, 5)],
    [(-9, -9, 6), (9, -9, 6), (0, 9, 6)], [(-9, -9, 5), (9, -9, 5), (0, 9, 5)], [(-9, -9, 7), (9, -9, 7), (0, 9, 7)],
]
NODES = [[10, 0, 2, 0], [20, 2, 1, 0], [30, 3, 1, 2]]


def city():
    data = b"BLOCK\0\0\0" + struct.pack("<4Q2d", 15, 15, 1, 1, *LIMITS)
    data += b"".join(struct.pack("<3d", *c) for t in TRIANGLES for c in t) + struct.pack("<15Q", *range(15))
    return raycaster.City(data, NODES)


def ray(x, y):
    return [float(n) for n in (x, y, 0, 0, 0, 1)]


class Geometry(unittest.TestCase):
    def test_edge_distance(self):
        for (x, y), want in {(0.2, 0.3): 0.2, (0.3, 0): 0, (0.3, -0.1): 0.1, (-3, -4): 5, (0.5, 0.5): 0}.items():
            for length in (1, 7):
                line = ray(x, y)[:3] + [0.0, 0.0, float(length)]
                self.assertAlmostEqual(raycaster.edge_distance(line, city().corners(0)), want, msg=(x, y))

    def test_truly_hit(self):
        corners = city().corners(0)
        for (x, y), want in {(0.2, 0.3): True, (0.3, 0): True, (0, 0): True, (0.3, -1e-300): False, (0.9, 0.9): False}.items():
            self.assertEqual(raycaster.truly_hit(ray(x, y), corners), want, (x, y))
            self.assertEqual(raycaster.truly_hit(ray(x, y), corners[::-1]), want, (x, y))
        self.assertFalse(raycaster.truly_hit([0.0, 0.0, 5.0, 1.0, 0.0, 0.0], corners), "edge-on")


class Explaining(unittest.TestCase):
    def kind(self, at, kern, three, limits=LIMITS):
        return raycaster.explain(ray(*at), limits, kern, three, city().corners)[0]

    def test_kinds(self):
        inside, edge = (0.2, 0.3), (0.3, 0)
        for want, *case in [
            ("none", inside, None, None),
            ("same", inside, (0, 5.0), (0, 5.0 + 1e-12)),
            ("unexplained", inside, (0, 5.0), (0, 5.0 + 1e-6)),
            ("seam", edge, (0, 5.0), (1, 5.0)),
            ("overlap", inside, (0, 5.0), (3, 5.0)),
            ("overlap", edge, (0, 5.0), (3, 5.0)),
            ("edge", edge, (0, 5.0), (2, 6.0)),
            ("edge", edge, (2, 6.0), (0, 5.0)),
            ("edge", edge, None, (0, 5.0)),
            ("unexplained", inside, (0, 5.0), (2, 6.0)),
            ("unexplained", inside, (2, 6.0), (0, 5.0)),
            ("unexplained", inside, (0, 5.0), None),
            ("unexplained", inside, None, (0, 5.0)),
            ("clip", inside, None, (0, 5.0), [5.0 + 1e-12, 100.0]),
            ("clip", inside, (0, 5.0), (2, 6.0), [5.0, 100.0]),
        ]:
            with self.subTest(want=want, case=case):
                self.assertEqual(self.kind(*case), want)


class Reading(unittest.TestCase):
    def test_answers(self):
        read = raycaster.read_answers
        self.assertEqual(read("3 1.5\n- -\n4 2 back 5 2.5\n4 2 back - -\ndone\n", 4),
                         [((3, 1.5), False, (3, 1.5)), (None, False, None), ((4, 2.0), True, (5, 2.5)), ((4, 2.0), True, None)])
        for bad in ("3 1.5\n", "done\n", "3 1.5 front 4 2\ndone\n", "3 1.5 back\ndone\n", "error no\n"):
            with self.subTest(bad), self.assertRaises(raycaster.BadOutput):
                read(bad, 1)

    def test_picks(self):
        self.assertEqual(raycaster.read_picks('{"picks": 1}\n{"id": 2}\n'), ({"picks": 1}, [{"id": 2}]))
        for bad in ('{"picks": 2}\n{"id": 2}\n', '{"picks": 0}\n'):
            with self.subTest(bad), self.assertRaises(raycaster.BadOutput):
                raycaster.read_picks(bad)

    def test_owner(self):
        self.assertEqual([city().owner(t) for t in range(5)], [[10, None], [10, None], [20, None], [30, 0], [30, 1]])
        with self.assertRaises(raycaster.BadOutput):
            city().owner(5)


class Comparing(unittest.TestCase):
    def compare(self, answer, **pick):
        pick = {"view": "flight 0", "set": "pixels", "at": [1, 2], "id": 10, "instance": None,
                "front": [[0, 5.0]], "both": [[0, 5.0]], **pick}
        result = raycaster.fresh()
        own = [*ray(0.2, 0.3)[:5], 2.0, 0.25, 50.0]  # t is half the distance
        raycaster.compare(city(), [pick], [own, [*ray(0.2, 0.3), *LIMITS]], answer, result)
        return result

    @staticmethod
    def both(triangle, t):
        return [((triangle, t / 2), False, (triangle, t / 2)), ((triangle, t), False, (triangle, t))]

    def test_agreement(self):
        result = self.compare(self.both(0, 5.0))
        for name in ("same both pixels", "own both pixels", "same front pixels", "own front pixels"):
            row = result["rows"][name]
            self.assertEqual((row["picks"], row["hits"], row["kinds"]["same"], row["objects"]), (1, 1, 1, 0), name)
        self.assertEqual(result["unexplained"], [])

    def test_wrong_triangle(self):
        result = self.compare(self.both(2, 6.0))
        self.assertEqual(result["rows"]["own front pixels"]["kinds"]["unexplained"], 1)
        self.assertEqual(result["rows"]["own front pixels"]["objects"], 1)
        self.assertEqual(len(result["unexplained"]), 4)

    def test_back(self):
        # the host passes over the back of 0 and picks 2
        answer = [((0, 2.5), True, (2, 3.0)), ((0, 5.0), True, (2, 6.0))]
        result = self.compare(answer, id=20, front=[[2, 6.0]])
        self.assertEqual((result["backs"]["pixels"], result["behind"]["pixels"], result["back_objects"]), (1, 1, {"10": 1}))
        self.assertEqual(result["rows"]["own front pixels"]["kinds"]["same"], 1)
        self.assertEqual(result["unexplained"], [])

    def test_host_must_be_the_raycaster(self):
        for pick in ({"id": 20}, {"front": []}, {"id": 30, "instance": 1, "front": [[3, 5.0]]}):
            with self.subTest(pick), self.assertRaises(raycaster.BadOutput):
                self.compare(self.both(0, 5.0), **pick)


class Report(unittest.TestCase):
    def test_coverage_per_view(self):
        picks = [{"view": "flight 0", "set": group} for group, size in
                 zip(raycaster.SETS, (64, 64, 256, 256)) for _ in range(size)]
        raycaster.check_view(picks, 0)
        with self.assertRaises(raycaster.BadOutput):
            raycaster.check_view(picks, 1)
        with self.assertRaises(raycaster.BadOutput):
            raycaster.check_view(picks[:-1] + picks[:1], 0)

    def test_readme_matches_counts(self):
        report = json.loads((HERE / "raycaster.json").read_text())
        readme = (HERE / "README.md").read_text()
        for table in raycaster.tables(report).strip().split("\n\n"):
            self.assertIn(table, readme)
        self.assertNotIn("unexplained", report["worst"])


if __name__ == "__main__":
    unittest.main()
