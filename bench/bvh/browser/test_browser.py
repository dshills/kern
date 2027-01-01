"""Tests of browser.py: python3 -m unittest discover bench/bvh/browser"""
import json
from pathlib import Path
import struct
import subprocess
import tempfile
import unittest

import browser

HERE = Path(__file__).resolve().parent
INSTALLED = (browser.ROOT / "examples/web-graphics/node_modules/playwright").is_dir()


def record(arrangement):
    phases = {name: 2.0 for name in browser.PHASES[arrangement]}
    ready = 2.0 * len(phases)
    return {"arrangement": arrangement, "triangles": 2, "mesh_bytes": 9, "clock_step": 0.1, "isolated": False, "visible": "visible",
            "idle_frames": [16.0 * i for i in range(browser.IDLE_FRAMES + 1)], "ready": ready, "first_answer": ready + 0.5,
            "phases": phases, "frames": [-1.0, 3.0, ready + 1], "query": [0.1] * browser.ROUNDS, "chrome": "1"}


class Parsing(unittest.TestCase):
    def test_whole(self):
        for a in browser.ARRANGEMENTS:
            self.assertEqual(browser.parse(json.dumps(record(a)), a)["ready"], 2 * len(browser.PHASES[a]))

    def test_refused(self):
        good = record("clone")
        for name, change in {
            "another arrangement": {"arrangement": "transfer"}, "a phase missing": {"phases": {"open": 18.0}},
            "phases that do not add up": {"phases": {**good["phases"], "build": 9.0}},
            "a negative phase": {"phases": {**good["phases"], "build": -2.0, "load": 6.0}},
            "an answer before the tree": {"first_answer": 1.0}, "a hidden page": {"visible": "hidden"},
            "a round missing": {"query": [0.1]}, "no time": {"query": [0] * browser.ROUNDS},
            "an idle frame missing": {"idle_frames": [0, 1]}, "frames out of order": {"frames": [-1.0, 4.0, 3.0, 19.0]},
            "frames that start late": {"frames": [1.0, 19.0]}, "frames that stop early": {"frames": [-1.0, 3.0]},
            "a frame too many": {"frames": [-1.0, 19.0, 35.0]}, "no number": {"ready": "x"}, "an extra record": {"more": 1},
        }.items():
            with self.subTest(name), self.assertRaises(browser.BadOutput):
                browser.parse(json.dumps({**good, **change}), "clone")
        for text in ("", "[]", "{}"):
            with self.subTest(text), self.assertRaises(browser.BadOutput):
                browser.parse(text, "clone")


class Frames(unittest.TestCase):
    def test_late(self):
        run = {**record("same"), "frames": [0.0, 16.0, 40.0, 65.0, 81.0]}
        self.assertEqual(browser.usual(run), 16)
        self.assertEqual(browser.late(run), 1)  # 25 is late, 24 is not yet


@unittest.skipUnless(INSTALLED, "needs npm --prefix examples/web-graphics ci")
class Programs(unittest.TestCase):
    def measure(self, tmp, arrangement, edit=lambda html: html):
        page, module, file, out = (Path(tmp) / name for name in ("page.html", "module", "input", "out"))
        subprocess.run(["node", HERE / "bundle.mjs", page], check=True, timeout=60)
        page.write_text(edit(page.read_text()))
        module.write_bytes(b"none")
        # a triangle and 128 rays
        file.write_bytes(struct.pack("<3Q", 1, 3, 128) + bytes(3 * 24 + 128 * 48) + struct.pack("<3I", 0, 1, 2))
        done = subprocess.run(["node", HERE / "chrome.mjs", page, module, file, out, arrangement, "0", "128", "128"],
                              capture_output=True, text=True, timeout=60)
        self.assertNotEqual(done.returncode, 0)
        self.assertEqual(done.stdout, "")
        self.assertFalse(out.exists())
        return done.stderr

    def test_worker_error_ends_the_run(self):
        """An exception in the worker must fail the run, not hang it."""
        with tempfile.TemporaryDirectory() as tmp:
            error = self.measure(tmp, "clone")
            self.assertIn("the worker failed", error)
            self.assertIn("WebAssembly.Module()", error)

    def test_usage(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertIn("bad arguments", self.measure(tmp, "elsewhere"))

    def test_page_stands_alone(self):
        with tempfile.TemporaryDirectory() as tmp:
            page = Path(tmp) / "page.html"
            subprocess.run(["node", HERE / "bundle.mjs", page], check=True, timeout=60)
            html = page.read_text()
            found = [word for word in ("node:", "process.", "hrtime", "require(", "src=", "http") if word in html]
            self.assertEqual(found, [])


class Report(unittest.TestCase):
    def setUp(self):
        self.report = json.loads((HERE / "m4-pro.json").read_text())

    def test_readme_matches_samples(self):
        readme = (HERE / "README.md").read_text()
        for table in browser.tables(self.report).strip().split("\n\n"):
            self.assertIn(table, readme)

    def test_samples_are_of_these_sources(self):
        names = [HERE / n for n in ("page.mjs", "chrome.mjs", "bundle.mjs", "port.mjs", "clock.mjs")]
        for path in (*names, HERE.parent / "worker/worker.mjs", HERE.parent / "worker/picker.mjs"):
            self.assertEqual(self.report["sources_sha256"][str(path.relative_to(browser.ROOT))], browser.picking.sha256(path), path.name)


if __name__ == "__main__":
    unittest.main()
