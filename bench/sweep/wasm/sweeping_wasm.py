"""Time the sweeps of std/sweep inside a wasm32 module, and hold their meshes
to those of the native program.

    python3 bench/sweep/wasm/sweeping_wasm.py --smoke    answers only
    python3 bench/sweep/wasm/sweeping_wasm.py            answers and times

README.md explains the measurement. The shapes, the checks and much of the
report come from ../sweeping.kern and ../sweeping.py.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import platform
import statistics
import sys
import tempfile
import time

HERE = Path(__file__).resolve().parent
sys.path[:0] = [str(HERE.parent), str(HERE.parents[1] / "bvh/block")]
import block  # noqa: E402
import sweeping  # noqa: E402

picking, ROOT = block.picking, block.ROOT
BadOutput, SHAPES, KINDS = sweeping.BadOutput, sweeping.SHAPES, list(sweeping.KINDS)
ENGINES = ("native", "wasm32")
SIZES = [104, 24, 8]  # bytes of a frame, a vertex and a texture coordinate
# In each process every kind takes every place in a round once.
TURNS, ROUNDS, CALLS, FIRSTS = 10, 6, 200, 6


# ---- the two programs' output ----

def parse(text, engine, shape, rounds):
    """Turn one process's records into a dictionary, and refuse anything odd."""
    run = {"mesh_ns": {k: [] for k in KINDS}}
    want = {"sizes": SIZES}
    if engine == "native":
        want["shape"] = [shape, *SHAPES[shape], *sweeping.mesh_size(*SHAPES[shape])]
    normals = {}
    try:
        lines = block.records(text)
        for kind, *f in lines:
            if kind == "mesh" and int(f[1]) == len(run["mesh_ns"][f[0]]) and len(f) == 3 and int(f[2]) > 0:
                run["mesh_ns"][f[0]].append(int(f[2]))
            elif kind in want and f == [str(x) for x in want[kind]]:
                del want[kind]
            elif kind == "normals" and engine == "native" and f[0] in sweeping.EQUALS and f[0] not in normals:
                normals[f[0]] = int(f[1])
            elif kind == "first" and engine == "wasm32" and "first" not in run and f[0] in KINDS and int(f[1]) > 0:
                run["first"] = [f[0], int(f[1])]
            elif kind == "memory" and engine == "wasm32" and "memory" not in run and len(f) == 2:
                run["memory"] = [int(x) for x in f]
            else:
                raise ValueError
    except picking.BadOutput as e:
        raise BadOutput(str(e)) from e
    except (KeyError, IndexError, ValueError) as e:
        raise BadOutput("unexpected line: " + " ".join([kind, *f])) from e
    whole = set(normals) == set(sweeping.EQUALS) if engine == "native" else "first" in run and "memory" in run
    if want or not whole or any(len(s) != rounds for s in run["mesh_ns"].values()):
        raise BadOutput("records are missing")
    return run


def compare(native, wasm, shape):
    """Refuse any difference between two output files."""
    vertices, indices, _ = sweeping.mesh_size(*SHAPES[shape])
    lists = (("vertex", 24, vertices + 1), ("texture coordinate", 8, vertices + 1), ("index", 4, indices + 1))
    if not len(native) == len(wasm) == len(KINDS) * sum(size * n for _, size, n in lists):
        raise BadOutput(f"{shape}: an output has the wrong size")
    if native == wasm:
        return
    at = 0
    for kind in KINDS:
        for name, size, n in lists:
            for i in range(n):
                if native[at:at + size] != wasm[at:at + size]:
                    raise BadOutput(f"{shape}, {kind}: {name} {i} differs")
                at += size


# ---- running ----

