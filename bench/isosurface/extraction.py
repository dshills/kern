"""Time isosurface.sample, measure and extract, and mesh.normals on the result.

    python3 bench/isosurface/extraction.py --smoke    correctness in seconds
    python3 bench/isosurface/extraction.py            correctness and times

README.md explains the measurement.
"""
import argparse
import json
import math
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
MODELS = {"sphere": 2, "bracket": -10}  # Euler characteristics
SIZES = {"small": 32, "medium": 64, "large": 128}  # cells along each axis
STEPS = {"sample": "`sample`", "measure": "`measure`", "extract": "`extract`", "normals": "`mesh.normals`"}
ROUNDS = 48  # every step on every mesh takes each of the 24 places twice
CALLS = {"small": 16, "medium": 4, "large": 1}
MESH = ("cells", "samples", "active", "vertices", "triangles", "euler", "snapped", "skipped")
ACCURACY = ("volume", "distance", "normal", "mean_normal")


class BadOutput(Exception):
    """The program's output is not a complete, consistent run."""


def parse(text, rounds):
    """Turn a run's output into a record per mesh, and refuse anything odd."""
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise BadOutput("the run did not finish: " + text[-200:])
    cases = {(model, size): {"model": model, "size": size, "ns": {step: [] for step in STEPS}}
             for model in MODELS for size in SIZES}
    for line in lines[:-1]:
        kind, f = line[0] if line else "", line[1:]
        if kind == "mesh" and len(f) == 10 and tuple(f[:2]) in cases and "cells" not in cases[*f[:2]]:
            cases[*f[:2]].update(zip(MESH, map(int, f[2:])))
        elif kind == "accuracy" and len(f) == 7 and tuple(f[:2]) in cases and "volume" not in cases[*f[:2]]:
            cases[*f[:2]].update(zip(ACCURACY, (int(x) / 1e12 for x in f[2:6])), smooth=int(f[6]))
        elif kind == "time" and len(f) == 5 and f[0] in STEPS and tuple(f[1:3]) in cases:
            times = cases[*f[1:3]]["ns"][f[0]]
            if int(f[3]) != len(times) or int(f[4]) <= 0:
                raise BadOutput("bad time: " + " ".join(f))
            times.append(int(f[4]))
        else:
            raise BadOutput("unexpected line: " + " ".join(line))
    for case in cases.values():
        if "cells" not in case or "volume" not in case or any(len(t) != rounds for t in case["ns"].values()):
            raise BadOutput("records are missing")
        n = SIZES[case["size"]]
        if (case["cells"], case["samples"], case["euler"]) != (n, (n + 1) ** 3, MODELS[case["model"]]):
            raise BadOutput(f"wrong grid or genus: {case['model']} {case['size']}")
        # a closed surface has 3 edges for 2 triangles, which fixes their number
        if case["triangles"] != 2 * (case["vertices"] - case["euler"]):
            raise BadOutput(f"wrong size: {case['model']} {case['size']}")
    converges(cases)
    return list(cases.values())


def converges(cases):
    """Each size halves the cells, so the errors must fall at the method's rates."""
    def falls(name, errors, low, high):
        for coarse, fine in zip(errors, errors[1:]):
            if not (fine > 0 and low < coarse / fine < high):
                raise BadOutput(f"{name} does not converge: {errors}")

    sphere, bracket = ([cases[model, size] for size in SIZES] for model in MODELS)
    falls("the sphere's distance", [c["distance"] for c in sphere], 3.5, 4.5)
    falls("the sphere's volume", [4 / 3 * math.pi - c["volume"] for c in sphere], 3.5, 4.5)
    falls("the sphere's mean normal", [c["mean_normal"] for c in sphere], 1.7, 2.3)
    # no formula for this volume, but the steps towards it must shrink too
    volumes = [c["volume"] for c in bracket]
    falls("the bracket's volume", [b - a for a, b in zip(volumes, volumes[1:])], 3, 8)


