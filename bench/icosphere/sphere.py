"""Time icosphere.build at each level, and measure its storage and its error.

    python3 bench/icosphere/sphere.py --smoke    correctness in seconds
    python3 bench/icosphere/sphere.py            correctness and times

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
CALLS = [65536, 4096, 512, 128, 32, 8, 2, 1, 1]  # for levels 0 to 8, a few ms each
SMOKE = [1] * 7
ROUNDS = 54  # every level takes each of the 9 places six times
TOLERANCES = (0.25, 0.5, 1)  # pixels
VERTEX, INDEX, SIDE = 24, 4, 12  # bytes
MESH = ("vertices", "triangles", "output_bytes", "scratch_bytes")
ACCURACY = ("depth", "stray", "area", "volume", "longest", "shortest")
AREA, VOLUME = 4 * math.pi, 4 / 3 * math.pi


class BadOutput(Exception):
    """The program's output is not a complete, consistent run."""


def size(level):
    """Vertices and triangles, from Euler's formula and four triangles for each."""
    triangles = 20 * 4 ** level
    return triangles // 2 + 2, triangles


def parse(text, rounds, levels):
    """Turn a run's output into a record per level, and refuse anything odd."""
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise BadOutput("the run did not finish: " + text[-200:])
    cases = [{"level": level, "ns": []} for level in range(levels)]
    for line in lines[:-1]:
        kind, f = line[0] if line else "", line[1:]
        if not f or not all(x.isdecimal() for x in f) or int(f[0]) >= levels:
            raise BadOutput("unexpected line: " + " ".join(line))
        case, f = cases[int(f[0])], [int(x) for x in f[1:]]
        if kind == "mesh" and len(f) == len(MESH) and "vertices" not in case:
            case.update(zip(MESH, f))
        elif kind == "accuracy" and len(f) == len(ACCURACY) and "depth" not in case:
            case.update(zip(ACCURACY, (x / 1e12 for x in f)))
        elif kind == "time" and len(f) == 2 and f[0] == len(case["ns"]) and f[1] > 0:
            case["ns"].append(f[1])
        else:
            raise BadOutput("unexpected line: " + " ".join(line))
    for case in cases:
        level = case["level"]
        if "vertices" not in case or "depth" not in case or len(case["ns"]) != rounds:
            raise BadOutput("records are missing")
        vertices, triangles = size(level)
        below = size(level - 1) if level else (0, 0)
        if (case["vertices"], case["triangles"]) != (vertices, triangles):
            raise BadOutput(f"wrong size: level {level}")
        if (case["output_bytes"] != VERTEX * vertices + 3 * INDEX * triangles
                or case["scratch_bytes"] != VERTEX * below[0] + 3 * (INDEX + SIDE) * below[1]):
            raise BadOutput(f"wrong storage: level {level}")
    converges(cases)
    return cases


def converges(cases):
    """Each level halves the edges, so from level 1 on errors must fall about fourfold."""
    def falls(name, values, low, high):
        for level, (coarse, fine) in enumerate(zip(values, values[1:]), 1):
            if not (fine > 0 and low < coarse / fine < high):
                raise BadOutput(f"{name} does not converge after level {level}: {values}")

    rest = cases[1:]
    falls("the depth", [c["depth"] for c in rest], 3.7, 4.1)
    falls("the area", [AREA - c["area"] for c in rest], 3.7, 4.1)
    falls("the volume", [VOLUME - c["volume"] for c in rest], 3.7, 4.1)
    falls("the longest edge", [c["longest"] for c in rest], 1.9, 2.1)


def each_call(report, level):
    return [ns / report["calls"][level] for ns in report["cases"][level]["ns"]]


def growth(report, level):
    """Quartiles of a level's time over that of the one before, round by round."""
    ratios = [b / a for a, b in zip(each_call(report, level - 1), each_call(report, level))]
    return ratios * 3 if len(ratios) == 1 else statistics.quantiles(ratios, n=4, method="inclusive")


def bytes_text(n):
    for unit, scale in (("MiB", 1 << 20), ("KiB", 1 << 10)):
        if n >= scale:
            return f"{n / scale:.3g} {unit}"
    return f"{n} B"


def part_text(x):
    return f"{x * 100:.3g}%" if x >= 1e-5 else f"{x * 100:.5f}%"


def size_table(report):
    out = ["| Level | Vertices | Triangles | Output | Scratch | Both |",
           "| ---: | ---: | ---: | ---: | ---: | ---: |"]
    for c in report["cases"]:
        out.append(f"| {c['level']} | {c['vertices']:,} | {c['triangles']:,} | {bytes_text(c['output_bytes'])} | "
                   f"{bytes_text(c['scratch_bytes'])} | {bytes_text(c['output_bytes'] + c['scratch_bytes'])} |")
    return out


