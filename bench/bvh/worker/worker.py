"""Build the picking tree of City Block Study in a worker thread of Node, and
compare what its main thread sees with building the tree itself.

    python3 bench/bvh/worker/worker.py --smoke    answers only
    python3 bench/bvh/worker/worker.py            answers and times

README.md explains the measurement. This is Node, not a browser.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import math
import os
from pathlib import Path
import platform
import statistics
import sys
import tempfile

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "wasm"))
import wasm  # noqa: E402

block, picking, ROOT, BadOutput, ANSWER = wasm.block, wasm.picking, wasm.ROOT, wasm.BadOutput, wasm.ANSWER
ARRANGEMENTS = ("same", "clone", "transfer", "handback")
TITLES = ("Same thread", "Worker, clone", "Worker, transfer", "Worker, hand-back")
ASKS = ("clone", "transfer")  # those that send every query to the worker
SINGLES = 4096  # rays asked one at a time: all but those of pixels
POINTER_FIRST, POINTER_COUNT = 1024, 1024
WORKER_PHASES = ("spawn", "post", "start", "deliver", "open", "load", "build", "copy_out", "notify")
PHASES = {"same": ("open", "load", "build"), "clone": WORKER_PHASES, "transfer": WORKER_PHASES,
          "handback": (*WORKER_PHASES, "adopt")}
PARTS = ("latency", "post", "there", "pick", "back")
NAMES = {
    "spawn": "start the worker", "post": "post the mesh", "start": "until the worker listens", "deliver": "the mesh arrives",
    "open": "compile, instantiate, reserve", "load": "copy the mesh into the module", "build": "build the tree",
    "copy_out": "copy the tree out", "notify": "the reply arrives", "adopt": "open a module, copy the tree in",
}
ON_MAIN = ("spawn", "post", "adopt")


def parse(text, arrangement):
    """Read the line of one process, and refuse anything odd."""
    try:
        run = json.loads(text)
        off = arrangement in ASKS
        parts = PARTS if off else PARTS[:1]
        if run.pop("arrangement") != arrangement or set(run) != {
                "triangles", "mesh_bytes", "idle_gap", "ready", "first_answer", "longest_gap", "phases", "steady", "paced", "main_cpu"}:
            raise BadOutput("not the record of " + arrangement)
        if tuple(run["phases"]) != PHASES[arrangement] or any(set(run[k]) != set(parts) for k in ("steady", "paced")):
            raise BadOutput("records are missing")
        quantiles = [q for k in ("steady", "paced") for q in run[k].values()]
        if any(len(q) != 4 or q != sorted(q) for q in quantiles):
            raise BadOutput("the quantiles are out of order")
        times = [run[k] for k in ("idle_gap", "ready", "longest_gap", "main_cpu")] + [x for q in quantiles for x in q]
        if not all(0 < x < math.inf for x in times) or min(run["phases"].values()) < 0:
            raise BadOutput("no time passed")
        if abs(sum(run["phases"].values()) - run["ready"]) > 0.001 or run["first_answer"] <= run["ready"]:
            raise BadOutput("the phases do not add up")
        return run
    except (ValueError, KeyError, TypeError, AttributeError) as e:
        raise BadOutput("unreadable output: " + text[-200:]) from e


def compare(native, output, triangles, used, rays, singles=SINGLES):
    """Hold the tree, every answer, and those to single queries to the native
    program's output."""
    whole = len(native)
    if len(output) != whole + (2 * singles + 1) * ANSWER:
        raise BadOutput("an output has the wrong size")
    wasm.compare(native, output[:whole], triangles, used, rays)
    sides = [whole - (2 - side) * ANSWER * rays for side in (0, 1)]
    want = b"".join(native[at:at + ANSWER * singles] for at in sides)
    want += native[sides[1] + ANSWER * POINTER_FIRST:][:ANSWER]
    got = output[whole:]
    for i in range(2 * singles + 1):
        if got[ANSWER * i:ANSWER * (i + 1)] != want[ANSWER * i:ANSWER * (i + 1)]:
            raise BadOutput("the first answer differs" if i == 2 * singles else
                            f"ray {i % singles} asked alone differs, {wasm.SIDES[i // singles]}")


