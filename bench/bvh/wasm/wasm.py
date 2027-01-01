"""Pick in City Block Study with std/bvh inside a wasm32 module, and hold it
to the native program on the same mesh and rays.

    python3 bench/bvh/wasm/wasm.py --smoke    answers only
    python3 bench/bvh/wasm/wasm.py            answers and times

README.md explains the measurement.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import platform
import statistics
import struct
import sys
import tempfile
import time

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "block"))
import block  # noqa: E402

picking, ROOT, BadOutput = block.picking, block.ROOT, block.BadOutput
SETS = ("picture", "pointer", "forward", "below", "pixels")
SIDES = ("both", "fronts")
ENGINES = ("native", "wasm32")
TESTED = 4096   # answers held to the plain test, all but those of pixels
PARTS = 4       # processes that share it
BUILDS, ROUNDS = 3, 2  # in one process
REPEATS, PLAIN_RAYS = 8, 32  # as in native.kern and pick.mjs
NODE, TRIANGLE, ANSWER = 56, 80, 40  # bytes
MISS = 2**32 - 1


# ---- the two programs' output ----

def parse(text, engine, rounds, builds):
    """Turn one process's records into a dictionary, and refuse anything odd."""
    run = {"build": [], "pass": {}, "plain": {}, "calls": {}}
    for kind, *fields in block.records(text):
        try:
            f = [int(x) for x in fields]
            if kind == "build" and f[0] == len(run["build"]) and len(f) == 2:
                run["build"].append(f[1])
            elif kind == "mesh" and "mesh" not in run and len(f) == 3:
                run["mesh"] = f
            elif kind == "memory" and engine == "wasm32" and "memory" not in run and len(f) == 5:
                run["memory"] = f
            elif kind == "tested" and engine == "native" and "tested" not in run:
                run["tested"], = f
            elif kind == "pass" and len(f) == 5:
                samples = run["pass"].setdefault(f"{SETS[f[0]]} {SIDES[f[1]]}", [])
                if f[2] != len(samples):
                    raise ValueError
                samples.append(f[3:])
            elif kind == "plain" or kind == "calls" and engine == "wasm32":
                side, n, ns = f
                samples = run[kind].setdefault(SIDES[side], [])
                if n != len(samples):
                    raise ValueError
                samples.append(ns)
            else:
                raise ValueError
        except (ValueError, IndexError) as e:
            raise BadOutput("unexpected line: " + " ".join([kind, *fields])) from e
    passes = len(SETS) * len(SIDES) if rounds else 0
    sides = len(SIDES) if rounds else 0
    counts = [(run["pass"], passes), (run["plain"], sides), (run["calls"], sides if engine == "wasm32" else 0)]
    if ("mesh" not in run or len(run["build"]) != builds or ("memory" in run) != (engine == "wasm32")
            or any(len(part) != n or any(len(s) != rounds for s in part.values()) for part, n in counts)):
        raise BadOutput("records are missing")
    times = [x for s in run["pass"].values() for pair in s for x in pair]
    times += run["build"] + [x for part in ("plain", "calls") for s in run[part].values() for x in s]
    if min(times) <= 0:
        raise BadOutput("no time passed")
    return run


