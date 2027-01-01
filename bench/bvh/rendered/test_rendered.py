"""Tests of rendered.py: python3 -m unittest discover bench/bvh/rendered"""
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

import rendered

HERE, browser = Path(__file__).resolve().parent, rendered.browser
INSTALLED = (rendered.GRAPHICS / "node_modules/esbuild").is_dir()


def record(renderer, arrangement):
    city = {"backend": renderer, "device": "a card", "fallback": False, "header": f"● {renderer.upper()}  /  wasm32", "frames": 100,
            "missed": 0, "least_triangles": 200_000, "draw": 0.5, "covered": 0.6, "colors": 9000, "changed": 30.0}
    idle = [16.0 * i for i in range(browser.IDLE_FRAMES + 1)]
    if arrangement == "baseline":
        return {"arrangement": arrangement, "visible": "visible", "idle_frames": idle, "frames": [-1.0, 150.0, 301.0], "chrome": "1", "city": city}
    city["picks"] = {"asked": rendered.PICKS, "hits": 200, "nodes": 30, "wrong": []}
    phases = {name: 2.0 for name in browser.PHASES[arrangement]}
    ready = 2.0 * len(phases)
    return {"arrangement": arrangement, "triangles": 2, "mesh_bytes": 9, "clock_step": 0.1, "isolated": False, "visible": "visible",
            "idle_frames": idle, "ready": ready, "first_answer": ready + 0.5, "phases": phases, "frames": [-1.0, 3.0, ready + 1],
            "query": [0.1] * browser.ROUNDS, "chrome": "1", "city": city}


class Parsing(unittest.TestCase):
    def refused(self, run, renderer, arrangement):
        with self.assertRaises(rendered.BadOutput):
            rendered.parse(json.dumps(run), renderer, arrangement)

    def test_whole(self):
        for renderer, arrangement in rendered.CELLS:
            run = rendered.parse(json.dumps(record(renderer, arrangement)), renderer, arrangement)
            self.assertEqual(run["city"]["backend"], renderer)

    def test_city_refused(self):
        good = record("webgpu", "same")
        picks = good["city"]["picks"]
        for name, change in {
            "another backend": {"backend": "webgl2"}, "another header": {"header": "● WEBGL2  /  wasm32"},
            "a fallback": {"fallback": True}, "no device": {"device": ""}, "software": {"device": "Google SwiftShader"},
            "a frame without a draw": {"missed": 1}, "few frames": {"frames": 3}, "a draw without time": {"draw": 0},
            "a part of the city": {"least_triangles": 90_000}, "an empty picture": {"covered": 0.0}, "one color": {"colors": 1},
            "a still picture": {"changed": 0.0}, "a wrong pick": {"picks": {**picks, "wrong": [[0, 0, 300, 301]]}},
            "a pick missing": {"picks": {**picks, "asked": 1}}, "only sky": {"picks": {**picks, "hits": 0}},
            "one building": {"picks": {**picks, "nodes": 1}}, "an extra record": {"more": 1},
        }.items():
            with self.subTest(name):
                self.refused({**good, "city": {**good["city"], **change}}, "webgpu", "same")
        self.refused({k: v for k, v in good.items() if k != "city"}, "webgpu", "same")
        self.refused({**good, "first_answer": 1.0}, "webgpu", "same")  # what browser.parse refuses

    def test_baseline_refused(self):
        good = record("webgl2", "baseline")
        for name, change in {"hidden": {"visible": "hidden"}, "an idle frame missing": {"idle_frames": [0, 1]},
                             "a short window": {"frames": [-1.0, 299.0]}, "a late start": {"frames": [1.0, 301.0]},
                             "a frame too many": {"frames": [-1.0, 301.0, 317.0]}, "another arrangement": {"arrangement": "same"}}.items():
            with self.subTest(name):
                self.refused({**good, **change}, "webgl2", "baseline")
        for text in ("", "[]", "{}"):
            with self.subTest(text), self.assertRaises(rendered.BadOutput):
                rendered.parse(text, "webgl2", "baseline")


class Parts(unittest.TestCase):
    def test_parts(self):
        run = {"ready": 50, "phases": {"adopt": 3, "notify": 1}, "frames": [-1, 16, 33, 49, 70]}
        # the tree leaves the worker at 46, in the gap from 33 to 49
        self.assertEqual(rendered.parts(run), {"post": [17], "build": [17], "back": [16, 21]})
        with self.assertRaises(rendered.BadOutput):
            rendered.parts({**run, "frames": [-1, 70]})


@unittest.skipUnless(INSTALLED, "needs npm --prefix examples/web-graphics ci")
class Weaving(unittest.TestCase):
    def test_weave(self):
        """Both pages go in whole, and the demo's is only added to."""
        with tempfile.TemporaryDirectory() as tmp:
            scene, page, out = (Path(tmp) / n for n in ("scene.html", "page.html", "out.html"))
            head, body, end = "<!doctype html><meta>", "<title>t</title><script>'demo'</script>\n", "</html>\n<!-- license -->\n"
            scene.write_text(head + body + end)
            subprocess.run(["node", browser.HERE / "bundle.mjs", page], check=True, timeout=60)
            weave = ["node", HERE / "weave.mjs", scene, page, out]
            subprocess.run([*weave, "webgl2"], check=True, timeout=60)
            html = out.read_text()
            self.assertTrue(html.startswith(head) and html.endswith(end) and body in html)
            self.assertIn("?renderer=webgl2", html)
            source = page.read_text()
            self.assertIn(source[source.index('<input type="file" id="module">'):source.rindex("</html>")], html)
            self.assertNotEqual(subprocess.run([*weave, "auto"], capture_output=True, timeout=60).returncode, 0)


class Report(unittest.TestCase):
    def setUp(self):
        self.report = json.loads((HERE / "m4-pro.json").read_text())

    def test_readme_matches_samples(self):
        readme = (HERE / "README.md").read_text()
        for table in rendered.tables(self.report).strip().split("\n\n"):
            self.assertIn(table, readme)

    def test_samples_hold(self):
        for cell in rendered.CELLS:
            for run in self.report["samples"][" ".join(cell)]:
                rendered.check_city(run["city"], *cell)

    def test_samples_are_of_these_sources(self):
        for path in (HERE / "city.mjs", HERE / "weave.mjs", browser.HERE / "page.mjs", browser.HERE / "chrome.mjs"):
            self.assertEqual(self.report["sources_sha256"][str(path.relative_to(rendered.ROOT))], rendered.picking.sha256(path), path.name)


if __name__ == "__main__":
    unittest.main()
