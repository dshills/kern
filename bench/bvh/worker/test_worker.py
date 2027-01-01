"""Tests of worker.py: python3 -m unittest discover bench/bvh/worker"""
import copy
import json
from pathlib import Path
import struct
import subprocess
import tempfile
import unittest

import worker

HERE = Path(__file__).resolve().parent
RAYS, SINGLES = 1030, 1028


def record(arrangement):
    parts = worker.PARTS if arrangement in worker.ASKS else ("latency",)
    phases = {name: 1.0 for name in worker.PHASES[arrangement]}
    queries = {part: [0.1, 0.2, 0.3, 0.4] for part in parts}
    return {"arrangement": arrangement, "triangles": 2, "mesh_bytes": 9, "idle_gap": 0.1, "ready": float(len(phases)),
            "first_answer": len(phases) + 0.5, "longest_gap": 1.0, "phases": phases, "steady": queries, "paced": copy.deepcopy(queries), "main_cpu": 0.01}


class Parsing(unittest.TestCase):
    def test_whole(self):
        for a in worker.ARRANGEMENTS:
            self.assertEqual(worker.parse(json.dumps(record(a)), a)["ready"], len(worker.PHASES[a]))

    def test_refused(self):
        def change(path, value):
            def apply(r):
                for key in path[:-1]:
                    r = r[key]
                if value is None:
                    del r[path[-1]]
                else:
                    r[path[-1]] = value
            return apply
        for name, edit in {
            "another arrangement": change(["arrangement"], "transfer"), "a record missing": change(["idle_gap"], None),
            "a phase missing": change(["phases", "post"], None), "a part missing": change(["paced", "back"], None),
            "phases that do not add up": change(["phases", "build"], 9.0), "a negative phase": change(["phases", "build"], -1.0),
            "an answer before the tree": change(["first_answer"], 1.0), "no time": change(["main_cpu"], 0),
            "quantiles out of order": change(["steady", "pick"], [0.2, 0.1, 0.3, 0.4]), "no number": change(["ready"], "x"),
        }.items():
            bad = record("clone")
            edit(bad)
            with self.subTest(name), self.assertRaises(worker.BadOutput):
                worker.parse(json.dumps(bad), "clone")
        for text in ("", "[]", "{}"):
            with self.subTest(text), self.assertRaises(worker.BadOutput):
                worker.parse(text, "clone")


class Comparing(unittest.TestCase):
    def setUp(self):
        answers = [struct.pack("<II4d", i, 1, i + 1.0, 0, 0, 0) for i in range(2 * RAYS)]
        self.native = bytes(worker.wasm.NODE + 2 * worker.wasm.TRIANGLE) + b"".join(answers)
        self.good = self.native + b"".join(answers[:SINGLES] + answers[RAYS:RAYS + SINGLES] + [answers[RAYS + worker.POINTER_FIRST]])

    def compare(self, output):
        worker.compare(self.native, output, 2, 1, RAYS, SINGLES)

    def test_same(self):
        self.compare(self.good)

    def test_any_bit_counts(self):
        whole = len(self.native)
        for at, why in ((0, "nodes"), (whole - 1, f"ray {RAYS - 1} differs, fronts"), (whole, "ray 0 asked alone differs, both"),
                        (whole + 40 * SINGLES + 41, "ray 1 asked alone differs, fronts"), (len(self.good) - 1, "first answer")):
            bad = bytearray(self.good)
            bad[at] ^= 1
            with self.subTest(why), self.assertRaisesRegex(worker.BadOutput, why):
                self.compare(bytes(bad))
        with self.assertRaisesRegex(worker.BadOutput, "size"):
            self.compare(self.good[:-40])


class Programs(unittest.TestCase):
    def test_worker_error_ends_the_run(self):
        """An exception in the worker must fail the run, not hang it."""
        with tempfile.TemporaryDirectory() as tmp:
            module, file, out = (Path(tmp) / name for name in ("module", "input", "out"))
            module.write_bytes(b"none")
            # a triangle and 128 rays
            file.write_bytes(struct.pack("<3Q", 1, 3, 128) + bytes(3 * 24 + 128 * 48) + struct.pack("<3I", 0, 1, 2))
            done = subprocess.run(["node", HERE / "bench.mjs", module, file, out, "clone", "0", "128", "128"],
                                  capture_output=True, text=True, timeout=60)
            self.assertNotEqual(done.returncode, 0)
            self.assertIn("WebAssembly.Module()", done.stderr)
            self.assertIn("worker.mjs", done.stderr)
            self.assertFalse(out.exists())

    def test_usage(self):
        done = subprocess.run(["node", HERE / "bench.mjs", "a", "b", "c", "elsewhere", "0", "128", "128"], capture_output=True, text=True, timeout=60)
        self.assertNotEqual(done.returncode, 0)
        self.assertIn("usage", done.stderr)


class Report(unittest.TestCase):
    def test_readme_matches_samples(self):
        report = json.loads((HERE / "m4-pro.json").read_text())
        readme = (HERE / "README.md").read_text()
        for table in worker.tables(report).strip().split("\n\n"):
            self.assertIn(table, readme)

    def test_samples_are_of_these_sources(self):
        report = json.loads((HERE / "m4-pro.json").read_text())
        for name in ("bench.mjs", "worker.mjs", "picker.mjs", "clock.mjs"):
            path = HERE / name
            self.assertEqual(report["sources_sha256"][str(path.relative_to(worker.ROOT))], worker.picking.sha256(path), name)


if __name__ == "__main__":
    unittest.main()
