"""Tests of traversal.py: python3 -m unittest discover bench/bvh"""
import json
from pathlib import Path
import unittest

import run
import traversal

HERE = Path(__file__).resolve().parent


def text():
    lines = ["tree 500 500 301 151 500"]
    lines += [f"count {p} 4 {2 if p in ('coherent', 'scattered') else 0} 44 20 8 24 3 2 5 9 22 20 10"
              for p in run.PATTERNS]
    return "\n".join(lines + ["done", ""])


def parse(s):
    return traversal.parse(s, "soup", 4, 1)


class Parsing(unittest.TestCase):
    def test_whole(self):
        case = parse(text())
        self.assertEqual(case["tree"]["nodes"], 301)
        self.assertEqual(case["counts"]["miss"]["tests"], 24)
        self.assertEqual(case["counts"]["miss"]["pierced"], 10)

    def test_refused(self):
        whole = text()
        miss = "count miss 4 0 44 20 8 24 3 2 5 9 22 20 10"
        self.assertIn(miss, whole)
        for name, bad in {
            "empty": "",
            "cut short": whole.replace("done\n", ""),
            "no tree": whole.replace("tree 500 500 301 151 500\n", ""),
            "a pattern missing": whole.replace(miss + "\n", ""),
            "a pattern twice": whole.replace("count miss", "count outside"),
            "a field missing": whole.replace(miss, miss[:-3]),
            "other rays": whole.replace("count miss 4", "count miss 5"),
            "a box uncounted": whole.replace(miss, miss.replace(" 44 ", " 43 ")),
            "fewer tests than needed": whole.replace(miss, miss.replace(" 24 ", " 19 ")),
            "fewer nodes than needed": whole.replace(miss, miss.replace(" 22 ", " 29 ")),
            "an error": whole.replace("done", "error a wrong answer or an impossible count\ndone"),
        }.items():
            with self.subTest(name), self.assertRaises(run.BadOutput):
                parse(bad)


class Walk(unittest.TestCase):
    def test_same_search(self):
        counting = (HERE / "traversal.kern").read_text()
        library = (run.ROOT / "std/bvh.kern").read_text()
        traversal.check_walk(counting, library)
        # valid searches with the same answers, but not that of std/bvh
        for old, new in {"if r.start < l.start {": "if r.start > l.start {",
                         "more = starts[depth] <= best.t": "more = true"}.items():
            self.assertEqual(counting.count(old), 1)
            with self.subTest(new), self.assertRaises(SystemExit):
                traversal.check_walk(counting.replace(old, new), library)
        # a library whose nearest_in is no longer a two-sided search of this loop
        for old, new in {"more = starts[depth] <= best.t": "more = true",
                         "return search[EitherSide](": "return search[FrontSide](",
                         "for EitherSide { func takes(front: bool) -> bool { return true }":
                             "for EitherSide { func takes(front: bool) -> bool { return front }",
                         " && S.takes(hit.front)": "",
                         "hit.t >= start && (hit.t": "S.takes(hit.front) && hit.t >= start && (hit.t"}.items():
            self.assertEqual(library.count(old), 1)
            with self.subTest(new), self.assertRaises(SystemExit):
                traversal.check_walk(counting, library.replace(old, new))


class Times(unittest.TestCase):
    def setUp(self):
        self.report = {"std_bvh_sha256": "a", "picking_sha256": "b", "cases": [parse(text())]}
        case = {"shape": "soup", "triangles": 500, "rays": 4,
                "hits": {p: 2 if p in ("coherent", "scattered") else 0 for p in run.PATTERNS},
                "pairs": {p: [["scan", 4000, 40, 3520]] for p in run.PATTERNS}}
        self.times = {"std_bvh_sha256": "a", "picking_sha256": "b", "cases": [case]}

    def test_joined(self):
        # 3520 ns / 8 passes / 4 rays, and 11 boxes a ray
        self.assertIn("| 110 ns | 10 ns |", traversal.tables(self.report, self.times))

    def test_other_code_or_rays(self):
        with self.assertRaises(run.BadOutput):
            traversal.tables(self.report, {**self.times, "picking_sha256": "c"})
        self.times["cases"][0]["hits"]["miss"] = 1
        with self.assertRaises(run.BadOutput):
            traversal.tables(self.report, self.times)


class Report(unittest.TestCase):
    def test_readme_matches_counts(self):
        report = json.loads((HERE / "traversal.json").read_text())
        times = json.loads((HERE / "m4-pro.json").read_text())
        made = traversal.tables(report, times).splitlines()
        readme = (HERE / "README.md").read_text().splitlines()
        # the README shows some of the rows, straight after the table's head
        rows = readme[readme.index(made[0]):]
        rows = rows[:rows.index("")]
        self.assertGreater(len(rows), 20)
        for row in rows:
            self.assertIn(row, made)


if __name__ == "__main__":
    unittest.main()
