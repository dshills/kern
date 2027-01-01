"""Time std/bvh against testing every triangle, on the same rays and meshes.

    python3 bench/bvh/run.py --smoke      correctness in seconds
    python3 bench/bvh/run.py              2,000 and 50,000 triangles
    python3 bench/bvh/run.py --million    and 1,000,000

README.md explains the measurement.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import statistics
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
HERE = Path(__file__).resolve().parent
SHAPES = ("torus", "terrain", "stadium", "soup", "needles")
PATTERNS = ("coherent", "scattered", "miss", "outside")
REPEATS = 8  # passes in REPEAT_NS, as in picking.kern
# triangles: rays in a pattern, fewer as each scan gets dearer
SMOKE = {500: 256}
USUAL = {2_000: 1024, 50_000: 256}
MILLION = {1_000_000: 64}


class BadOutput(Exception):
    """The program's output is not a complete, consistent run."""


def parse(text, shape, rays, rounds, builds):
    """Turn one run's output into a record, and refuse anything odd."""
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise BadOutput("the run did not finish: " + text[-200:])
    case = {"shape": shape, "rays": rays, "build_ns": [], "hits": {},
            "pairs": {p: [] for p in PATTERNS}}
    for kind, *f in lines[:-1]:
        if kind == "build" and int(f[0]) == len(case["build_ns"]):
            case["build_ns"].append(int(f[1]))
        elif kind == "mesh" and f[0] == shape and "triangles" not in case:
            case.update(triangles=int(f[1]), positions=int(f[2]), tree_bytes=int(f[3]))
        elif kind == "rays" and int(f[1]) == rays and f[0] not in case["hits"]:
            case["hits"][f[0]] = int(f[2])
        elif kind == "pair" and int(f[1]) == len(case["pairs"][f[0]]):
            first, times = f[2], [int(x) for x in f[3:]]
            if first not in ("scan", "tree") or len(times) != 3 or min(times) <= 0:
                raise BadOutput("bad pair: " + " ".join(f))
            case["pairs"][f[0]].append([first, *times])
        else:
            raise BadOutput("unexpected line: " + " ".join([kind, *f]))
    if ("triangles" not in case or len(case["build_ns"]) != builds or set(case["hits"]) != set(PATTERNS)
            or any(len(p) != rounds for p in case["pairs"].values())):
        raise BadOutput("records are missing")
    return case


def summary(case, pattern):
    """Medians per ray, and the spread of the ratios taken pair by pair."""
    pairs, rays = case["pairs"][pattern], case["rays"]
    ratios = [scan / tree for _, scan, tree, _ in pairs]
    scan, tree, again = (statistics.median(p[i] for p in pairs) / rays for i in (1, 2, 3))
    return {"hits": case["hits"][pattern] / rays, "scan": scan, "tree": tree, "again": again / REPEATS,
            "ratio": statistics.median(ratios), "low": min(ratios), "high": max(ratios)}


def time_text(ns):
    for unit, size in (("s", 1e9), ("ms", 1e6), ("µs", 1e3)):
        if ns >= size:
            return f"{ns / size:.3g} {unit}"
    return f"{ns:.3g} ns"


def count_text(x):
    return f"{float(f'{x:.2g}'):,.0f}" if x >= 10 else f"{x:.1f}"


def tables(report):
    out = ["| Mesh | Triangles | Build, median | fastest | Picks to repay it |",
           "| --- | ---: | ---: | ---: | ---: |"]
    for case in report["cases"]:
        build = statistics.median(case["build_ns"])
        s = summary(case, "scattered")
        saved = s["scan"] - s["tree"]
        repaid = count_text(max(1, build / saved)) if saved > 0 else "never"
        out.append(f"| {case['shape']} | {case['triangles']:,} | {time_text(build)} | "
                   f"{time_text(min(case['build_ns']))} | {repaid} |")
    out += ["", "| Mesh | Triangles | Rays | Hit | Scan | Tree | Tree, repeated | Scan / tree | range |",
            "| --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |"]
    for case in report["cases"]:
        for pattern in PATTERNS:
            s = summary(case, pattern)
            out.append(f"| {case['shape']} | {case['triangles']:,} | {pattern} | {s['hits']:.0%} | "
                       f"{time_text(s['scan'])} | {time_text(s['tree'])} | {time_text(s['again'])} | "
                       f"{count_text(s['ratio'])}x | {count_text(s['low'])} to {count_text(s['high'])} |")
    return "\n".join(out) + "\n"


