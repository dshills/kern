"""Slice meshes into sections, and compare the volume that gives with mass.measure.

    python3 bench/section/slicing.py --smoke    correctness in seconds
    python3 bench/section/slicing.py            correctness and times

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
CASES = {"axial": "Part, across the axis", "tilted": "Part, slanted", "sphere": "Sphere, slanted"}
SIZES = {"small": 64, "medium": 256, "large": 1024}  # segments around the part
SLICES = (16, 64, 256)
STEPS = ("cut", "join", "area", "mass", *(f"slices{n}" for n in SLICES))
QUICK_STEPS = ("area", "mass")
ROUNDS = 12
CALLS = {"small": 4, "medium": 1, "large": 1}
QUICK = 16  # times as many calls of the quick steps
BYTES = ("vertex", "segment", "path", "link")
STACK = ("volume", "outlines", "holes", "segments", "points", "most", "most_paths")
STD = ("section", "contour", "mass", "revolve", "icosphere", "refine", "mesh", "geometry", "scene", "sort")
# the part's half section, as in slicing.kern: radius and height
PROFILE = ((.125, -1), (1.25, -1), (1.25, -.5), (1, -.5), (.75, 1), (.6875, 1), (.5, 0), (.4375, 0), (.375, 1), (.3125, 1))


class BadOutput(Exception):
    """The program's output is not a complete, consistent run."""


def part_volume(segments):
    """The part's exact volume, with its circles replaced by regular polygons."""
    squares = sum((b[1] - a[1]) * (a[0] ** 2 + a[0] * b[0] + b[0] ** 2) / 3 for a, b in zip(PROFILE, PROFILE[1:] + PROFILE[:1]))
    return squares * segments / 2 * math.sin(2 * math.pi / segments)


def parse(text, rounds):
    """Turn a run's output into storage sizes and a record per mesh, and refuse anything odd."""
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise BadOutput("the run did not finish: " + text[-200:])
    sizes = {}
    cases = {(case, size): {"case": case, "size": size, "stacks": {}, "ns": {step: [] for step in STEPS}}
             for case in CASES for size in SIZES}
    for line in lines[:-1]:
        kind, f = line[0] if line else "", line[1:]
        here = cases.get(tuple(f[:2]))
        if kind == "bytes" and len(f) == 4 and not sizes:
            sizes = dict(zip(BYTES, map(int, f)))
        elif kind == "mesh" and len(f) == 5 and here and "volume" not in here:
            here.update(triangles=int(f[2]), vertices=int(f[3]), volume=int(f[4]) / 1e12)
        elif kind == "stack" and len(f) == 10 and here and int(f[2]) in SLICES and f[2] not in here["stacks"]:
            here["stacks"][f[2]] = {"volume": int(f[3]) / 1e12, **dict(zip(STACK[1:], map(int, f[4:])))}
        elif kind == "slice" and len(f) == 6 and (f[0], "small") in cases:
            kept = cases[f[0], "small"].setdefault("sections", [])
            if int(f[1]) != len(kept):
                raise BadOutput("bad slice: " + " ".join(f))
            kept.append([int(f[2]), int(f[3]), int(f[4]) / 1e12, int(f[5]) / 1e12])
        elif kind == "time" and len(f) == 5 and f[0] in STEPS and tuple(f[1:3]) in cases:
            times = cases[*f[1:3]]["ns"][f[0]]
            if int(f[3]) != len(times) or int(f[4]) <= 0:
                raise BadOutput("bad time: " + " ".join(f))
            times.append(int(f[4]))
        else:
            raise BadOutput("unexpected line: " + " ".join(line))
    if not sizes:
        raise BadOutput("the sizes are missing")
    for (case, size), c in cases.items():
        if "volume" not in c or len(c["stacks"]) != len(SLICES) or any(len(t) != rounds for t in c["ns"].values()):
            raise BadOutput("records are missing")
        if size == "small" and len(c.get("sections", ())) != SLICES[0]:
            raise BadOutput("sections are missing")
        if c["triangles"] != 20 * SIZES[size]:
            raise BadOutput(f"wrong mesh: {case} {size}")
        consistent(c)
        converges(c)
    spheres = [4 / 3 * math.pi - cases["sphere", size]["volume"] for size in SIZES]
    for coarse, fine in zip(spheres, spheres[1:]):
        if not (fine > 0 and 3.5 < coarse / fine < 4.5):
            raise BadOutput(f"the meshes do not approach a sphere: {spheres}")
    return sizes, list(cases.values())


