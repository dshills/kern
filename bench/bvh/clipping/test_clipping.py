"""Tests of the clipping cases: python3 -m unittest discover bench/bvh/clipping

The comparison itself needs three. It is skipped unless the package is
installed in examples/web-graphics or THREE names its directory.
"""
import json
import os
from pathlib import Path
import tempfile
import unittest

import clipping

HERE = Path(__file__).resolve().parent
THREE = Path(os.environ.get("THREE", clipping.raycaster.HOST / "node_modules/three"))


class Comparison(unittest.TestCase):
    @unittest.skipUnless(THREE.is_dir(), "three is not installed")
    def test_every_answer(self):
        three, _ = clipping.raycaster.find_three(THREE)
        with tempfile.TemporaryDirectory() as tmp:
            report, wrong = clipping.run(Path(tmp), None, three, smoke=True)
        self.assertEqual(wrong, [])
        kept = json.loads((HERE / "results.json").read_text())
        # The host can round either way on a plane. Check the case list
        # and the bounded picker here. cases.mjs supplies the other oracles.
        def bounded(rows):
            return [(row["name"], row["clip"]) for row in rows]
        self.assertEqual(bounded(report["cases"]), bounded(kept["cases"]))


class Report(unittest.TestCase):
    def test_readme_matches_results(self):
        readme = (HERE / "README.md").read_text()
        for table in clipping.tables(json.loads((HERE / "results.json").read_text())).strip().split("\n\n"):
            self.assertIn(table, readme)


if __name__ == "__main__":
    unittest.main()
