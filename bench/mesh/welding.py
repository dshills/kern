"""Time mesh.weld, mesh.smooth_normals and edges.prepare_welded on a torus.

    python3 bench/mesh/welding.py --smoke    correctness in seconds
    python3 bench/mesh/welding.py            correctness and times

README.md explains the measurement.
"""
import argparse
import json
import os
from pathlib import Path
import platform
import statistics
import subprocess
import sys
import tempfile
import time

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "bvh"))
import run as picking  # noqa: E402

ROOT = picking.ROOT
SIZES = {"small": (64, 32), "large": (256, 128)}  # rings and sides
STEPS = {"weld": "`mesh.weld`", "normals": "`mesh.smooth_normals`", "edges": "`edges.prepare_welded`"}
ROUNDS = 60  # every step takes every place in a round 10 times
CALLS = {"small": 64, "large": 4}  # 16 times the triangles, a 16th of the calls


class BadOutput(Exception):
    """The program's output is not a complete, consistent run."""


def mesh_size(rings, sides):
    """Vertices, triangles, positions and edges, worked out apart from the program."""
    return (rings + 1) * (sides + 1), 2 * rings * sides, rings * sides, 3 * rings * sides


def parse(text, rounds):
    """Turn a run's output into a record per size, and refuse anything odd."""
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise BadOutput("the run did not finish: " + text[-200:])
    cases = {size: {"size": size, "ns": {step: [] for step in STEPS}} for size in SIZES}
    for kind, *f in lines[:-1]:
        if kind == "mesh" and len(f) == 7 and f[0] in SIZES and "vertices" not in cases[f[0]]:
            size = tuple(map(int, f[1:]))
            if size != SIZES[f[0]] + mesh_size(*SIZES[f[0]]):
                raise BadOutput("wrong size: " + " ".join(f))
            cases[f[0]].update(zip(("rings", "sides", "vertices", "triangles", "positions", "edges"), size))
        elif kind == "normals" and len(f) == 3 and f[0] in SIZES and "welded" not in cases[f[0]]:
            cases[f[0]].update(welded=int(f[1]) / 1e12, unwelded=int(f[2]) / 1e12)
        elif kind == "time" and len(f) == 4 and f[0] in STEPS and f[1] in SIZES:
            times = cases[f[1]]["ns"][f[0]]
            if int(f[2]) != len(times) or int(f[3]) <= 0:
                raise BadOutput("bad time: " + " ".join(f))
            times.append(int(f[3]))
        else:
            raise BadOutput("unexpected line: " + " ".join([kind, *f]))
    for case in cases.values():
        if "vertices" not in case or "welded" not in case or any(len(t) != rounds for t in case["ns"].values()):
            raise BadOutput("records are missing")
    small, large = cases["small"], cases["large"]
    # 4 times finer: a 16th of the error, give or take f32 rounding
    if not 12 < small["welded"] / large["welded"] < 20:
        raise BadOutput("the normals do not approach the torus's as the mesh gets finer")
    return list(cases.values())


def per_triangle(report, case, step):
    """Nanoseconds for each triangle, one number a round."""
    return [ns / report["calls"][case["size"]] / case["triangles"] for ns in case["ns"][step]]


def growth(report, step):
    """Quartiles of the large mesh's time per triangle over the small one's, round by round."""
    small, large = (per_triangle(report, case, step) for case in report["cases"])
    each = [b / a for a, b in zip(small, large)]
    return each * 3 if len(each) == 1 else statistics.quantiles(each, n=4, method="inclusive")


def sizes_table(report):
    out = ["| Mesh | Rings x sides | Vertices | Triangles | Positions | Edges | Normal error | Without welding |",
           "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for c in report["cases"]:
        out.append(f"| {c['size']} | {c['rings']} x {c['sides']} | {c['vertices']:,} | {c['triangles']:,} | {c['positions']:,} | "
                   f"{c['edges']:,} | {c['welded']:.2g} | {c['unwelded']:.2g} |")
    return out


def tables(report):
    out = sizes_table(report)
    out += ["", "| Step | Mesh | Median | Fastest | Median per triangle |", "| --- | --- | ---: | ---: | ---: |"]
    for step, name in STEPS.items():
        for c in report["cases"]:
            each = [ns / report["calls"][c["size"]] for ns in c["ns"][step]]
            out.append(f"| {name} | {c['size']} | {picking.time_text(statistics.median(each))} | {picking.time_text(min(each))} | "
                       f"{statistics.median(per_triangle(report, c, step)):.1f} ns |")
    out += ["", "| Step | Time per triangle, large / small |", "| --- | ---: |"]
    for step, name in STEPS.items():
        low, middle, high = growth(report, step)
        out.append(f"| {name} | {middle:.2f}x ({low:.2f} to {high:.2f}) |")
    return "\n".join(out) + "\n"


def compile_welding(work, kern):
    if kern is None:
        kern = work / "kern"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    binary = work / "welding"
    done = subprocess.run([kern, "build", "--opt=release", "-o", binary, HERE / "welding.kern"],
                          cwd=ROOT, capture_output=True, text=True)
    if done.returncode or not binary.exists():
        raise SystemExit("The benchmark did not compile.\n" + done.stdout + done.stderr)
    return binary


def measure(binary, rounds, calls):
    done = subprocess.run([binary, *map(str, (rounds, calls["small"], calls["large"], time.CLOCK_THREAD_CPUTIME_ID))],
                          capture_output=True, text=True, timeout=3600)
    if done.returncode:
        raise SystemExit(f"exit {done.returncode}\n" + done.stdout[-500:] + done.stderr[-2000:])
    return parse(done.stdout, rounds)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="one call of everything: checks answers, not speed")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--rounds", type=int, help=f"samples of each time (default {ROUNDS}, smoke 1)")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the samples here as JSON")
    args = parser.parse_args()
    if args.show:
        print(tables(json.loads(args.show.read_text())), end="")
        return
    rounds = args.rounds if args.rounds is not None else 1 if args.smoke else ROUNDS
    if rounds < 1:
        parser.error("--rounds must be positive")
    calls = dict.fromkeys(SIZES, 1) if args.smoke else CALLS
    with tempfile.TemporaryDirectory() as tmp:
        binary = compile_welding(Path(tmp), args.kern and args.kern.resolve())
        before = os.getloadavg()[0]
        cases = measure(binary, rounds, calls)
        report = {
            "revision": picking.output("git", "rev-parse", "HEAD"),
            "std_sha256": {name: picking.sha256(ROOT / f"std/{name}.kern") for name in ("mesh", "edges", "sort")},
            "welding_sha256": picking.sha256(HERE / "welding.kern"),
            "compiler": "given with --kern" if args.kern else "./cmd/kern",
            "clang": picking.output("clang", "--version").splitlines()[0],
            "host": platform.platform(), "processor": picking.processor(), "cores": os.cpu_count(),
            "load": [round(before, 1), round(os.getloadavg()[0], 1)],
            "clock": "CLOCK_THREAD_CPUTIME_ID", "rounds": rounds, "calls": calls, "cases": cases,
        }
    if args.output:
        picking.write(report, args.output)
    print("\n".join(sizes_table(report)) + "\n" if args.smoke else tables(report), end="")
    print(f"\nEvery answer passed. One-minute load {report['load'][0]} before and {report['load'][1]} after.")


if __name__ == "__main__":
    main()