def compare(native, wasm, triangles, used, rays):
    """Refuse any difference between two output files, and return the answers
    of both sides. The last 4 bytes of a Triangle are padding, which says
    nothing."""
    tree = NODE * used
    answers = tree + TRIANGLE * triangles
    if not len(native) == len(wasm) == answers + 2 * ANSWER * rays:
        raise BadOutput("an output has the wrong size")
    if native != wasm:
        if native[:tree] != wasm[:tree]:
            raise BadOutput("the nodes differ")
        if any(native[at:at + 76] != wasm[at:at + 76] for at in range(tree, answers, TRIANGLE)):
            raise BadOutput("the triangles of the trees differ")
        for at in range(answers, len(native), ANSWER):
            if native[at:at + ANSWER] != wasm[at:at + ANSWER]:
                side, ray = divmod((at - answers) // ANSWER, rays)
                raise BadOutput(f"ray {ray} differs, {SIDES[side]}")
    found = list(struct.iter_unpack("<II4d", native[answers:]))
    return found[:rays], found[rays:]


def sides(both, fronts, sets):
    """Count, for each set, what leaving out the backs changes."""
    out, at = {}, 0
    for name, n in sets.items():
        c = out[name] = {"rays": n, "hits": 0, "back_first": 0, "front_behind": 0}
        for a, b in zip(both[at:at + n], fronts[at:at + n], strict=True):
            hit, back = a[0] != MISS, a[0] != MISS and not a[1]
            # without a back in the way both are the same; otherwise the
            # front is no nearer, and is a front
            if not back and a != b or back and b[0] != MISS and (not b[1] or b[2] < a[2]):
                raise BadOutput("the two sides contradict each other: " + name)
            c["hits"] += hit
            c["back_first"] += back
            c["front_behind"] += back and b[0] != MISS
        at += n
    if not any(c["front_behind"] for c in out.values()) or not any(c["back_first"] > c["front_behind"] for c in out.values()):
        raise BadOutput("no ray tells the two sides apart")
    return out


# ---- running ----

def prepare(work, kern):
    """Build everything at once. Returns the sets of rays, and what
    extract.mjs says of the city."""
    if kern is None:
        kern = work / "kern"
        block.call(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"])
    source = work / "source"
    source.mkdir()
    (source / "picking.kern").write_text(block.joined_source())
    for name in ("pick.kern", "native.kern"):
        (source / name).write_text((HERE / name).read_text())

    def library(opt):
        block.call([kern, "build", "--target=wasm32", "--opt=" + opt, "-o", work / (opt + ".wasm"), HERE / "pick.kern"])

    def scene():
        block.call([kern, "build", "--target=wasm32", "--opt=release", "-o", work / "scene.wasm"], block.DEMO)
        about = json.loads(block.call(["node", HERE.parent / "block/extract.mjs", work / "scene.wasm", work / "city.bin"]))
        return json.loads(block.call(["node", HERE / "rays.mjs", work / "city.bin", work / "input.bin"])), about

    with ThreadPoolExecutor() as pool:
        jobs = [pool.submit(library, opt) for opt in ("release", "debug")]
        jobs.append(pool.submit(block.call, [kern, "build", "--opt=release", "-o", work / "native",
                                             "native.kern", "pick.kern", "picking.kern"], source))
        sets, about = pool.submit(scene).result()
        for job in jobs:
            job.result()
    if tuple(sets) != SETS:
        raise BadOutput("other sets of rays")
    return sets, about


def command(work, program, output, builds, rounds, sets, part=None):
    files = [work / "input.bin", work / output, builds, rounds]
    if program != "native":
        return ["node", HERE / "pick.mjs", work / (program + ".wasm"), *files, *sets.values()]
    tested = [0, 0, 1] if part is None else [TESTED, part, PARTS]
    return [work / "native", *files, time.CLOCK_THREAD_CPUTIME_ID, *tested, *sets.values()]


def check(work, sets, triangles):
    """Compare every answer of the three builds, and hold them to the plain
    test in PARTS processes."""
    jobs = {"release": None, "debug": None, **{f"native{i}": i for i in range(PARTS)}}

    def start(name):
        program = "native" if name.startswith("native") else name
        text = block.call(command(work, program, name + ".out", 1, 0, sets, jobs[name]))
        return parse(text, "native" if program == "native" else "wasm32", 0, 1)

    with ThreadPoolExecutor(len(jobs)) as pool:
        runs = dict(zip(jobs, pool.map(start, jobs)))
    mesh = runs["native0"]["mesh"]
    if mesh[0] != triangles or any(run["mesh"] != mesh for run in runs.values()):
        raise BadOutput("the trees differ in size")
    native = (work / "native0.out").read_bytes()
    for name in ("release", "debug"):
        both, fronts = compare(native, (work / (name + ".out")).read_bytes(), mesh[0], mesh[2], sum(sets.values()))
    counts = sides(both, fronts, sets)
    want = sum(i < TESTED or i % 32 == 0 or a != b for i, (a, b) in enumerate(zip(both, fronts)))
    tested = sum(runs[f"native{i}"]["tested"] for i in range(PARTS))
    if tested != want:
        raise BadOutput(f"{tested} rays were held to the plain test, not {want}")
    return {"triangles": mesh[0], "positions": mesh[1], "nodes": mesh[2], "tested": tested,
            "memory": dict(zip(("initial", "total", "mesh", "nodes", "triangles"), runs["release"]["memory"])), "sides": counts}, native


def measure(work, sets, native, turns):
    """Time the two engines one after the other, turn by turn. Their last
    answers must still be those that were checked."""
    samples = {engine: [] for engine in ENGINES}
    for turn in range(turns):
        for engine in ENGINES if turn % 2 == 0 else ENGINES[::-1]:
            print(f"timing {engine}, {turn + 1} of {turns}", file=sys.stderr, flush=True)
            program = "native" if engine == "native" else "release"
            load = os.getloadavg()[0]
            run = parse(block.call(command(work, program, "timed.out", BUILDS, ROUNDS, sets)), engine, ROUNDS, BUILDS)
            if (work / "timed.out").read_bytes() != native:
                raise BadOutput("a timed pass answered differently")
            samples[engine].append({"load": round(load, 1), **{k: run[k] for k in ("build", "pass", "plain", "calls") if run[k]}})
    return samples


# ---- tables ----

def median(samples, read):
    """The median over every sample that read finds in the processes."""
    return statistics.median(x for run in samples for x in read(run))


def megabytes(n):
    return f"{n / 1e6:.1f} MB"


def timings(report):
    """Rows of a name and the medians of both engines, in ns."""
    runs = [report["samples"][engine] for engine in ENGINES]
    rows = [("first build in a process", [median(r, lambda x: x["build"][:1]) for r in runs]),
            ("later builds", [median(r, lambda x: x["build"][1:]) for r in runs])]
    for name, c in report["checked"]["sides"].items():
        for side in SIDES:
            for column, label, passes in ((0, "after a plain test", 1), (1, "repeated", REPEATS)):
                rows.append((f"{name}, {side}, {label}", [
                    median(r, lambda x: [s[column] / c["rays"] / passes for s in x["pass"][f"{name} {side}"]]) for r in runs]))
    for side in SIDES:
        rows.append((f"picture, {side}, no tree", [median(r, lambda x: [ns / PLAIN_RAYS for ns in x["plain"][side]]) for r in runs]))
    return rows


def tables(report):
    checked, m = report["checked"], report["checked"]["memory"]
    out = block.heading(["Rays"], "Number", "Hit", "Back first", "and a front behind")
    for name, c in checked["sides"].items():
        out.append(block.row(name, *(f"{c[k]:,}" for k in ("rays", "hits", "back_first", "front_behind"))))
    n = checked["triangles"]
    out += ["", *block.heading(["Memory"], "Size", "Bytes for each triangle")]
    for name, size in (("nodes, reserved", m["nodes"]), ("nodes, used", NODE * checked["nodes"]), ("triangles", m["triangles"]),
                       ("mesh, needed only to build", m["mesh"]), ("the module's stack and data", m["initial"])):
        out.append(block.row(name, megabytes(size), f"{size / n:.1f}"))
    if "samples" in report:
        out += ["", *block.heading(["Time"], "Native", "wasm32", "wasm32 / native")]
        for name, (a, b) in timings(report):
            out.append(block.row(name, picking.time_text(a), picking.time_text(b), f"{b / a:.2f}"))
        for side in SIDES:
            rays = checked["sides"]["pointer"]["rays"]
            ns = median(report["samples"]["wasm32"], lambda x: [t / rays for t in x["calls"][side]])
            out.append(block.row(f"pointer, {side}, a call for each ray", "", picking.time_text(ns), ""))
    return "\n".join(out) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="check every answer and time nothing")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--turns", type=int, default=6, help="processes of each engine to time (default 6)")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the samples here as JSON")
    args = parser.parse_args()
    if args.show:
        print(tables(json.loads(args.show.read_text())), end="")
        return
    if args.turns < 1:
        parser.error("--turns must be positive")
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        sets, about = prepare(work, args.kern and args.kern.resolve())
        print("checking the answers", file=sys.stderr, flush=True)
        checked, native = check(work, sets, about["triangles"])
        report = {
            "revision": picking.output("git", "rev-parse", "HEAD"),
            "sources_sha256": {str(p.relative_to(ROOT)): picking.sha256(p) for p in (
                ROOT / "std/bvh.kern", HERE.parent / "picking.kern", HERE.parent / "block/extract.mjs",
                *(HERE / name for name in ("pick.kern", "native.kern", "pick.mjs", "rays.mjs")))},
            "compiler": "given with --kern" if args.kern else "./cmd/kern",
            "clang": picking.output("clang", "--version").splitlines()[0],
            "node": picking.output("node", "--version"),
            "host": platform.platform(), "processor": picking.processor(),
            "module_bytes": (work / "release.wasm").stat().st_size,
            "input_sha256": picking.sha256(work / "input.bin"), "output_sha256": picking.sha256(work / "release.out"),
            "city": about, "checked": checked,
        }
        if not args.smoke:
            report["samples"] = measure(work, sets, native, args.turns)
    if args.output:
        args.output.write_text(json.dumps(report, indent=1) + "\n")
    print(tables(report), end="")
    print(f"\nEvery answer agreed, and {checked['tested']:,} rays with testing every triangle.")


if __name__ == "__main__":
    main()
