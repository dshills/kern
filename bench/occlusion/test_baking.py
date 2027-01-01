"""Tests of baking.py: python3 -m unittest discover bench/occlusion"""
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

import baking

HERE = Path(__file__).resolve().parent
REPORT = HERE / "m4-pro.json"


class Parsing(unittest.TestCase):
    def test_whole(self):
        records = baking.parse("whole 500000 64 1000 158293 1961\nspin 2 vessel 10 1000 2000 3000 4000\ndone\n")
        self.assertEqual(records[0], {"kind": "whole", "distance": 0.5, "samples": 64, "vertices": 1000, "mean": 0.158293, "rounding": 0.001961})
        self.assertEqual(records[1], {"kind": "spin", "exhibit": 2, "what": "vessel", "count": 10, "mean": .001, "p95": .002, "p99": .003, "max": .004})

    def test_refused(self):
        for name, text in {"empty": "", "cut short": "floor-time 1 2\n", "an error": "error a check failed\n", "nothing": "done\n",
                           "another kind": "speed 1\ndone\n", "too few": "floor-time 1\ndone\n", "too many": "floor-time 1 2 3\ndone\n"}.items():
            with self.subTest(name), self.assertRaises(baking.BadOutput):
                baking.parse(text)


class Storage(unittest.TestCase):
    def test_sizes(self):
        s = baking.storage(bytes(range(256)) * 40)
        self.assertEqual(s["raw"], 10240)
        self.assertLess(s["packed"], 1000)
        self.assertLess(s["packed_64"], 1000)


class Checks(unittest.TestCase):
    """The recommendation's premises are checked, so breaking one must fail."""

    def setUp(self):
        self.report = json.loads(REPORT.read_text())

    def test_committed(self):
        baking.check(self.report)
        readme = (HERE / "README.md").read_text()
        for table in baking.tables(self.report).strip().split("\n\n"):
            self.assertIn(table.strip(), readme)

    def test_broken(self):
        def neighbor(r):
            baking.pick(r, "moving", what="exhibits", distance=0.5)[0]["max"] = 1e-6

        def far_neighbor(r):
            baking.pick(r, "moving", what="exhibits", distance=2.0)[0]["max"] = 0.01

        def crowded(r):
            baking.pick(r, "spacing")[0]["spacing"] = 2.0

        def uneven(r):
            baking.pick(r, "profile", distance=0.5)[3]["max"] = 0.01

        for change in (neighbor, far_neighbor, crowded, uneven):
            with self.subTest(change.__name__):
                report = json.loads(json.dumps(self.report))
                change(report)
                with self.assertRaises(SystemExit):
                    baking.check(report)


@unittest.skipUnless(shutil.which("node"), "needs Node")
class Program(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.work = Path(cls.tmp.name)
        cls.binary, cls.scene, cls.about = baking.prepare(cls.work, None)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def test_smoke(self):
        """Every study runs, the program's own checks pass, and so do ours."""
        records, walls, load = baking.measure(self.binary, self.scene, self.work, True, 16, 4)
        self.assertEqual({r["kind"] for r in records}, set(baking.RECORDS) - {"error"})
        baking.check({"records": records})
        self.assertEqual(self.about["frame_bytes"], json.loads(REPORT.read_text())["scene"]["frame_bytes"])

    def test_threads(self):
        """The bake does not depend on the number of threads."""
        for threads in (1, 4):
            baking.program(self.binary, "bake", self.scene, 500000, 4, threads, self.work / f"t{threads}")
        self.assertEqual((self.work / "t1").read_bytes(), (self.work / "t4").read_bytes())

    def test_capture(self):
        for name in ("a", "b"):
            baking.program(self.binary, "bake", self.scene, 500000, 2, 4, self.work / name)
        out = self.work / "pictures"
        out.mkdir()
        records = baking.program(self.binary, "capture", self.scene, 3, self.work / "a", self.work / "b", 48, 30, 1, 4, 4, out)
        self.assertEqual({r["mode"] for r in records}, set(baking.MODES) - {"reference"})
        self.assertEqual(len(list(out.glob("close-*.png"))), 13)
        (self.work / "a").write_bytes(b"short")
        with self.assertRaisesRegex(SystemExit, "another scene"):
            baking.program(self.binary, "capture", self.scene, 3, self.work / "a", self.work / "b", 48, 30, 1, 4, 4, out)

    def test_changed_gallery(self):
        """A patch that no longer fits says so."""
        code = f"import {{patched}} from {json.dumps((HERE / 'scene.mjs').as_uri())}; patched('a b','c','d')"
        done = subprocess.run(["node", "--input-type=module", "-e", code], capture_output=True, text=True)
        self.assertNotEqual(done.returncode, 0)
        self.assertIn("The gallery has changed", done.stderr)


if __name__ == "__main__":
    unittest.main()
