"""Build the picking tree of City Block Study while the demo draws the city in
desktop Chrome, and compare the gaps between frames.

    python3 bench/bvh/rendered/rendered.py --smoke    answers and drawing only
    python3 bench/bvh/rendered/rendered.py            and times

README.md explains the measurement. It opens file: URLs, with no server.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import itertools
import json
import math
import os
from pathlib import Path
import platform
import statistics
import sys
import tempfile

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "browser"))
import browser  # noqa: E402

worker, wasm, block, picking = browser.worker, browser.wasm, browser.block, browser.picking
ROOT, BadOutput = browser.ROOT, browser.BadOutput
GRAPHICS = ROOT / "examples/web-graphics"
RENDERERS = {"webgpu": "WebGPU", "webgl2": "WebGL 2"}
ARRANGEMENTS = {"baseline": "City alone", "same": "Same thread", "handback": "Worker, hand-back"}
CELLS = tuple(itertools.product(RENDERERS, ARRANGEMENTS))
SPAN, PICKS = 300, 360  # as in city.mjs
SOFTWARE = ("swiftshader", "llvmpipe", "software", "basic render")
CITY = {"backend", "device", "fallback", "header", "frames", "missed", "least_triangles", "draw", "covered", "colors", "changed"}


def check_city(city, renderer, arrangement):
    """Refuse a run in which the city was not drawn in every frame by the
    renderer asked for, or was picked wrongly."""
    if set(city) != CITY | ({"picks"} if arrangement != "baseline" else set()):
        raise BadOutput("records of the city are missing")
    if city["backend"] != renderer or city["header"] != f"● {renderer.upper()}  /  wasm32":
        raise BadOutput(f"{city['header']} drew, not {renderer}")
    if city["fallback"] or not city["device"] or any(word in city["device"].lower() for word in SOFTWARE):
        raise BadOutput("no graphics hardware: " + city["device"])
    if city["missed"] or city["frames"] < browser.IDLE_FRAMES or not city["draw"] > 0:
        raise BadOutput(f"{city['missed']} of {city['frames']} frames did not draw the city")
    # in the captures of one flight about 56% is city and 12,000 colors show
    if city["least_triangles"] < 100_000 or city["covered"] < 0.3 or city["colors"] < 1000 or city["changed"] < 2:
        raise BadOutput("the picture is not the city in flight")
    if arrangement != "baseline":
        picks = city["picks"]
        if picks["wrong"] or picks["asked"] != PICKS or picks["hits"] < PICKS / 4 or picks["nodes"] < 10:
            raise BadOutput(f"picks in the picture: {picks}")


def parse(text, renderer, arrangement):
    """Read the line of one browser, and refuse anything odd."""
    try:
        run = json.loads(text)
        city = run.pop("city")
        check_city(city, renderer, arrangement)
        if arrangement != "baseline":
            return {**browser.parse(json.dumps(run), arrangement), "city": city}
        if run.pop("arrangement") != arrangement or set(run) != {"visible", "idle_frames", "frames", "chrome"}:
            raise BadOutput("not the record of " + arrangement)
        gaps = browser.gaps(run["idle_frames"]) + browser.gaps(run["frames"])
        if run["visible"] != "visible" or len(run["idle_frames"]) != browser.IDLE_FRAMES + 1 or not all(0 < x < math.inf for x in gaps):
            raise BadOutput("frames are missing")
        if not (run["frames"][0] <= 0 and run["frames"][-2] < SPAN <= run["frames"][-1]):
            raise BadOutput("the frames do not span the time")
        return {**run, "city": city}
    except (ValueError, KeyError, TypeError, AttributeError, IndexError) as e:
        raise BadOutput("unreadable output: " + text[-200:]) from e


def prepare(work, kern):
    """Build the modules, the input, and a page for each renderer."""
    sets, about = wasm.prepare(work, kern)
    if sum(list(sets.values())[:4]) != worker.SINGLES or list(sets.values())[:2] != [worker.POINTER_FIRST, worker.POINTER_COUNT]:
        raise BadOutput("other sets of rays")
    block.call(["node", browser.HERE / "bundle.mjs", work / "page.html"])
    block.call(["node", GRAPHICS / "build-scenes.mjs", "--project", block.DEMO, "--module", work / "scene.wasm",
                "--out", work / "city", "--title", "City Block Study"])
    for renderer in RENDERERS:
        block.call(["node", HERE / "weave.mjs", work / "city/scene-test.html", work / "page.html", work / (renderer + ".html"), renderer])
    return sets, about


def run_one(work, native, checked, rays, cell):
    """One browser, with every answer checked."""
    renderer, arrangement = cell
    path = work / f"{renderer}-{arrangement}.out"
    load = os.getloadavg()[0]
    run = parse(block.call(["node", browser.HERE / "chrome.mjs", work / (renderer + ".html"), work / "release.wasm", work / "input.bin", path,
                            arrangement, worker.POINTER_FIRST, worker.POINTER_COUNT, worker.SINGLES]), renderer, arrangement)
    if arrangement != "baseline":
        worker.compare(native, path.read_bytes(), checked["triangles"], checked["nodes"], rays)
        if run.pop("triangles") != checked["triangles"]:
            raise BadOutput("another mesh")
    return {"load": round(load, 1), **run}


# ---- tables ----

def parts(run):
    """The gaps of a hand-back run: the one in which the page starts the
    worker and posts the mesh, those while the worker builds, and those from
    when the worker sends the tree until the page has its first answer."""
    gaps = list(itertools.pairwise(run["frames"]))
    sent = run["ready"] - run["phases"]["adopt"] - run["phases"]["notify"]
    back = [b - a for a, b in gaps if b > sent]
    before = [b - a for a, b in gaps if b <= sent]
    if not back or len(before) < 2:
        raise BadOutput("the build took no frames")
    return {"post": before[:1], "build": before[1:], "back": back}


def table(report, renderer):
    samples = [report["samples"][f"{renderer} {a}"] for a in ARRANGEMENTS]

    def late(runs):
        n, of = sum(browser.late(r) for r in runs), sum(len(r["frames"]) - 1 for r in runs)
        return f"{n} of {of}"

    def late_idle(runs):
        gaps = [(g, browser.usual(r)) for r in runs for g in browser.gaps(r["idle_frames"])]
        return f"{sum(g > browser.LATE * usual for g, usual in gaps)} of {len(gaps):,}"

    def row(name, read, only=tuple(ARRANGEMENTS)):
        return block.row(name, *(worker.spread([read(r) for r in runs]) if a in only else "" for a, runs in zip(ARRANGEMENTS, samples, strict=True)))

    work, back = ("same", "handback"), ("handback",)
    return "\n".join([
        *block.heading([RENDERERS[renderer]], *ARRANGEMENTS.values()),
        row("longest gap", lambda r: max(browser.gaps(r["frames"]))),
        row("longest of 60 gaps just before", lambda r: max(browser.gaps(r["idle_frames"]))),
        row("usual gap just before", browser.usual),
        block.row("late frames, all runs", *map(late, samples)),
        block.row("late frames just before, all runs", *map(late_idle, samples)),
        row("gap with the worker's start and the mesh", lambda r: max(parts(r)["post"]), back),
        row("longest gap while the worker builds", lambda r: max(parts(r)["build"]), back),
        row("longest gap with the hand-back", lambda r: max(parts(r)["back"]), back),
        row("tree ready", lambda r: r["ready"], work),
        row("first answer", lambda r: r["first_answer"], work),
        row("build alone", lambda r: r["phases"]["build"], work),
        row("main thread: start the worker, post the mesh", lambda r: r["phases"]["spawn"] + r["phases"]["post"], back),
        row("main thread: open a module, copy the tree in", lambda r: r["phases"]["adopt"], back),
        row("main thread: the demo's step and draw, a frame", lambda r: r["city"]["draw"]),
    ])


def tables(report):
    return "\n\n".join(table(report, renderer) for renderer in RENDERERS) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="check every answer and the drawing, and report no times")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--turns", type=int, default=2, help="browsers of each kind to time (default 2)")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the samples here as JSON")
    args = parser.parse_args()
    if args.show:
        print(tables(json.loads(args.show.read_text())), end="")
        return
    if args.turns < 1:
        parser.error("--turns must be positive")
    if args.smoke and args.output:
        parser.error("--smoke has no samples to write")
    if not (GRAPHICS / "node_modules/playwright").is_dir():
        raise SystemExit("Run npm --prefix examples/web-graphics ci first.")
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp).resolve()
        sets, about = prepare(work, args.kern and args.kern.resolve())
        rays = sum(sets.values())
        print("checking the answers", file=sys.stderr, flush=True)
        checked, native = wasm.check(work, sets, about["triangles"])
        one = lambda cell: run_one(work, native, checked, rays, cell)  # noqa: E731
        if args.smoke:
            with ThreadPoolExecutor(3) as pool:
                list(pool.map(one, CELLS))
        else:
            samples = {" ".join(cell): [] for cell in CELLS}
            for turn in range(args.turns):
                print(f"timing, turn {turn + 1} of {args.turns}", file=sys.stderr, flush=True)
                # in any six turns each kind goes first, second, ... once
                for i in range(len(CELLS)):
                    cell = CELLS[(turn + i) % len(CELLS)]
                    samples[" ".join(cell)].append(one(cell))
            versions = {run.pop("chrome") for runs in samples.values() for run in runs}
            report = {
                "environment": "headless desktop Chrome, a file: page that draws City Block Study, and a Web Worker from a Blob",
                "chrome": " and ".join(sorted(versions)),
                "revision": picking.output("git", "rev-parse", "HEAD"),
                "sources_sha256": {str(p.relative_to(ROOT)): picking.sha256(p) for p in SOURCES},
                "compiler": "given with --kern" if args.kern else "./cmd/kern",
                "clang": picking.output("clang", "--version").splitlines()[0], "node": picking.output("node", "--version"),
                "host": platform.platform(), "processor": picking.processor(), "cores": os.cpu_count(),
                "scene_sha256": picking.sha256(work / "scene.wasm"), "input_sha256": picking.sha256(work / "input.bin"),
                "pages_sha256": {r: picking.sha256(work / (r + ".html")) for r in RENDERERS},
                "checked": checked, "samples": samples,
            }
            if args.output:
                browser.write(report, args.output)
            print(tables(report))
    print(f"Every frame drew the city. In all 4 arrangements with a tree, it and {2 * rays:,} answers were the native ones, and so were "
          f"{2 * worker.SINGLES:,} asked one at a time. {PICKS} picks in the picture were those of the demo.")


SOURCES = (
    ROOT / "std/bvh.kern", HERE.parent / "wasm/pick.kern", HERE.parent / "wasm/rays.mjs",
    *(HERE.parent / "worker" / name for name in ("worker.mjs", "picker.mjs")),
    *(browser.HERE / name for name in ("page.mjs", "chrome.mjs", "bundle.mjs", "port.mjs", "clock.mjs")),
    *(GRAPHICS / name for name in ("stage.mjs", "scene-host.mjs", "scene-session.mjs", "scene-view.mjs", "renderer.mjs", "package-lock.json")),
    HERE / "city.mjs", HERE / "weave.mjs",
)

if __name__ == "__main__":
    main()
