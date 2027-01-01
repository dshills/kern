"""Time the sweeps of std/sweep: one size, a uniform taper, and one per axis.

    python3 bench/sweep/sweeping.py --smoke    correctness in seconds
    python3 bench/sweep/sweeping.py            correctness and times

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
# stations, closed, corners: the sizes of Spline Flight
SHAPES = {"rib": (37, 0, 8), "deck": (144, 1, 6), "rail": (144, 1, 4)}
KINDS = {
    "plain": "`sweep_into`",
    "uniform-one": "`sweep_scaled_into`, scales of 1",
    "axes-one": "`sweep_scaled_xy_into`, scales of 1",
    "uniform": "`sweep_scaled_into`, taper",
    "axes-equal": "`sweep_scaled_xy_into`, same taper",
    "axes": "`sweep_scaled_xy_into`, taper per axis",
}
# a kind, and the one that makes the same mesh
EQUALS = {"uniform-one": "plain", "axes-one": "plain", "axes-equal": "uniform"}
ROUNDS, CALLS = 60, 200  # every kind takes every place in a round 10 times


class BadOutput(Exception):
    """The program's output is not a complete, consistent run."""


def stages(shape):
    return ("table", "samples", "frames") if SHAPES[shape][1] else ("frames",)


def mesh_size(stations, closed, corners):
    """Vertices, indices and scratch elements, worked out apart from the program."""
    spans = stations if closed else stations - 1
    caps = 0 if closed else 2
    vertices = 2 * corners * (spans + 1) + caps * corners
    triangles = 2 * corners * spans + caps * (corners - 2)
    return vertices, 3 * triangles, 0 if closed else 3 * corners


def parse(text, shape, rounds):
    """Turn one run's output into a record, and refuse anything odd."""
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise BadOutput("the run did not finish: " + text[-200:])
    case = {"shape": shape, "normals": {}, "path_ns": {s: [] for s in stages(shape)}, "mesh_ns": {k: [] for k in KINDS}}
    for kind, *f in lines[:-1]:
        if kind in ("path", "mesh") and len(f) == 3:
            times = case[kind + "_ns"].get(f[0])
            if times is None or int(f[1]) != len(times) or int(f[2]) <= 0:
                raise BadOutput("bad time: " + " ".join(f))
            times.append(int(f[2]))
        elif kind == "shape" and f[0] == shape and "vertices" not in case:
            size = tuple(map(int, f[1:]))
            if size != SHAPES[shape] + mesh_size(*SHAPES[shape]):
                raise BadOutput("wrong size: " + " ".join(f))
            case.update(zip(("stations", "closed", "corners", "vertices", "indices", "scratch"), size))
        elif kind == "sizes" and len(f) == 3 and "sizes" not in case:
            case["sizes"] = dict(zip(("frame", "vertex", "uv"), map(int, f)))
        elif kind == "normals" and f[0] in EQUALS and f[0] not in case["normals"]:
            case["normals"][f[0]] = int(f[1]) / 1e12
        else:
            raise BadOutput("unexpected line: " + " ".join([kind, *f]))
    times = [*case["path_ns"].values(), *case["mesh_ns"].values()]
    if "vertices" not in case or "sizes" not in case or set(case["normals"]) != set(EQUALS) or any(len(t) != rounds for t in times):
        raise BadOutput("records are missing")
    return case


def ratios(case, kind, base):
    """Quartiles of the ratio of two kinds, taken round by round."""
    each = [a / b for a, b in zip(case["mesh_ns"][kind], case["mesh_ns"][base])]
    if len(each) == 1:
        return each * 3
    return statistics.quantiles(each, n=4, method="inclusive")


def ratio_text(quartiles):
    low, middle, high = quartiles
    return f"{middle:.2f}x ({low:.2f} to {high:.2f})"


def memory(case):
    """Bytes of each slice that the caller provides."""
    size, n = case["sizes"], case["stations"]
    return {"output": case["vertices"] * (size["vertex"] + size["uv"]) + 4 * case["indices"], "scratch": 4 * case["scratch"],
            "frames": n * size["frame"], "uniform": 8 * n, "axes": 16 * n}