def prepare(work, kern):
    """Build the library for release and for debug, and the native program."""
    if kern is None:
        kern = work / "kern"
        block.call(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"])
    source, main = (HERE.parent / "sweeping.kern").read_text(), "\nfunc main() -> i32 {"
    if source.count(main) != 1:
        raise SystemExit("sweeping.kern has no main to rename")
    joined = work / "source"
    joined.mkdir()
    (joined / "sweeping.kern").write_text(source.replace(main, "\nfunc sweeping_main() -> i32 {"))
    for name in ("mesh.kern", "native.kern"):
        (joined / name).write_text((HERE / name).read_text())
    builds = [(["--target=wasm32", "--opt=" + opt, "-o", work / (opt + ".wasm"), "mesh.kern"]) for opt in ("release", "debug")]
    builds.append(["--opt=release", "-o", work / "native", "native.kern", "mesh.kern", "sweeping.kern"])
    with ThreadPoolExecutor() as pool:
        list(pool.map(lambda args: block.call([kern, "build", *args], joined), builds))


def start(work, program, shape, rounds, calls, first=0):
    """Run one process. Returns its records and its output file."""
    output = work / f"{program}.{shape}.out"
    if program == "native":
        # its input file is the same each time; the check is in measure
        args = [work / "native", shape, work / f"{shape}.again", output, rounds, calls, time.CLOCK_THREAD_CPUTIME_ID]
    else:
        args = ["node", HERE / "mesh.mjs", work / (program + ".wasm"), work / f"{shape}.in", output, rounds, calls, first]
    output.unlink(missing_ok=True)
    run = parse(block.call(args), "native" if program == "native" else "wasm32", shape, rounds)
    return run, output.read_bytes()


def check(work, shape):
    """Compare the meshes of the three builds. Returns the native ones."""
    _, native = start(work, "native", shape, 0, 1)
    (work / f"{shape}.again").replace(work / f"{shape}.in")
    for program in ("release", "debug"):
        run, wasm = start(work, program, shape, 0, 1)
        compare(native, wasm, shape)
        if program == "release":
            memory = run["memory"]
    return native, memory


def measure(work, shape, native, turns, rounds, calls, firsts):
    """Time the two engines one after the other, turn by turn, and then the
    first call in new processes. All must still make the meshes checked."""
    given = (work / f"{shape}.in").read_bytes()
    samples, first = {engine: [] for engine in ENGINES}, {k: [] for k in KINDS}
    for turn in range(turns):
        for engine in ENGINES if turn % 2 == 0 else ENGINES[::-1]:
            load = round(os.getloadavg()[0], 1)
            run, output = start(work, "native" if engine == "native" else "release", shape, rounds, calls)
            compare(native, output, shape)
            samples[engine].append({"load": load, "mesh_ns": run["mesh_ns"]})
        if (work / f"{shape}.again").read_bytes() != given:
            raise BadOutput(f"{shape}: the native program made another input")
    for _ in range(firsts):
        for i, kind in enumerate(KINDS):
            run, output = start(work, "release", shape, 0, 1, i)
            compare(native, output, shape)
            if run["first"][0] != kind:
                raise BadOutput("another kind came first")
            first[kind].append(run["first"][1])
    return {"samples": samples, "first_ns": first}


# ---- tables ----

def together(case, engine):
    """All rounds of an engine, in the form that sweeping.ratios reads."""
    return {"mesh_ns": {k: [ns for run in case["samples"][engine] for ns in run["mesh_ns"][k]] for k in KINDS}}


def against_native(case, kind):
    """Quartiles of wasm32 / native, from the medians of each turn."""
    medians = {e: [statistics.median(run["mesh_ns"][kind]) for run in case["samples"][e]] for e in ENGINES}
    return sweeping.ratios({"mesh_ns": medians}, "wasm32", "native")


def tables(report):
    calls, cases = report["calls"], report["cases"]
    both = [(c, {e: together(c, e) for e in ENGINES}) for c in cases]

    def time_of(samples):
        return picking.time_text(statistics.median(samples))

    out = block.heading(["Shape", "Sweep"], "Native", "wasm32", "wasm32 / native", "First call, wasm32")
    for c, runs in both:
        for kind, name in sweeping.KINDS.items():
            out.append(block.row(c["shape"], name, *(time_of([ns / calls for ns in runs[e]["mesh_ns"][kind]]) for e in ENGINES),
                                 sweeping.ratio_text(against_native(c, kind)), time_of(c["first_ns"][kind])))
    out += ["", *block.heading(["Shape", "Sweep"], "Time / plain, native", "Time / plain, wasm32")]
    for c, runs in both:
        for kind, name in sweeping.KINDS.items():
            if kind != "plain":
                out.append(block.row(c["shape"], name, *(sweeping.ratio_text(sweeping.ratios(runs[e], kind, "plain")) for e in ENGINES)))
    out += ["", *block.heading(["Same taper: per axis / uniform"], "Native", "wasm32")]
    for c, runs in both:
        out.append(block.row(c["shape"], *(sweeping.ratio_text(sweeping.ratios(runs[e], "axes-equal", "uniform")) for e in ENGINES)))
    return "\n".join(out) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="check every mesh and time nothing")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--turns", type=int, default=TURNS, help=f"processes of each engine for a shape (default {TURNS})")
    parser.add_argument("--rounds", type=int, default=ROUNDS, help=f"samples of each sweep in a process (default {ROUNDS})")
    parser.add_argument("--calls", type=int, default=CALLS, help=f"calls in a sample (default {CALLS})")
    parser.add_argument("--firsts", type=int, default=FIRSTS, help=f"processes for each first call (default {FIRSTS})")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the samples here as JSON")
    args = parser.parse_args()
    if args.show:
        print(tables(json.loads(args.show.read_text())), end="")
        return
    if min(args.turns, args.rounds, args.calls, args.firsts) < 1:
        parser.error("--turns, --rounds, --calls and --firsts must be positive")
    if args.smoke and args.output:
        parser.error("--smoke has no samples to write")
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        prepare(work, args.kern and args.kern.resolve())
        checked = {shape: check(work, shape) for shape in SHAPES}
        size = (work / "release.wasm").stat().st_size
        print(f"All {len(SHAPES) * len(KINDS)} meshes are the same bytes in the native program and in the wasm32 module, "
              "built for release and for debug.")
        if args.smoke:
            return
        cases = []
        for shape, (native, memory) in checked.items():
            print("timing " + shape, file=sys.stderr, flush=True)
            cases.append({"shape": shape, "memory": memory,
                          **measure(work, shape, native, args.turns, args.rounds, args.calls, args.firsts)})
    report = {
        "revision": picking.output("git", "rev-parse", "HEAD"),
        "sources_sha256": {str(p.relative_to(ROOT)): picking.sha256(p) for p in (
            ROOT / "std/sweep.kern", HERE.parent / "sweeping.kern", *(HERE / n for n in ("mesh.kern", "native.kern", "mesh.mjs")))},
        "compiler": "given with --kern" if args.kern else "./cmd/kern",
        "clang": picking.output("clang", "--version").splitlines()[0],
        "node": picking.output("node", "--version"),
        "host": platform.platform(), "processor": picking.processor(),
        "module_bytes": size, "turns": args.turns, "rounds": args.rounds, "calls": args.calls, "firsts": args.firsts,
        "cases": cases,
    }
    if args.output:
        picking.write(report, args.output)
    print("\n" + tables(report), end="")
    loads = [run["load"] for c in cases for runs in c["samples"].values() for run in runs]
    print(f"\nThe module is {size:,} bytes. One-minute load {min(loads)} to {max(loads)}.")


if __name__ == "__main__":
    main()