def run_one(work, native, checked, rays, arrangement):
    """One process, with every answer checked."""
    path = work / (arrangement + ".out")
    load = os.getloadavg()[0]
    run = parse(block.call(["node", HERE / "bench.mjs", work / "release.wasm", work / "input.bin", path,
                            arrangement, POINTER_FIRST, POINTER_COUNT, SINGLES]), arrangement)
    compare(native, path.read_bytes(), checked["triangles"], checked["nodes"], rays)
    if run.pop("triangles") != checked["triangles"]:
        raise BadOutput("another mesh")
    return {"load": round(load, 1), **run}


# ---- tables ----

def column(report, arrangement, read):
    """The value of read in every process of an arrangement."""
    return [read(run) for run in report["samples"][arrangement]]


def time_text(ms):
    return picking.time_text(ms * 1e6)


def spread(values):
    return f"{time_text(statistics.median(values))} ({time_text(min(values))} to {time_text(max(values))})"


def tables(report):
    def rows(names, entries, text):
        for name, read in entries:
            yield block.row(name, *(text(column(report, a, read)) for a in names))

    def middle(values):
        return time_text(statistics.median(values))

    out = [*block.heading(["From the mesh to the first answer"], *TITLES)]
    out += rows(ARRANGEMENTS, [
        ("tree ready", lambda r: r["ready"]), ("first answer", lambda r: r["first_answer"]),
        ("longest main-thread gap", lambda r: r["longest_gap"]), ("the same when idle", lambda r: r["idle_gap"]),
    ], spread)

    out += ["", *block.heading(["Step", "Thread"], *TITLES)]
    for name in (*WORKER_PHASES, "adopt"):
        thread = "main" if name in ON_MAIN else "either" if name in PHASES["same"] else "worker" if name == "copy_out" else "between"
        cells = [middle(column(report, a, lambda r: r["phases"][name])) if name in PHASES[a] and (name != "copy_out" or a == "handback")
                 else "" for a in ARRANGEMENTS]
        out.append(block.row(NAMES[name], thread, *cells))

    out += ["", *block.heading(["One query"], *TITLES)]
    entries = [(f"{title}, {q}", lambda r, k=k, i=i: r[k]["latency"][i])
               for k, title in (("steady", "back to back"), ("paced", "every 8 ms")) for i, q in enumerate(("median", "95%", "99%"))]
    entries.append(("main-thread processor time", lambda r: r["main_cpu"]))
    out += rows(ARRANGEMENTS, entries, middle)

    out += ["", *block.heading(["Median part of a round trip"], *(f"{t}, {p}" for t in TITLES[1:3] for p in ("back to back", "every 8 ms")))]
    for part, title in (("post", "`postMessage` returns"), ("there", "the worker has the ray"), ("pick", "the worker picks"), ("back", "the answer arrives")):
        out.append(block.row(title, *(middle(column(report, a, lambda r: r[k][part][0])) for a in ASKS for k in ("steady", "paced"))))
    return "\n".join(out) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="check every answer and report no times")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--turns", type=int, default=4, help="processes of each arrangement to time (default 4)")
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
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        sets, about = wasm.prepare(work, args.kern and args.kern.resolve())
        if sum(list(sets.values())[:4]) != SINGLES or list(sets.values())[:2] != [POINTER_FIRST, POINTER_COUNT]:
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
            report = {
                "environment": "Node worker_threads, no browser",
                "revision": picking.output("git", "rev-parse", "HEAD"),
                "sources_sha256": {str(p.relative_to(ROOT)): picking.sha256(p) for p in (
                    ROOT / "std/bvh.kern", HERE.parent / "wasm/pick.kern", HERE.parent / "wasm/rays.mjs",
                    *(HERE / name for name in ("bench.mjs", "worker.mjs", "picker.mjs", "clock.mjs")))},
                "compiler": "given with --kern" if args.kern else "./cmd/kern",
                "clang": picking.output("clang", "--version").splitlines()[0], "node": picking.output("node", "--version"),
                "host": platform.platform(), "processor": picking.processor(), "cores": os.cpu_count(),
                "module_bytes": (work / "release.wasm").stat().st_size, "input_sha256": picking.sha256(work / "input.bin"),
                "checked": checked, "samples": samples,
            }
            if args.output:
                args.output.write_text(json.dumps(report, indent=1) + "\n")
            print(tables(report))
    print(f"In all {len(ARRANGEMENTS)} arrangements the tree and {2 * rays:,} answers were the native ones, and so were {2 * SINGLES:,} asked one at a time.")


if __name__ == "__main__":
    main()
