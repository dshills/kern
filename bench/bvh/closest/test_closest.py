import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from run import HERE, parse


class Closest(unittest.TestCase):
    sample = "build 0 123\nverified 128 54\nnear 0 50 10\nfar 0 60 20\ndone\n"

    def test_pairs(self):
        case = parse(self.sample, 8, 32, 1)
        self.assertEqual(case["build_ns"], [123])
        self.assertEqual(case["near"], [["scan", 50, 10]])
        self.assertEqual(case["far"], [["tree", 60, 20]])

    def test_rejects_bad_records(self):
        for old, new in [("54", "55"), ("128", "127"), ("123", "0"),
                         ("near 0", "near 1"), ("60 20", "60 -1"),
                         ("done", ""), ("done", "done\ndone")]:
            with self.subTest(old=old), self.assertRaises(ValueError):
                parse(self.sample.replace(old, new), 8, 32, 1)

    def test_native(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "samples.json"
            runner = [sys.executable, HERE / "run.py"]
            output = subprocess.check_output([*runner, "--smoke", "-o", path], cwd=directory)
            self.assertEqual(output, subprocess.check_output([*runner, "--show", path]))
            cases = json.loads(path.read_text())["cases"]
            self.assertEqual([c["triangles"] for c in cases], [128, 512])
            for case in cases:
                self.assertEqual([p[0] for p in case["near"]], ["scan", "tree"])
                self.assertEqual([p[0] for p in case["far"]], ["tree", "scan"])


if __name__ == "__main__":
    unittest.main()