def consistent(c):
    """What the drawing says about a mesh's volume and its number of loops and segments."""
    name, n = f"{c['case']} {c['size']}", SIZES[c["size"]]
    if c["case"] != "sphere" and abs(c["volume"] - part_volume(n)) > 1e-6:
        raise BadOutput(f"mass.measure gives another volume: {name}")
    for slices, s in c["stacks"].items():
        k = int(slices)
        if s["segments"] > k * s["most"] or s["outlines"] + s["holes"] > k * s["most_paths"]:
            raise BadOutput(f"the peaks are too low: {name}")
        # one wall outside and one inside, and two more in the upper half
        if c["case"] == "axial" and (s["outlines"], s["holes"], s["segments"]) != (3 * k // 2, 3 * k // 2, 6 * n * k):
            raise BadOutput(f"wrong loops: {name}")
    if "sections" in c:
        reach = 1.625 if c["case"] == "tilted" else 1
        total = sum(outer - inner for _, _, outer, inner in c["sections"]) * 2 * reach / SLICES[0]
        first = c["stacks"][str(SLICES[0])]
        if abs(total - first["volume"]) > 1e-9 or [sum(s[i] for s in c["sections"]) for i in (0, 1)] != [first["outlines"], first["holes"]]:
            raise BadOutput(f"the sections do not add up: {name}")


def error(c, slices):
    """Relative to the same mesh's volume by mass.measure."""
    return c["stacks"][str(slices)]["volume"] / c["volume"] - 1


def converges(c):
    """Four times the slices must divide the midpoint rule's error by about 16.

    Areas between corners of the part's profile are quadratic in height, so on
    the axis it is 16 exactly, but for rounding. At a slant, the area has a kink
    at every vertex and level edge, and the error can also pass through zero.
    So only an upper limit is set there.
    """
    errors = [error(c, n) for n in SLICES]
    falls = [abs(a) / max(abs(b), 1e-15) for a, b in zip(errors, errors[1:])]
    low, high = (14, 18) if c["case"] == "axial" else (10, math.inf)
    if abs(errors[0]) > 0.005 or not all(low < x < high for x in falls):
        raise BadOutput(f"slicing does not converge: {c['case']} {c['size']} {errors}")


def each_call(report, c, step):
    calls = report["calls"][c["size"]] * (report["quick"] if step in QUICK_STEPS else 1)
    return [ns / calls for ns in c["ns"][step]]


def quartiles(xs):
    return xs * 3 if len(xs) == 1 else statistics.quantiles(xs, n=4, method="inclusive")


def ratio(report, c, step, base):
    """Quartiles of one step's time over another's, round by round."""
    return quartiles([a / b for a, b in zip(each_call(report, c, step), each_call(report, c, base))])


def ratio_text(quarters):
    low, middle, high = quarters
    digits = 0 if middle >= 20 else 1
    return f"{middle:,.{digits}f}x ({low:,.{digits}f} to {high:,.{digits}f})"


def storage(report, c):
    """Bytes of the mesh, and of scratch for one section: for any plane, as timed, and at least."""
    b, t = report["bytes"], c["triangles"]
    most = max(s["most"] for s in c["stacks"].values())
    paths = max(s["most_paths"] for s in c["stacks"].values())
    joined = most * (b["segment"] + b["link"]) + paths * b["path"]
    return {"mesh": c["vertices"] * b["vertex"] + 3 * t * 4,
            "any": t * (2 * b["segment"] + b["path"] + b["link"]),
            "timed": t * b["segment"] + joined,
            "least": most * b["segment"] + joined}


def convergence_table(report):
    out = ["| Case | Triangles | Volume by `mass.measure` | " + " | ".join(f"{n} slices" for n in SLICES) + " |",
           "| --- | ---: | ---: |" + " ---: |" * len(SLICES)]
    for c in report["cases"]:
        out.append(f"| {CASES[c['case']]} | {c['triangles']:,} | {c['volume']:.6f} | " + " | ".join(f"{error(c, n):+.1e}" for n in SLICES) + " |")
    return out


def storage_table(report):
    out = ["| Case | Triangles | Largest section | Mesh | Enough for any plane | As timed | Least |",
           "| --- | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for c in report["cases"]:
        most = max(s["most"] for s in c["stacks"].values())
        out.append(f"| {CASES[c['case']]} | {c['triangles']:,} | {most:,} segments | "
                   + " | ".join(f"{n / 1024:,.1f} KiB" for n in storage(report, c).values()) + " |")
    return out


def tables(report):
    out = convergence_table(report) + [""] + storage_table(report)
    out += ["", f"| Case | Triangles | Segments | `cut` | `join` | Areas | `cut`, per triangle | `join`, per segment | `join` / `cut` |",
            "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for c in report["cases"]:
        cut, join, area = (statistics.median(each_call(report, c, step)) for step in ("cut", "join", "area"))
        segments = c["stacks"][str(SLICES[0])]["segments"]
        out.append(f"| {CASES[c['case']]} | {c['triangles']:,} | {segments:,} | {picking.time_text(cut)} | {picking.time_text(join)} | {picking.time_text(area)} | "
                   f"{cut / c['triangles'] / SLICES[0]:.1f} ns | {join / segments:.0f} ns | {ratio_text(ratio(report, c, 'join', 'cut'))} |")
    out += ["", "| Case | Triangles | `mass.measure` | " + " | ".join(f"{n} slices" for n in SLICES) + f" | {SLICES[0]} slices / `mass.measure` |",
            "| --- | ---: | ---: |" + " ---: |" * len(SLICES) + " ---: |"]
    for c in report["cases"]:
        times = [picking.time_text(statistics.median(each_call(report, c, step))) for step in STEPS[3:]]
        out.append(f"| {CASES[c['case']]} | {c['triangles']:,} | " + " | ".join(times) + f" | {ratio_text(ratio(report, c, STEPS[4], 'mass'))} |")
    return "\n".join(out) + "\n"


def compile_slicing(work, kern):
    if kern is None:
        kern = work / "kern"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    binary = work / "slicing"
    done = subprocess.run([kern, "build", "--opt=release", "-o", binary, HERE / "slicing.kern"],
                          cwd=ROOT, capture_output=True, text=True)
    if done.returncode or not binary.exists():
        raise SystemExit("The benchmark did not compile.\n" + done.stdout + done.stderr)
    return binary


def measure(binary, rounds, calls, quick):
    done = subprocess.run([binary, *map(str, (rounds, *(calls[size] for size in SIZES), quick, time.CLOCK_THREAD_CPUTIME_ID))],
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
    calls, quick = (dict.fromkeys(SIZES, 1), 1) if args.smoke else (CALLS, QUICK)
    with tempfile.TemporaryDirectory() as tmp:
        binary = compile_slicing(Path(tmp), args.kern and args.kern.resolve())
        before = os.getloadavg()[0]
        sizes, cases = measure(binary, rounds, calls, quick)
        report = {
            "revision": picking.output("git", "rev-parse", "HEAD"),
            "std_sha256": {name: picking.sha256(ROOT / f"std/{name}.kern") for name in STD},
            "slicing_sha256": picking.sha256(HERE / "slicing.kern"),
            "compiler": "given with --kern" if args.kern else "./cmd/kern",
            "clang": picking.output("clang", "--version").splitlines()[0],
            "host": platform.platform(), "processor": picking.processor(), "cores": os.cpu_count(),
            "load": [round(before, 1), round(os.getloadavg()[0], 1)],
            "clock": "CLOCK_THREAD_CPUTIME_ID", "rounds": rounds, "calls": calls, "quick": quick, "bytes": sizes, "cases": cases,
        }
    if args.output:
        picking.write(report, args.output)
    print("\n".join(convergence_table(report) + [""] + storage_table(report)) + "\n" if args.smoke else tables(report), end="")
    print(f"\nEvery answer passed. One-minute load {report['load'][0]} before and {report['load'][1]} after.")


if __name__ == "__main__":
    main()