def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()


def processor():
    if sys.platform == "darwin":
        return output("sysctl", "-n", "machdep.cpu.brand_string")
    try:
        for line in Path("/proc/cpuinfo").read_text().splitlines():
            if line.startswith("model name"):
                return line.split(":", 1)[1].strip()
    except OSError:
        pass
    return platform.machine()


def sha256(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def compile_picking(work, kern):
    if kern is None:
        kern = work / "kern"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    binary = work / "picking"
    done = subprocess.run([kern, "build", "--opt=release", "-o", binary, HERE / "picking.kern"],
                          cwd=ROOT, capture_output=True, text=True)
    if done.returncode or not binary.exists():
        raise SystemExit("The benchmark did not compile.\n" + done.stdout + done.stderr)
    return binary


def measure(binary, sizes, rounds, builds):
    cases = []
    for triangles, rays in sizes.items():
        for shape in SHAPES:
            print(f"{shape}, {triangles:,} triangles", file=sys.stderr, flush=True)
            args = [binary, shape, *map(str, (triangles, rays, rounds, builds, time.CLOCK_THREAD_CPUTIME_ID))]
            load = os.getloadavg()[0]
            done = subprocess.run(args, capture_output=True, text=True, timeout=3600)
            if done.returncode:
                raise SystemExit(f"{shape}, {triangles:,} triangles: exit {done.returncode}\n"
                                 + done.stdout[-500:] + done.stderr[-2000:])
            case = parse(done.stdout, shape, rays, rounds, builds)
            case["load"] = round(load, 1)
            cases.append(case)
    return cases


def write(report, path):
    """JSON with one mesh a line, so the file stays short and can be diffed."""
    head = {k: v for k, v in report.items() if k != "cases"}
    text = json.dumps(head, indent=1)[:-2] + ',\n "cases": [\n'
    text += ",\n".join("  " + json.dumps(case) for case in report["cases"]) + "\n ]\n}\n"
    assert json.loads(text) == report
    path.write_text(text)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="500 triangles, two rounds: checks answers, not speed")
    mode.add_argument("--million", action="store_true", help="add the meshes of 1,000,000 triangles")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--rounds", type=int, help="pairs for each row (default 6, smoke 2)")
    parser.add_argument("--builds", type=int, help="timed builds of each mesh (default 3, smoke 2)")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the samples here as JSON")
    args = parser.parse_args()
    if args.show:
        print(tables(json.loads(args.show.read_text())), end="")
        return
    rounds = args.rounds if args.rounds is not None else 2 if args.smoke else 6
    builds = args.builds if args.builds is not None else 2 if args.smoke else 3
    if rounds < 1 or builds < 1:
        parser.error("--rounds and --builds must be positive")
    sizes = SMOKE if args.smoke else {**USUAL, **MILLION} if args.million else USUAL
    with tempfile.TemporaryDirectory() as tmp:
        binary = compile_picking(Path(tmp), args.kern and args.kern.resolve())
        report = {
            "revision": output("git", "rev-parse", "HEAD"),
            "std_bvh_sha256": sha256(ROOT / "std/bvh.kern"),
            "picking_sha256": sha256(HERE / "picking.kern"),
            "compiler": "given with --kern" if args.kern else "./cmd/kern",
            "clang": output("clang", "--version").splitlines()[0],
            "host": platform.platform(), "processor": processor(),
            "clock": "CLOCK_THREAD_CPUTIME_ID", "rounds": rounds, "builds": builds, "repeats": REPEATS,
            "cases": measure(binary, sizes, rounds, builds),
        }
    if args.output:
        write(report, args.output)
    print(tables(report), end="")
    loads = [case["load"] for case in report["cases"]]
    print(f"\nEvery answer agreed. One-minute load {min(loads)} to {max(loads)}.")


if __name__ == "__main__":
    main()
