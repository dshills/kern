"""Tests of block.py: python3 -m unittest discover bench/bvh/block"""
import json
from pathlib import Path
import unittest

import block

HERE = Path(__file__).resolve().parent
RAYS, ROUNDS, BUILDS = 8, 2, 2


def checked():
    lines = ["mesh block 100 300 13600 60", "work 40500 20250", "flat 1", "shape 0 79", "shape 12 15", "shape 13 5"]
    for p in block.PATTERNS:
        lines += [f"rays {p} 8 4", *[f"search {p} {10 * i} {i} {i % 2}" for i in range(RAYS)],
                  f"tested {p} 0 21", f"tested {p} 13 7"]
    return "\n".join(lines + ["done", ""])


def timed():
    lines = ["build 0 1000", "build 1 3000", "timed 2"]
    lines += [f"pair {p} {i} {'tree' if i else 'scan'} 4000 40 160" for i in range(ROUNDS) for p in block.PATTERNS]
    return "\n".join(lines + ["done", ""])


def parse(a, b):
    return block.parse(a, b, "block", RAYS, ROUNDS, BUILDS)


class Parsing(unittest.TestCase):
    def test_whole(self):
        case = parse(checked(), timed())
        self.assertEqual((case["triangles"], case["nodes"], case["expected"]), (100, 60, [40.5, 20.25]))
        work = case["work"]["aimed"]
        self.assertEqual((work["hits"], work["tests"], work["tested"]), (4, [3.5, 7, 7], {"0": 21, "13": 7}))
        self.assertEqual(case["pairs"]["picture"][1], ["tree", 4000, 40, 160])

    def test_refused(self):
        a, b = checked(), timed()
        for name, bad in {
            "checks cut short": (a.replace("done\n", ""), b),
            "times cut short": (a, b.replace("done\n", "")),
            "an error": (a.replace("done", "error the tree and the scan differ\ndone"), b),
            "another mesh": (a.replace("mesh block", "mesh torus"), b),
            "a triangle lost": (a.replace("shape 0 79", "shape 0 78"), b),
            "no such class": (a.replace("shape 13", "shape 36"), b),
            "a ray missing": (a.replace("search aimed 70 7 1\n", ""), b),
            "a hit missing": (a.replace("rays aimed 8 4", "rays aimed 8 3"), b),
            "a test missing": (a.replace("tested aimed 13 7", "tested aimed 13 6"), b),
            "a pattern missing": (a.replace("rays pointer 8 4\n", ""), b),
            "a round missing": (a, b.replace("pair aimed 1 tree 4000 40 160\n", "")),
            "a build missing": (a, b.replace("build 1 3000\n", "")),
            "no time passed": (a, b.replace("aimed 1 tree 4000 40", "aimed 1 tree 4000 0")),
            "other rays timed": (a, b.replace("timed 2", "timed 8")),
            "no number": (a.replace("flat 1", "flat x"), b),
        }.items():
            with self.subTest(name), self.assertRaises(block.BadOutput):
                self.assertNotEqual(bad, (a, b), "the case changes nothing")
                parse(*bad)


class Classes(unittest.TestCase):
    def test_shares(self):
        shapes = parse(checked(), timed())["shapes"]
        self.assertAlmostEqual(block.share(shapes, block.needle_like), 20 / 99)
        self.assertAlmostEqual(block.share(shapes, block.askew), 5 / 99)
        self.assertEqual(block.share({}, block.askew), 0)

    def test_numbering_covers_every_class_once(self):
        found = {(block.thin(k), block.long(k), block.loose(k)) for k in range(block.CLASSES)}
        self.assertEqual(found, {(a, b, c) for a in range(4) for b in range(3) for c in range(3)})
        # short, or stout, is not needle-like
        self.assertFalse(block.needle_like(29 - 2) or block.needle_like(8))

    def test_spread(self):
        self.assertEqual(block.spread(range(1, 101)), [50.5, 95, 100])


class Sources(unittest.TestCase):
    def test_picking_gives_way(self):
        source = block.joined_source()
        self.assertNotIn("func main()", source)
        self.assertIn("func picking_main() -> i32 {", source)


class Report(unittest.TestCase):
    def test_readme_matches_samples(self):
        report = json.loads((HERE / "m4-pro.json").read_text())
        readme = (HERE / "README.md").read_text()
        for table in block.tables(report).strip().split("\n\n"):
            self.assertIn(table, readme)


if __name__ == "__main__":
    unittest.main()
