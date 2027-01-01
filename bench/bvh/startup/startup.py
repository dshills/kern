"""Build the picking tree of City Block Study in a worker while the demo itself
starts in desktop Chrome, and compare when to begin.

    python3 bench/bvh/startup/startup.py --smoke    answers and drawing only
    python3 bench/bvh/startup/startup.py            and times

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
sys.path.insert(0, str(HERE.parent / "rendered"))
import rendered  # noqa: E402

browser, worker, wasm, block, picking = rendered.browser, rendered.worker, rendered.wasm, rendered.block, rendered.picking
ROOT, BadOutput, RENDERERS = rendered.ROOT, rendered.BadOutput, rendered.RENDERERS
ARRANGEMENTS = {"baseline": "City alone", "at_once": "At once", "after": "After the first draw", "next": "After the second draw"}
WORKING = tuple(ARRANGEMENTS)[1:]  # each collects the mesh after one more draw
CELLS = tuple(itertools.product(RENDERERS, ARRANGEMENTS))
SPAN, IDLE_FRAMES, TIE, PLACE = 1000, 30, 1e-9, [0, 0]  # as in startup.mjs
STEPS = {"spawn": "start the worker", "collect": "collect the mesh", "post": "decode the module, post both",
         "adopt": "open a module, copy the tree in", "pick": "first pick"}
KEYS = {"mounted", "first_draw", "graphics_done", "visible", "first_look", "frames", "idle_frames", "first", "triangles", "marks",
        "own_pick", "own_pick_again", "want", "city", "chrome"}


# ---- one run ----

def parse(text, renderer, arrangement):
    """Read the line of one browser, and refuse anything odd."""
    working = arrangement != "baseline"
    try:
        run = json.loads(text)
        if run.pop("arrangement") != arrangement or set(run) != KEYS | ({"worker", "got", "ties", "draws_before"} if working else set()):
            raise BadOutput("not the record of " + arrangement)
        rendered.check_city(run["city"], renderer, arrangement)
        frames, first, marks = run["frames"], run["first_look"], run["marks"]
        gaps = browser.gaps(frames) + browser.gaps(run["idle_frames"])
        if run["visible"] != "visible" or len(run["idle_frames"]) != IDLE_FRAMES + 1 or not all(0 < x < math.inf for x in gaps):
            raise BadOutput("frames are missing")
        if first < 0 or not frames[first] < run["first_draw"] <= frames[first + 1] or frames[-1] < run["first_draw"] + SPAN:
            raise BadOutput("the frames do not span the start")
        if not (0 < run["mounted"] < run["first_draw"] < run["graphics_done"]) or min(run["own_pick"], run["own_pick_again"]) <= 0:
            raise BadOutput("times are out of order")
        if set(marks) != (set(STEPS) if working else set()):
            raise BadOutput("steps are missing")
        if working:
            times = [t for name in STEPS for t in marks[name]]
            if times != sorted(times) or not frames[-1] > times[-1]:
                raise BadOutput("the steps are out of order")
            if run["draws_before"] != WORKING.index(arrangement) or (marks["collect"][0] < run["first_draw"]) != (arrangement == "at_once"):
                raise BadOutput("the mesh was collected at another time")
            ties, want, got = run["ties"], run["want"], run["got"]
            if any(len(tie) != 5 or tie[2] == tie[3] or not 0 <= tie[4] <= TIE for tie in ties) or len(ties) > rendered.PICKS / 20:
                raise BadOutput(f"no ties: {ties}")
            if not got["id"] or not want["id"] or got != want and [*PLACE, want["id"], got["id"]] not in [tie[:4] for tie in ties]:
                raise BadOutput(f"the first pick found {run['got']}, not {run['want']}")
        return run
    except (ValueError, KeyError, TypeError, AttributeError, IndexError) as e:
        raise BadOutput("unreadable output: " + text[-200:]) from e


def page_of(cell):
    return "startup-" + "-".join(cell) + ".html"


def prepare(work, kern):
    """What ../rendered needs, and a page for each renderer and arrangement."""
    sets, about = rendered.prepare(work, kern)
    with ThreadPoolExecutor(4) as pool:
        list(pool.map(lambda cell: block.call(["node", HERE / "bundle.mjs", work / "city/scene-test.html", work / "page.html",
                                               work / "release.wasm", work / page_of(cell), *cell]), CELLS))
    return sets, about


def run_one(work, native, checked, rays, cell):
    """One browser, with every answer checked."""
    path = work / (page_of(cell) + ".out")
    load = os.getloadavg()[0]
    run = parse(block.call(["node", HERE / "chrome.mjs", work / page_of(cell), work / "release.wasm", work / "input.bin", path,
                            worker.SINGLES]), *cell)
    triangles = run.pop("triangles")
    if cell[1] != "baseline":
        worker.compare(native, path.read_bytes(), checked["triangles"], checked["nodes"], rays)
        if triangles != checked["triangles"]:
            raise BadOutput("another mesh")
    return {"load": round(load, 1), **run}


# ---- tables ----

def first_gap(run):
    return browser.gaps(run["frames"])[run["first_look"]]


def later_gaps(run):
    return browser.gaps(run["frames"])[run["first_look"] + 1:]


def gap_at(run, t):
    """The gap between two frames in which something happened."""
    return next(b - a for a, b in itertools.pairwise(run["frames"]) if a <= t < b)


def took(run, *names):
    return sum(run["marks"][n][1] - run["marks"][n][0] for n in names)


def signed(ms):
    return f"{ms:+.1f} ms"


def table(report, renderer):
    samples = [report["samples"][f"{renderer} {a}"] for a in ARRANGEMENTS]

    def row(name, read, only=tuple(ARRANGEMENTS)):
        return block.row(name, *(worker.spread([read(r) for r in runs]) if a in only else "" for a, runs in zip(ARRANGEMENTS, samples, strict=True)))

    def against(name, read):
        """The same turn's city alone taken away, run by run."""
        cells = [[read(r) - read(alone) for r, alone in zip(runs, samples[0], strict=True)] for runs in samples[1:]]
        return block.row(name, "", *(f"{signed(statistics.median(c))} ({signed(min(c))} to {signed(max(c))})" for c in cells))

    def late(runs):
        gaps = [(g, browser.usual(r)) for r in runs for g in later_gaps(r)]
        return f"{sum(g > browser.LATE * usual for g, usual in gaps)} of {len(gaps)}"

    return "\n".join([
        *block.heading([RENDERERS[renderer]], *ARRANGEMENTS.values()),
        row("first draw submitted", lambda r: r["first_draw"]),
        against("the same, less the city alone", lambda r: r["first_draw"]),
        row("graphics processor done with it", lambda r: r["graphics_done"]),
        row("gap with the first draw", first_gap),
        against("the same, less the city alone", first_gap),
        row("longest gap after that", lambda r: max(later_gaps(r))),
        block.row("late frames after that, all runs", *map(late, samples)),
        row("gap with the mesh", lambda r: gap_at(r, r["marks"]["collect"][0]), WORKING),
        row("gap with the hand-back", lambda r: gap_at(r, r["marks"]["adopt"][0]), WORKING),
        *(row("main thread: " + title, lambda r, n=name: took(r, n), WORKING) for name, title in STEPS.items()),
        row("main thread: all five", lambda r: took(r, *STEPS), WORKING),
        row("from the post until the worker has the mesh", lambda r: max(0, r["worker"]["received"] - r["marks"]["post"][1]), WORKING),
        row("worker: build alone", lambda r: r["worker"]["times"][3] - r["worker"]["times"][2], WORKING),
        row("first pick answered", lambda r: r["marks"]["pick"][1], WORKING),
        row("the same, after the first draw", lambda r: r["marks"]["pick"][1] - r["first_draw"], WORKING),
        row("the demo's own pick, first call", lambda r: r["own_pick"]),
        row("the demo's own pick, later calls", lambda r: r["own_pick_again"]),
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
    if not (rendered.GRAPHICS / "node_modules/playwright").is_dir():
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
                # in any eight turns each kind goes first, second, ... once
                for i in range(len(CELLS)):
                    cell = CELLS[(turn + i) % len(CELLS)]
                    samples[" ".join(cell)].append(one(cell))
            versions = {run.pop("chrome") for runs in samples.values() for run in runs}
            report = {
                "environment": "headless desktop Chrome, a fresh one for each start of City Block Study from a file: URL",
                "chrome": " and ".join(sorted(versions)),
                "revision": picking.output("git", "rev-parse", "HEAD"),
                "sources_sha256": {str(p.relative_to(ROOT)): picking.sha256(p) for p in SOURCES},
                "compiler": "given with --kern" if args.kern else "./cmd/kern",
                "clang": picking.output("clang", "--version").splitlines()[0], "node": picking.output("node", "--version"),
                "host": platform.platform(), "processor": picking.processor(), "cores": os.cpu_count(),
                "scene_sha256": picking.sha256(work / "scene.wasm"), "input_sha256": picking.sha256(work / "input.bin"),
                "checked": checked, "samples": samples,
            }
            if args.output:
                browser.write(report, args.output)
            print(tables(report))
    print(f"Every frame from the first drew the city. In all {len(RENDERERS) * len(WORKING)} arrangements with a tree, it and {2 * rays:,} answers "
          f"were the native ones. The first pick and {rendered.PICKS} more at its place in the flight were those of the demo, "
          "or of a surface that coincides with it.")


OWN = tuple(HERE / name for name in ("startup.mjs", "collect.mjs", "depth.mjs", "bundle.mjs", "chrome.mjs"))
SOURCES = (*OWN, *rendered.SOURCES, *(rendered.GRAPHICS / "block-study" / name for name in ("main.kern", "city.kern", "flight.kern")))

if __name__ == "__main__":
    main()
