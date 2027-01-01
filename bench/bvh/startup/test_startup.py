"""Tests of startup.py: python3 -m unittest discover bench/bvh/startup"""
import copy
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

import startup

HERE, browser = Path(__file__).resolve().parent, startup.browser
INSTALLED = (startup.rendered.GRAPHICS / "node_modules/playwright").is_dir()
TIMES = {"at_once": 150.0, "after": 201.0, "next": 231.0}  # when the mesh is collected


def record(renderer, arrangement):
    """A start with the first draw from 100 to 200 ms."""
    city = {"backend": renderer, "device": "a card", "fallback": False, "header": f"● {renderer.upper()}  /  wasm32", "frames": 100,
            "missed": 0, "least_triangles": 200_000, "draw": 0.5, "covered": 0.6, "colors": 9000, "changed": 30.0}
    frames = [50.0, 100.0, *(210.0 + 16 * i for i in range(64))]
    run = {"arrangement": arrangement, "mounted": 60.0, "first_draw": 200.0, "graphics_done": 205.0, "visible": "visible", "first_look": 1,
           "frames": frames, "idle_frames": [1300.0 + 16 * i for i in range(startup.IDLE_FRAMES + 1)],
           "first": {"generation": 60, "validation": 20, "cpu": 90, "submit": 30}, "triangles": None, "marks": {},
           "own_pick": 8.0, "own_pick_again": 6.0, "want": {"id": 301, "instance": 4294967295}, "city": city, "chrome": "1"}
    if arrangement != "baseline":
        t = TIMES[arrangement]
        run["marks"] = {"spawn": [t - 1, t], "collect": [t, t + 6], "post": [t + 6, t + 7], "adopt": [500.0, 502.0], "pick": [502.0, 502.5]}
        run.update(triangles=2, ties=[], draws_before=startup.WORKING.index(arrangement), got=dict(run["want"]), worker={"listening": t, "received": t + 8, "times": [t + 8, t + 9, t + 10, 498.0, 499.0],
                                                              "answered": 499.0, "heard": 500.0})
        city["picks"] = {"asked": startup.rendered.PICKS, "hits": 200, "nodes": 30, "wrong": []}
    return run


class Parsing(unittest.TestCase):
    def test_whole(self):
        for renderer, arrangement in startup.CELLS:
            with self.subTest(renderer=renderer, arrangement=arrangement):
                self.assertEqual(startup.parse(json.dumps(record(renderer, arrangement)), renderer, arrangement)["first_look"], 1)

    def test_refused(self):
        def put(*path):
            *way, last, value = path

            def change(run):
                for key in way:
                    run = run[key]
                run[last] = value
            return change
        for name, change in {
            "another arrangement": put("arrangement", "next"), "an extra record": put("more", 1), "hidden": put("visible", "hidden"),
            "a wrong first pick": put("got", "id", 302), "a wrong instance": put("got", "instance", 0),
            "a first pick of the sky": lambda r: (put("got", "id", 0)(r), put("want", "id", 0)(r)),
            "a tie that is none": put("ties", [[0.5, 0.5, 320, 321, 1e-6]]), "a tie elsewhere": lambda r: (
                put("got", "id", 302)(r), put("ties", [[0.5, 0.5, 301, 302, 0]])(r)),
            "another instance as a tie": lambda r: (put("got", "instance", 0)(r), put("ties", [[0, 0, 301, 301, 0]])(r)),
            "ties all over": put("ties", [[0.5, 0.5, 320, 321, 0]] * 19),
            "a late mesh": put("marks", "collect", [201.0, 206.0]), "a step missing": lambda r: r["marks"].pop("post"),
            "steps out of order": put("marks", "adopt", [150.0, 151.0]), "an idle frame missing": put("idle_frames", [0, 1]),
            "a short window": lambda r: put("frames", r["frames"][:40])(r), "no first draw": put("first_look", -1),
            "the draw in another frame": put("first_look", 2), "no time for a pick": put("own_pick", 0),
            "a frame without a draw": put("city", "missed", 1), "another backend": put("city", "backend", "webgl2"),
            "a part of the city": put("city", "least_triangles", 90_000), "an empty picture": put("city", "covered", 0),
            "a wrong pick in the picture": put("city", "picks", "wrong", [[0, 0, 300, 301]]),
        }.items():
            run = copy.deepcopy(record("webgpu", "at_once"))
            change(run)
            with self.subTest(name), self.assertRaises(startup.BadOutput):
                startup.parse(json.dumps(run), "webgpu", "at_once")
        for text in ("", "[]", "{}"):
            with self.subTest(text), self.assertRaises(startup.BadOutput):
                startup.parse(text, "webgpu", "baseline")

    def test_tie(self):
        """Another object is fine where the two coincide."""
        run = record("webgpu", "after")
        run["got"]["id"], run["ties"] = 302, [[0, 0, 301, 302, 1e-13]]
        startup.parse(json.dumps(run), "webgpu", "after")

    def test_time_of_the_mesh(self):
        """A run whose mesh was collected at another arrangement's time is refused."""
        for a in startup.WORKING:
            for b in startup.WORKING:
                run = {**record("webgl2", b), "arrangement": a}
                if a != b:
                    with self.subTest(a=a, b=b), self.assertRaises(startup.BadOutput):
                        startup.parse(json.dumps(run), "webgl2", a)


