"""Build the picking tree of City Block Study in a Web Worker of desktop
Chrome, and compare what the page sees with building the tree itself.

    python3 bench/bvh/browser/browser.py --smoke    answers only
    python3 bench/bvh/browser/browser.py            answers and times

README.md explains the measurement. It opens a file: URL, with no server.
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
sys.path.insert(0, str(HERE.parent / "worker"))
import worker  # noqa: E402

wasm, block, picking, ROOT, BadOutput = worker.wasm, worker.block, worker.picking, worker.ROOT, worker.BadOutput
ARRANGEMENTS, TITLES, PHASES = worker.ARRANGEMENTS, worker.TITLES, worker.PHASES
ROUNDS, IDLE_FRAMES = 4, 60  # as in page.mjs
LATE = 1.5  # a frame is late after this many usual intervals
KEYS = {"arrangement", "triangles", "mesh_bytes", "clock_step", "isolated", "visible", "idle_frames", "ready", "first_answer",
        "phases", "frames", "query", "chrome"}


def gaps(frames):
    return [b - a for a, b in itertools.pairwise(frames)]


def parse(text, arrangement):
    """Read the line of one browser, and refuse anything odd."""
    try:
        run = json.loads(text)
        if run.pop("arrangement") != arrangement or set(run) != KEYS - {"arrangement"}:
            raise BadOutput("not the record of " + arrangement)
        if tuple(run["phases"]) != PHASES[arrangement] or len(run["query"]) != ROUNDS or len(run["idle_frames"]) != IDLE_FRAMES + 1:
            raise BadOutput("records are missing")
        if run["visible"] != "visible":
            raise BadOutput("a hidden page has no frames")
        times = [run["clock_step"], run["ready"], *run["query"]]
        spans = [*run["phases"].values(), *gaps(run["idle_frames"]), *gaps(run["frames"])]  # may be under a clock step
        if len(run["frames"]) < 2 or not all(0 < x < math.inf for x in times) or not all(0 <= x < math.inf for x in spans):
            raise BadOutput("no time passed")
        if abs(sum(run["phases"].values()) - run["ready"]) > 0.001 or run["first_answer"] < run["ready"]:
            raise BadOutput("the phases do not add up")
        if not (run["frames"][0] <= 0 and run["frames"][-2] < run["first_answer"] <= run["frames"][-1]):
            raise BadOutput("the frames do not span the work")
        return run
    except (ValueError, KeyError, TypeError, AttributeError) as e:
        raise BadOutput("unreadable output: " + text[-200:]) from e


def run_one(work, native, checked, rays, arrangement):
    """One browser, with every answer checked."""
    path = work / (arrangement + ".out")
    load = os.getloadavg()[0]
    run = parse(block.call(["node", HERE / "chrome.mjs", work / "page.html", work / "release.wasm", work / "input.bin", path,
                            arrangement, worker.POINTER_FIRST, worker.POINTER_COUNT, worker.SINGLES]), arrangement)
    worker.compare(native, path.read_bytes(), checked["triangles"], checked["nodes"], rays)
    if run.pop("triangles") != checked["triangles"]:
        raise BadOutput("another mesh")
    return {"load": round(load, 1), **run}


# ---- tables ----

def usual(run):
    """The usual time between two frames of an idle page."""
    return statistics.median(gaps(run["idle_frames"]))


def late(run):
    return sum(gap > LATE * usual(run) for gap in gaps(run["frames"]))


def on_main(run, arrangement):
    """The steps of the main thread, without what it does for a message."""
    names = PHASES["same"] if arrangement == "same" else worker.ON_MAIN
    return sum(run["phases"].get(name, 0) for name in names)


def tables(report):
    def column(a, read):
        return [read(run) for run in report["samples"][a]]

    def middle(values):
        ms = statistics.median(values)
        return worker.time_text(ms) if ms else "under a clock step"

    def counts(values):
        return f"{statistics.median(values):g} ({min(values)} to {max(values)})"

    out = [*block.heading(["From the mesh to the first answer"], *TITLES)]
    for name, read, text in (
            ("tree ready", lambda r: r["ready"], worker.spread), ("first answer", lambda r: r["first_answer"], worker.spread),
            ("longest gap between frames", lambda r: max(gaps(r["frames"])), worker.spread),
            ("the same when idle", lambda r: max(gaps(r["idle_frames"])), worker.spread),
            ("usual gap when idle", usual, worker.spread),
            ("frames until the answer", lambda r: len(r["frames"]) - 2, counts), ("late frames", late, counts)):
        out.append(block.row(name, *(text(column(a, read)) for a in ARRANGEMENTS)))
    out.append(block.row("steps on the main thread", *(worker.spread(column(a, lambda r: on_main(r, a))) for a in ARRANGEMENTS)))

    out += ["", *block.heading(["Step", "Thread"], *TITLES)]
    for name in (*worker.WORKER_PHASES, "adopt"):
        thread = "main" if name in worker.ON_MAIN else "either" if name in PHASES["same"] else "worker" if name == "copy_out" else "between"
        cells = [middle(column(a, lambda r: r["phases"][name])) if name in PHASES[a] and (name != "copy_out" or a == "handback")
                 else "" for a in ARRANGEMENTS]
        out.append(block.row(worker.NAMES[name], thread, *cells))

    out += ["", *block.heading(["One query"], *TITLES)]
    out.append(block.row("back to back, mean of a round", *(worker.spread(column(a, lambda r: statistics.median(r["query"]))) for a in ARRANGEMENTS)))
    return "\n".join(out) + "\n"


def write(report, path):
    """JSON with one browser a line, so the file stays short."""
    head = {k: v for k, v in report.items() if k != "samples"}
    parts = [f'  "{a}": [\n' + ",\n".join("   " + json.dumps(run) for run in runs) + "\n  ]" for a, runs in report["samples"].items()]
    text = json.dumps(head, indent=1)[:-2] + ',\n "samples": {\n' + ",\n".join(parts) + "\n }\n}\n"
    assert json.loads(text) == report
    path.write_text(text)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="check every answer and report no times")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--turns", type=int, default=4, help="browsers of each arrangement to time (default 4)")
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
    if not (ROOT / "examples/web-graphics/node_modules/playwright").is_dir():
        raise SystemExit("Run npm --prefix examples/web-graphics ci first.")
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp).resolve()
        block.call(["node", HERE / "bundle.mjs", work / "page.html"])
        sets, about = wasm.prepare(work, args.kern and args.kern.resolve())
        if sum(list(sets.values())[:4]) != worker.SINGLES or list(sets.values())[:2] != [worker.POINTER_FIRST, worker.POINTER_COUNT]:
            raise BadOutput("other sets of rays")
        rays = sum(sets.values())
        print("checking the answers", file=sys.stderr, flush=True)
        checked, native = wasm.check(work, sets, about["triangles"])
        one = lambda arrangement: run_one(work, native, checked, rays, arrangement)  # noqa: E731
        if args.smoke:
            with ThreadPoolExecutor() as pool:
                list(pool.map(one, ARRANGEMENTS))
        else:
            samples = {a: [] for a in ARRANGEMENTS}
            for turn in range(args.turns):
                print(f"timing, turn {turn + 1} of {args.turns}", file=sys.stderr, flush=True)
                # in any four turns each arrangement goes first, second, ... once
                for i in range(len(ARRANGEMENTS)):
                    a = ARRANGEMENTS[(turn + i) % len(ARRANGEMENTS)]
                    samples[a].append(one(a))
            versions = {run.pop("chrome") for runs in samples.values() for run in runs}
            report = {
                "environment": "headless desktop Chrome, a file: page and a Web Worker from a Blob",
                "chrome": " and ".join(sorted(versions)),
                "revision": picking.output("git", "rev-parse", "HEAD"),
                "sources_sha256": {str(p.relative_to(ROOT)): picking.sha256(p) for p in (
                    ROOT / "std/bvh.kern", HERE.parent / "wasm/pick.kern", HERE.parent / "wasm/rays.mjs",
                    *(HERE.parent / "worker" / name for name in ("worker.mjs", "picker.mjs")),
                    *(HERE / name for name in ("page.mjs", "chrome.mjs", "bundle.mjs", "port.mjs", "clock.mjs")))},
                "compiler": "given with --kern" if args.kern else "./cmd/kern",
                "clang": picking.output("clang", "--version").splitlines()[0], "node": picking.output("node", "--version"),
                "host": platform.platform(), "processor": picking.processor(), "cores": os.cpu_count(),
                "module_bytes": (work / "release.wasm").stat().st_size, "page_sha256": picking.sha256(work / "page.html"),
                "input_sha256": picking.sha256(work / "input.bin"), "checked": checked, "samples": samples,
            }
            if args.output:
                write(report, args.output)
            print(tables(report))
    print(f"In all {len(ARRANGEMENTS)} arrangements the tree and {2 * rays:,} answers were the native ones, and so were {2 * worker.SINGLES:,} asked one at a time.")


if __name__ == "__main__":
    main()