def error_table(report):
    out = ["| Level | Farthest inside | × 4^level | Area missing | Volume missing | Longest edge | Shortest edge |",
           "| ---: | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for c in report["cases"]:
        out.append(f"| {c['level']} | {part_text(c['depth'])} | {c['depth'] * 4 ** c['level']:.3f} | {part_text(1 - c['area'] / AREA)} | "
                   f"{part_text(1 - c['volume'] / VOLUME)} | {c['longest']:.3g} | {c['shortest']:.3g} |")
    return out


def largest(case, tolerance):
    """The largest image radius, in pixels, at which a distant mesh is within tolerance."""
    return tolerance / case["depth"]


def radius_text(x):
    """Rounded down, because a larger image would miss the tolerance."""
    step = 10 ** (math.floor(math.log10(x)) - 2)
    return f"{math.floor(x / step) * step:,.{0 if x >= 100 else 1}f}"


def pixel_table(report):
    out = ["| Level | Triangles | " + " | ".join(f"{t} px" for t in TOLERANCES) + " | Longest edge at 0.5 px |",
           "| ---: | ---: | " + "---: | " * (len(TOLERANCES) + 1)]
    out[1] = out[1].strip()
    for c in report["cases"]:
        radii = " | ".join(radius_text(largest(c, t)) for t in TOLERANCES)
        out.append(f"| {c['level']} | {c['triangles']:,} | {radii} | {largest(c, 0.5) * c['longest']:.0f} px |")
    return out


def time_table(report):
    out = ["| Level | Triangles | Median | Fastest | Per triangle | Over the level before |",
           "| ---: | ---: | ---: | ---: | ---: | ---: |"]
    for c in report["cases"]:
        each = each_call(report, c["level"])
        middle = statistics.median(each)
        ratio = "–"
        if c["level"]:
            low, mid, high = growth(report, c["level"])
            ratio = f"{mid:.2f}x ({low:.2f} to {high:.2f})"
        out.append(f"| {c['level']} | {c['triangles']:,} | {picking.time_text(middle)} | {picking.time_text(min(each))} | "
                   f"{middle / c['triangles']:.1f} ns | {ratio} |")
    return out


def tables(report, times=True):
    parts = [size_table, error_table, pixel_table] + [time_table] * times
    return "\n\n".join("\n".join(part(report)) for part in parts) + "\n"


def compile_sphere(work, kern):
    if kern is None:
        if not (ROOT / "std/icosphere.kern").exists():
            raise SystemExit("This checkout has no std/icosphere.kern, which the benchmark measures.")
        kern = work / "kern"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    binary = work / "sphere"
    done = subprocess.run([kern, "build", "--opt=release", "-o", binary, HERE / "sphere.kern"],
                          cwd=ROOT, capture_output=True, text=True)
    if done.returncode or not binary.exists():
        raise SystemExit("The benchmark did not compile.\n" + done.stdout + done.stderr)
    return binary


def measure(binary, rounds, calls):
    done = subprocess.run([binary, *map(str, (rounds, time.CLOCK_THREAD_CPUTIME_ID, *calls))],
                          capture_output=True, text=True, timeout=3600)
    if done.returncode:
        raise SystemExit(f"exit {done.returncode}\n" + done.stdout[-500:] + done.stderr[-2000:])
    return parse(done.stdout, rounds, len(calls))


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="one call of levels 0 to 6: checks answers, not speed")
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
    calls = SMOKE if args.smoke else CALLS
    with tempfile.TemporaryDirectory() as tmp:
        binary = compile_sphere(Path(tmp), args.kern and args.kern.resolve())
        before = os.getloadavg()[0]
        cases = measure(binary, rounds, calls)
        report = {
            "revision": picking.output("git", "rev-parse", "HEAD"),
            "std_sha256": {name: picking.sha256(ROOT / f"std/{name}.kern") for name in ("icosphere", "refine", "sort", "scene", "mass")},
            "sphere_sha256": picking.sha256(HERE / "sphere.kern"),
            "compiler": "given with --kern" if args.kern else "./cmd/kern",
            "clang": picking.output("clang", "--version").splitlines()[0],
            "host": platform.platform(), "processor": picking.processor(), "cores": os.cpu_count(),
            "load": [round(before, 1), round(os.getloadavg()[0], 1)],
            "clock": "CLOCK_THREAD_CPUTIME_ID", "rounds": rounds, "calls": calls, "cases": cases,
        }
    if args.output:
        picking.write(report, args.output)
    print(tables(report, times=not args.smoke), end="")
    print(f"\nEvery answer passed. One-minute load {report['load'][0]} before and {report['load'][1]} after.")


if __name__ == "__main__":
    main()