class Gaps(unittest.TestCase):
    def test_gaps(self):
        run = record("webgpu", "after")
        self.assertEqual(startup.first_gap(run), 110)
        self.assertEqual(startup.gap_at(run, 201), 110)  # the first task after the draw is still in its gap
        self.assertEqual(startup.gap_at(run, 210), 16)
        self.assertEqual(len(startup.later_gaps(run)), 63)
        self.assertEqual(startup.took(run, "collect", "post"), 7)


class Collecting(unittest.TestCase):
    def test_collect(self):
        """Instances are moved, numbered and owned in the order of the records."""
        code = """
        import {collect, owner} from './collect.mjs';
        const geometry = {op: 2, id: 7, stride: 6, vertices: Float32Array.of(1,2,3,0,0,1, 4,5,6,0,0,1, 7,8,10,0,0,1), indices: Uint32Array.of(0,1,2, 2,1,0)};
        const turned = [0,1,0,0, -1,0,0,0, 0,0,2,0, 10,20,30,1], plain = [1,0,0,0, 0,1,0,0, 0,0,1,0, 0,0,0,1];
        const mesh = collect([geometry, {op: 3, id: 1}, {op: 4, id: 30, parent: 0, geometry: 7},
          {op: 5, id: 31, parent: 0, geometry: 7, matrices: Float32Array.from([...plain, ...turned])}]);
        const refused = [{op: 6, id: 30}, {op: 1, id: 2}, {op: 4, id: 32, parent: 2, geometry: 7}].map(r => {
          try { collect([geometry, r]); return false; } catch { return true; } });
        console.log(JSON.stringify({positions: [...mesh.positions], indices: [...mesh.indices], triangles: mesh.triangles, refused,
          owners: [null, 0, 1, 2, 3, 4, 5].map(t => Object.values(owner(mesh, t === null ? null : {triangle: t})))}));"""
        done = subprocess.run(["node", "--input-type=module", "-e", code], cwd=HERE, capture_output=True, text=True, timeout=60, check=True)
        got, none = json.loads(done.stdout), 2**32 - 1
        self.assertEqual(got["positions"][:18], [1, 2, 3, 4, 5, 6, 7, 8, 10] * 2)
        self.assertEqual(got["positions"][18:], [8, 21, 36, 5, 24, 42, 2, 27, 50])
        self.assertEqual(got["indices"], [i + 3 * part for part in range(3) for i in (0, 1, 2, 2, 1, 0)])
        self.assertEqual(got["triangles"], 6)
        self.assertEqual(got["owners"], [[0, none], [30, none], [30, none], [31, 0], [31, 0], [31, 1], [31, 1]])
        self.assertEqual(got["refused"], [True] * 3)