def each_call(report, case, step):
    return [ns / report["calls"][case["size"]] for ns in case["ns"][step]]


def unit(step):
    """What a step's cost is divided by: it visits samples, or triangles."""
    return "triangles" if step == "normals" else "samples"


def quartiles(xs):
    return xs * 3 if len(xs) == 1 else statistics.quantiles(xs, n=4, method="inclusive")


def growth(report, model, step):
    """Quartiles of the large grid's time per unit over the small one's, round by round."""
    cases = {c["size"]: c for c in report["cases"] if c["model"] == model}
    small, large = ([ns / cases[size][unit(step)] for ns in each_call(report, cases[size], step)] for size in ("small", "large"))
    return quartiles([b / a for a, b in zip(small, large)])


def passes(report, case):
    """Quartiles of extract's time over measure's, round by round."""
    return quartiles([b / a for a, b in zip(each_call(report, case, "measure"), each_call(report, case, "extract"))])


def ratio_text(quarters):
    low, middle, high = quarters
    return f"{middle:.2f}x ({low:.2f} to {high:.2f})"


def sizes_table(report):
    out = ["| Model | Grid | Samples | Active cells | Vertices | Triangles | Euler | Largest distance | Mean normal error |",
           "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for c in report["cases"]:
        share = c["active"] / c["cells"] ** 3
        out.append(f"| {c['model']} | {c['size']}, {c['cells']}³ cells | {c['samples']:,} | {c['active']:,} ({share:.1%}) | {c['vertices']:,} | "
                   f"{c['triangles']:,} | {c['euler']} | {c['distance']:.2g} | {c['mean_normal']:.2g} |")
    return out


def tables(report):
    out = sizes_table(report)
    out += ["", "| Step | Model | Grid | Median | Fastest | Per sample | Per triangle |",
            "| --- | --- | --- | ---: | ---: | ---: | ---: |"]
    for step, name in STEPS.items():
        for c in report["cases"]:
            each = each_call(report, c, step)
            middle = statistics.median(each)
            per = f"{middle / c['samples']:.2f} ns" if unit(step) == "samples" else "–"
            out.append(f"| {name} | {c['model']} | {c['size']} | {picking.time_text(middle)} | {picking.time_text(min(each))} | "
                       f"{per} | {middle / c['triangles']:.1f} ns |")
    out += ["", "| Step | Unit | Sphere, large / small | Bracket, large / small |", "| --- | --- | ---: | ---: |"]
    for step, name in STEPS.items():
        out.append(f"| {name} | {unit(step)[:-1]} | " + " | ".join(ratio_text(growth(report, model, step)) for model in MODELS) + " |")
    out += ["", "| Model | Grid | `extract` / `measure` |", "| --- | --- | ---: |"]
    for c in report["cases"]:
        out.append(f"| {c['model']} | {c['size']} | {ratio_text(passes(report, c))} |")
    return "\n".join(out) + "\n"


def compile_extraction(work, kern):
    if kern is None:
        kern = work / "kern"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    binary = work / "extraction"
    done = subprocess.run([kern, "build", "--opt=release", "-o", binary, HERE / "extraction.kern"],
                          cwd=ROOT, capture_output=True, text=True)
    if done.returncode or not binary.exists():
        raise SystemExit("The benchmark did not compile.\n" + done.stdout + done.stderr)
    return binary


def measure(binary, rounds, calls):
    done = subprocess.run([binary, *map(str, (rounds, *(calls[size] for size in SIZES), time.CLOCK_THREAD_CPUTIME_ID))],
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
        binary = compile_extraction(Path(tmp), args.kern and args.kern.resolve())
        before = os.getloadavg()[0]
        cases = measure(binary, rounds, calls)
        report = {
            "revision": picking.output("git", "rev-parse", "HEAD"),
            "std_sha256": {name: picking.sha256(ROOT / f"std/{name}.kern") for name in ("isosurface", "sdf", "mesh", "geometry", "spatial")},
            "extraction_sha256": picking.sha256(HERE / "extraction.kern"),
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
