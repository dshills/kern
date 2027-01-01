"""Tests of wasm.py: python3 -m unittest discover bench/bvh/wasm"""
import json
from pathlib import Path
import struct
import unittest

import wasm

HERE = Path(__file__).resolve().parent
ROUNDS, BUILDS = 2, 2


def output(engine):
    lines = ["build 0 900", "build 1 800", "mesh 2 4 1"]
    if engine == "wasm32":
        lines.append("memory 10 100 20 30 40")
    for n in range(ROUNDS):
        for side in (0, 1):
            lines += [f"pass {s} {side} {n} 50 400" for s in range(len(wasm.SETS))] + [f"plain {side} {n} 7000"]
            if engine == "wasm32":
                lines.append(f"calls {side} {n} 60")
    return "\n".join(lines + ["done", ""])


def answer(triangle=wasm.MISS, front=0, t=0.0):
    return triangle, front, t, 0.0, 0.0, 0.0


# a front; a back with a front behind it; a back alone; a miss
BOTH = [answer(0, 1, 2.0), answer(1, 0, 1.0), answer(1, 0, 1.0), answer()]
FRONTS = [answer(0, 1, 2.0), answer(0, 1, 2.0), answer(), answer()]
SETS = {"one": 1, "rest": 3}


def file(both=BOTH, fronts=FRONTS, pad=0):
    tree = bytes(range(wasm.NODE)) + 2 * (bytes(76) + bytes([pad] * 4))
    return tree + b"".join(struct.pack("<II4d", *a) for a in both + fronts)


class Parsing(unittest.TestCase):
    def test_whole(self):
        for engine in wasm.ENGINES:
            run = wasm.parse(output(engine), engine, ROUNDS, BUILDS)
            self.assertEqual((run["build"], run["mesh"]), ([900, 800], [2, 4, 1]))
            self.assertEqual(run["pass"]["pixels fronts"], [[50, 400]] * 2)
            self.assertEqual(run["calls"], {"both": [60, 60], "fronts": [60, 60]} if engine == "wasm32" else {})

    def test_refused(self):
        whole = output("wasm32")
        for name, bad in {
            "cut short": whole.replace("done\n", ""),
            "an error": whole.replace("done", "error the build failed\ndone"),
            "a build missing": whole.replace("build 1 800\n", ""),
            "a pass missing": whole.replace("pass 4 1 1 50 400\n", ""),
            "a set missing": whole.replace("pass 4 1 0 50 400\n", "").replace("pass 4 1 1 50 400\n", ""),
            "no such set": whole.replace("pass 4 1 1", "pass 5 1 1"),
            "a plain test missing": whole.replace("plain 1 1 7000\n", ""),
            "calls missing": whole.replace("calls 1 1 60\n", ""),
            "no memory": whole.replace("memory 10 100 20 30 40\n", ""),
            "no time passed": whole.replace("pass 4 1 1 50", "pass 4 1 1 0"),
            "no number": whole.replace("mesh 2", "mesh x"),
        }.items():
            with self.subTest(name), self.assertRaises(wasm.BadOutput):
                self.assertNotEqual(bad, whole, "the case changes nothing")
                wasm.parse(bad, "wasm32", ROUNDS, BUILDS)
        with self.assertRaises(wasm.BadOutput):
            wasm.parse(whole, "native", ROUNDS, BUILDS)


class Comparing(unittest.TestCase):
    def test_same(self):
        for other in (file(), file(pad=7)):
            self.assertEqual(wasm.compare(file(), other, 2, 1, 4), (BOTH, FRONTS))

    def test_any_bit_counts(self):
        good = file()
        for at, why in ((0, "nodes"), (wasm.NODE + 75, "triangles"), (wasm.NODE + 160, "ray 0 differs, both"), (len(good) - 1, "ray 3 differs, fronts")):
            bad = bytearray(good)
            bad[at] ^= 1
            with self.subTest(why), self.assertRaisesRegex(wasm.BadOutput, why):
                wasm.compare(good, bytes(bad), 2, 1, 4)
        with self.assertRaisesRegex(wasm.BadOutput, "size"):
            wasm.compare(good, good[:-40], 2, 1, 4)

    def test_sides(self):
        counts = wasm.sides(BOTH, FRONTS, SETS)
        self.assertEqual(counts["one"], {"rays": 1, "hits": 1, "back_first": 0, "front_behind": 0})
        self.assertEqual(counts["rest"], {"rays": 3, "hits": 2, "back_first": 2, "front_behind": 1})

    def test_sides_refused(self):
        for name, i, bad in (
            ("a front changed", 0, answer(0, 1, 3.0)),
            ("a back among the fronts", 1, answer(0, 0, 2.0)),
            ("a front before the nearest hit", 1, answer(0, 1, 0.5)),
            ("a hit out of nothing", 3, answer(0, 1, 2.0)),
        ):
            with self.subTest(name), self.assertRaisesRegex(wasm.BadOutput, "contradict"):
                wasm.sides(BOTH, FRONTS[:i] + [bad] + FRONTS[i + 1:], SETS)
        # rays that meet no backs would prove nothing
        with self.assertRaisesRegex(wasm.BadOutput, "no ray"):
            wasm.sides(BOTH[:1], FRONTS[:1], {"one": 1})


class Report(unittest.TestCase):
    def test_readme_matches_samples(self):
        report = json.loads((HERE / "m4-pro.json").read_text())
        readme = (HERE / "README.md").read_text()
        for table in wasm.tables(report).strip().split("\n\n"):
            self.assertIn(table, readme)


if __name__ == "__main__":
    unittest.main()