class Depth(unittest.TestCase):
    def test_depth(self):
        code = """
        import {depth} from './depth.mjs';
        // three upright triangles that look to +z: node 1 at z 0, node 2 at z 0 and, turned round, at z 1
        const at = z => [-1,-1,z, 1,-1,z, 0,1,z], positions = Float64Array.from([...at(0), ...at(0), ...at(1)]);
        const mesh = {positions, indices: Uint32Array.of(0,1,2, 3,4,5, 6,8,7), from: [0, 1, 2], ids: [1, 2, 2]};
        const ray = [0, 0, 5, 0, 0, -2];
        console.log(JSON.stringify([depth(mesh, 1, ray), depth(mesh, 2, ray), depth(mesh, 3, ray), depth(mesh, 1, [3, 0, 5, 0, 0, -2]),
          depth(mesh, 1, [0, 0, -5, 0, 0, -2])].map(String)));"""
        done = subprocess.run(["node", "--input-type=module", "-e", code], cwd=HERE, capture_output=True, text=True, timeout=60, check=True)
        self.assertEqual(json.loads(done.stdout), ["2.5", "2.5", *["Infinity"] * 3])


@unittest.skipUnless(INSTALLED, "needs npm --prefix examples/web-graphics ci")
class Pages(unittest.TestCase):
    def bundle(self, tmp, scene_html, cell=("webgl2", "after")):
        scene, page, module, out = (Path(tmp) / n for n in ("scene.html", "page.html", "module", "out.html"))
        scene.write_text(scene_html)
        module.write_bytes(b"none")
        subprocess.run(["node", browser.HERE / "bundle.mjs", page], check=True, timeout=60)
        done = subprocess.run(["node", HERE / "bundle.mjs", scene, page, module, out, *cell], capture_output=True, text=True, timeout=60)
        return out, done

    def test_demo_is_only_added_to(self):
        head, demo = "<!doctype html><title>t</title><main></main>\n", "<script>'demo'</script>\n</html>\n<!-- license -->\n"
        with tempfile.TemporaryDirectory() as tmp:
            out, done = self.bundle(tmp, head + demo)
            self.assertEqual(done.returncode, 0, done.stderr)
            html = out.read_text()
            self.assertTrue(html.startswith(head) and html.endswith(demo))
            self.assertIn("?renderer=webgl2", html)
            self.assertEqual(html.count('data-arrangement="after"'), 1)
            for cell in (("auto", "after"), ("webgl2", "later")):
                self.assertNotEqual(self.bundle(tmp, head + demo, cell)[1].returncode, 0)

    def test_error_ends_the_run(self):
        """A demo that fails must fail the run, not hang it."""
        fake = """<!doctype html><div id="error"></div><script>
          const host = {stats: {frameCount: 0}, view: {apply() { throw Error('no scene'); }}};
          Object.assign(window, {host, samples: []});
          requestAnimationFrame(() => { try { host.view.apply([]); } catch (e) { document.querySelector('#error').textContent = e.message; } });
          </script></html>"""
        with tempfile.TemporaryDirectory() as tmp:
            out, done = self.bundle(tmp, fake, ("webgpu", "baseline"))
            self.assertEqual(done.returncode, 0, done.stderr)
            run = subprocess.run(["node", HERE / "chrome.mjs", out, Path(tmp) / "module", Path(tmp) / "module", Path(tmp) / "o", "1"],
                                 capture_output=True, text=True, timeout=60)
            self.assertNotEqual(run.returncode, 0)
            self.assertIn("the city: no scene", run.stderr)
            self.assertEqual(run.stdout, "")


class Report(unittest.TestCase):
    def setUp(self):
        self.report = json.loads((HERE / "m4-pro.json").read_text())

    def test_readme_matches_samples(self):
        readme = (HERE / "README.md").read_text()
        for table in startup.tables(self.report).strip().split("\n\n"):
            self.assertIn(table, readme)

    def test_samples_hold(self):
        for cell in startup.CELLS:
            for run in self.report["samples"][" ".join(cell)]:
                triangles = None if cell[1] == "baseline" else self.report["checked"]["triangles"]
                text = json.dumps({**{k: v for k, v in run.items() if k != "load"}, "arrangement": cell[1], "chrome": "", "triangles": triangles})
                startup.parse(text, *cell)

    def test_samples_are_of_these_sources(self):
        for path in startup.OWN:
            self.assertEqual(self.report["sources_sha256"][str(path.relative_to(startup.ROOT))], startup.picking.sha256(path), path.name)


if __name__ == "__main__":
    unittest.main()
