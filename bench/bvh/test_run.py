"""Tests of run.py: python3 -m unittest discover bench/bvh"""
import json
from pathlib import Path
import unittest

import run

HERE = Path(__file__).resolve().parent


def text(rounds=2, builds=2):
    lines = [f"build {i} {1000 * (i + 1)}" for i in range(builds)]
    lines.append("mesh soup 500 1500 68000")
    lines += [f"rays {p} 4 {2 if p in ('coherent', 'scattered') else 0}" for p in run.PATTERNS]
    for i in range(rounds):
        # a burst of load slows all of round 1 threefold
        k = 3 if i == 1 else 1
        first = "tree" if i % 2 else "scan"
        lines += [f"pair {p} {i} {first} {4000 * k} {40 * k} {160 * k}" for p in run.PATTERNS]
    return "\n".join(lines + ["done", ""])


def parse(s, rounds=2, builds=2):
    return run.parse(s, "soup", 4, rounds, builds)


class Parsing(unittest.TestCase):
    def test_whole(self):
        case = parse(text())
        self.assertEqual(case["triangles"], 500)
        self.assertEqual(case["build_ns"], [1000, 2000])
        self.assertEqual(case["pairs"]["miss"][1], ["tree", 12000, 120, 480])

    def test_refused(self):
        whole = text()
        for name, bad in {
            "cut short": whole.replace("done\n", ""),
            "empty": "",
            "a round missing": whole.replace("pair miss 1 tree 12000 120 480\n", ""),
            "a round twice": whole.replace("pair miss 1", "pair miss 0"),
            "a build missing": whole.replace("build 1 2000\n", ""),
            "a pattern missing": whole.replace("rays outside 4 0\n", ""),
            "other rays": whole.replace("rays miss 4", "rays miss 5"),
            "no time passed": whole.replace("pair miss 1 tree 12000 120", "pair miss 1 tree 12000 0"),
            "another mesh": whole.replace("mesh soup", "mesh torus"),
            "an error": whole.replace("done", "error the tree and the scan differ\ndone"),
        }.items():
            with self.subTest(name), self.assertRaises(run.BadOutput):
                parse(bad)


class Statistics(unittest.TestCase):
    def test_pairs_cancel_load(self):
        s = run.summary(parse(text()), "scattered")
        self.assertEqual((s["ratio"], s["low"], s["high"]), (100, 100, 100))
        self.assertEqual((s["hits"], s["scan"], s["tree"], s["again"]), (0.5, 2000, 20, 10))

    def test_numbers(self):
        self.assertEqual(run.time_text(1234567), "1.23 ms")
        self.assertEqual(run.time_text(12.34), "12.3 ns")
        self.assertEqual(run.count_text(12345), "12,000")
        self.assertEqual(run.count_text(4.56), "4.6")


class Report(unittest.TestCase):
    def test_readme_matches_samples(self):
        report = json.loads((HERE / "m4-pro.json").read_text())
        readme = (HERE / "README.md").read_text()
        for table in run.tables(report).strip().split("\n\n"):
            self.assertIn(table, readme)


if __name__ == "__main__":
    unittest.main()