def sizes_table(report):
    out = ["| Shape | Stations | Corners | Vertices | Triangles | Output | Scratch | Frames | Scales | Scales per axis |",
           "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for c in report["cases"]:
        m = memory(c)
        out.append(f"| {c['shape']} | {c['stations']} | {c['corners']} | {c['vertices']:,} | {c['indices'] // 3:,} | "
                   + " | ".join(f"{m[k]:,} B" for k in ("output", "scratch", "frames", "uniform", "axes")) + " |")
    return out


def tables(report):
    calls = report["calls"]

    def times(samples):
        return f"{picking.time_text(statistics.median(samples) / calls)} | {picking.time_text(min(samples) / calls)}"

    out = sizes_table(report)
    out += ["", "| Shape | Sweep | Median | Fastest | Time / plain |", "| --- | --- | ---: | ---: | ---: |"]
    for c in report["cases"]:
        for kind, name in KINDS.items():
            ratio = "1" if kind == "plain" else ratio_text(ratios(c, kind, "plain"))
            out.append(f"| {c['shape']} | {name} | {times(c['mesh_ns'][kind])} | {ratio} |")
    out += ["", "| Shape | Same taper: per axis / uniform |", "| --- | ---: |"]
    out += [f"| {c['shape']} | {ratio_text(ratios(c, 'axes-equal', 'uniform'))} |" for c in report["cases"]]
    out += ["", "| Path | Step | Median | Fastest |", "| --- | --- | ---: | ---: |"]
    for c in report["cases"]:
        for stage, samples in c["path_ns"].items():
            out.append(f"| {c['shape']} | {stage} | {times(samples)} |")
    return "\n".join(out) + "\n"


def compile_sweeping(work, kern):
    if kern is None:
        kern = work / "kern"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    binary = work / "sweeping"
    done = subprocess.run([kern, "build", "--opt=release", "-o", binary, HERE / "sweeping.kern"],
                          cwd=ROOT, capture_output=True, text=True)
    if done.returncode or not binary.exists():
        raise SystemExit("The benchmark did not compile.\n" + done.stdout + done.stderr)
    return binary


def measure(binary, rounds, calls):
    cases = []
    for shape in SHAPES:
        print(shape, file=sys.stderr, flush=True)
        load = os.getloadavg()[0]
        done = subprocess.run([binary, shape, *map(str, (rounds, calls, time.CLOCK_THREAD_CPUTIME_ID))],
                              capture_output=True, text=True, timeout=3600)
        if done.returncode:
            raise SystemExit(f"{shape}: exit {done.returncode}\n" + done.stdout[-500:] + done.stderr[-2000:])
        case = parse(done.stdout, shape, rounds)
        case["load"] = round(load, 1)
        cases.append(case)
    return cases


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="one call of everything: checks answers, not speed")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--rounds", type=int, help=f"samples of each time (default {ROUNDS}, smoke 1)")
    parser.add_argument("--calls", type=int, help=f"calls in a sample (default {CALLS}, smoke 1)")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the samples here as JSON")
    args = parser.parse_args()
    if args.show:
        print(tables(json.loads(args.show.read_text())), end="")
        return
    rounds = args.rounds if args.rounds is not None else 1 if args.smoke else ROUNDS
    calls = args.calls if args.calls is not None else 1 if args.smoke else CALLS
    if rounds < 1 or calls < 1:
        parser.error("--rounds and --calls must be positive")
    with tempfile.TemporaryDirectory() as tmp:
        binary = compile_sweeping(Path(tmp), args.kern and args.kern.resolve())
        report = {
            "revision": picking.output("git", "rev-parse", "HEAD"),
            "std_sweep_sha256": picking.sha256(ROOT / "std/sweep.kern"),
            "sweeping_sha256": picking.sha256(HERE / "sweeping.kern"),
            "compiler": "given with --kern" if args.kern else "./cmd/kern",
            "clang": picking.output("clang", "--version").splitlines()[0],
            "host": platform.platform(), "processor": picking.processor(),
            "clock": "CLOCK_THREAD_CPUTIME_ID", "rounds": rounds, "calls": calls,
            "cases": measure(binary, rounds, calls),
        }
    if args.output:
        picking.write(report, args.output)
    print("\n".join(sizes_table(report)) + "\n" if args.smoke else tables(report), end="")
    loads = [case["load"] for case in report["cases"]]
    far = max(d for case in report["cases"] for d in case["normals"].values())
    print(f"\nEvery mesh passed. Normals of equal meshes differ by at most {far:.1g}. "
          f"One-minute load {min(loads)} to {max(loads)}.")


if __name__ == "__main__":
    main()
