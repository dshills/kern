"""Count the work behind run.py's times: boxes and triangles tested per ray.

    python3 bench/bvh/traversal.py --smoke          checks in seconds
    python3 bench/bvh/traversal.py                  2,000 and 50,000 triangles
    python3 bench/bvh/traversal.py --million        and 1,000,000
    python3 bench/bvh/traversal.py --pieces 1 4     and the same with triangles cut in up to 4

Nothing here is timed, so a busy host changes nothing. README.md explains the
counts.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import subprocess
import sys
import tempfile

import run

HERE = run.HERE
TREE = ("triangles", "entries", "nodes", "leaves", "held")
COUNTS = ("rays", "hits", "boxes", "inner", "leaves", "tests", "met", "better", "deepest", "worst",
          "needed_nodes", "needed_tests", "pierced")
WORKERS = 4  # a million triangles in pieces take gigabytes, so not one for each core
MAIN = "func main() -> i32 {"


def parse(text, shape, rays, pieces):
    """Turn one run's output into a record, and refuse anything odd."""
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise run.BadOutput("the run did not finish: " + text[-200:])
    case = {"shape": shape, "pieces": pieces, "counts": {}}
    for kind, *f in lines[:-1]:
        if kind == "tree" and len(f) == len(TREE) and "tree" not in case:
            case["tree"] = dict(zip(TREE, map(int, f)))
        elif kind == "count" and len(f) == len(COUNTS) + 1 and f[0] not in case["counts"]:
            case["counts"][f[0]] = dict(zip(COUNTS, map(int, f[1:])))
        else:
            raise run.BadOutput("unexpected line: " + " ".join([kind, *f]))
    if "tree" not in case or set(case["counts"]) != set(run.PATTERNS):
        raise run.BadOutput("records are missing")
    for c in case["counts"].values():
        if (c["rays"] != rays or c["boxes"] != rays + 2 * c["inner"] or c["tests"] < c["needed_tests"]
                or c["inner"] + c["leaves"] < c["needed_nodes"] or c["met"] > c["tests"]):
            raise run.BadOutput(f"impossible counts: {c}")
    return case


def tables(report, times=None):
    """The counts per ray. With run.py's report of the same rays, its times too."""
    timed = {}
    if times:
        if any(times[k] != report[k] for k in ("std_bvh_sha256", "picking_sha256")):
            raise run.BadOutput("the times are of other code")
        timed = {(c["shape"], c["triangles"]): c for c in times["cases"]}
    head = ["Mesh", "Triangles", "Pieces", "Rays", "Hit", "Boxes tested", "Triangles tested", "most",
            "Needed", "Own box entered"] + (["Time, repeated", "per box"] if times else [])
    out = ["| " + " | ".join(head) + " |", "| --- | ---: | ---: | --- |" + " ---: |" * (len(head) - 4)]
    for case in report["cases"]:
        for pattern in run.PATTERNS:
            c = case["counts"][pattern]
            per = lambda key: f"{c[key] / c['rays']:,.1f}"
            row = [case["shape"], f"{case['tree']['triangles']:,}", str(case["pieces"]), pattern,
                   f"{c['hits'] / c['rays']:.0%}", per("boxes"), per("tests"), f"{c['worst']:,}",
                   per("needed_tests"), per("pierced")]
            if times:
                # only the tree that run.py times, asked the same rays
                other = timed.get((case["shape"], case["tree"]["triangles"]))
                if case["pieces"] == 1 and other and other["rays"] == c["rays"]:
                    if other["hits"][pattern] != c["hits"]:
                        raise run.BadOutput("the times are of other rays")
                    ns = run.summary(other, pattern)["again"]
                    row += [run.time_text(ns), run.time_text(ns * c["rays"] / c["boxes"])]
                else:
                    row += ["", ""]
            out.append("| " + " | ".join(row) + " |")
    return "\n".join(out) + "\n"


# the one condition of the library's loop that walk leaves out, as EitherSide always takes a hit
FACING = " && S.takes(hit.front)"
EITHER = "impl Sides for EitherSide { func takes(front: bool) -> bool { return true } }"
NEAREST = "    return search[EitherSide](nodes, triangles, ray, limits)\n"


def loop(text, name):
    """The lines of a function's search, without counting, comments or module names."""
    body = text[text.index(f"\nfunc {name}"):]
    body = body[body.index("    while true {\n"):body.index("\n}\n")]
    lines = [line for line in body.splitlines() if "counts." not in line and not line.lstrip().startswith("//")]
    # forward() starts at 0
    return "\n".join(lines).replace("bvh.", "").replace("meets(start,", "meets(0.0f64,").replace("t >= start ", "t >= 0.0f64 ")


def check_walk(counting, library):
    """walk must be the search that nearest_in does, or it counts something else."""
    nearest = library[library.index("\nfunc nearest_in("):]
    nearest = nearest[nearest.index("{\n") + 2:nearest.index("\n}\n") + 1]
    search = loop(library, "search[S: Sides](")
    if (nearest != NEAREST or library.count(EITHER) != 1 or search.count(FACING) != 1
            or loop(counting, "walk(") != search.replace(FACING, "")):
        raise SystemExit("walk in traversal.kern is no longer bvh.nearest_in with counts. Bring it up to date.")


def compile_traversal(work, kern):
    check_walk((HERE / "traversal.kern").read_text(), (run.ROOT / "std/bvh.kern").read_text())
    if kern is None:
        kern = work / "kern"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"], cwd=run.ROOT, check=True)
    # picking.kern's meshes and rays, exactly, without its main
    picking = (HERE / "picking.kern").read_text()
    if picking.count(MAIN) != 1:
        raise SystemExit("picking.kern has no main that can be replaced")
    (work / "picking.kern").write_text(picking.replace(MAIN, "func picking_main() -> i32 {"))
    (work / "traversal.kern").write_bytes((HERE / "traversal.kern").read_bytes())
    binary = work / "traversal"
    done = subprocess.run([kern, "build", "--opt=release", "-o", binary, work / "traversal.kern", work / "picking.kern"],
                          cwd=run.ROOT, capture_output=True, text=True)
    if done.returncode or not binary.exists():
        raise SystemExit("The diagnostics did not compile.\n" + done.stdout + done.stderr)
    return binary


def count(binary, sizes, pieces):
    def one(job):
        triangles, rays, shape, p = job
        done = subprocess.run([binary, shape, *map(str, (triangles, rays, p))],
                              capture_output=True, text=True, timeout=3600)
        if done.returncode:
            raise SystemExit(f"{shape}, {triangles:,} triangles, {p} pieces: exit {done.returncode}\n"
                             + done.stdout[-500:] + done.stderr[-2000:])
        print(f"{shape}, {triangles:,} triangles, {p} pieces", file=sys.stderr, flush=True)
        return parse(done.stdout, shape, rays, p)

    jobs = [(t, r, s, p) for t, r in sizes.items() for s in run.SHAPES for p in pieces]
    with ThreadPoolExecutor(WORKERS) as pool:
        return list(pool.map(one, jobs))


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="500 triangles, whole and in pieces")
    mode.add_argument("--million", action="store_true", help="add the meshes of 1,000,000 triangles")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the table of an earlier report and exit")
    parser.add_argument("--pieces", type=int, nargs="+", choices=(1, 2, 4, 8, 16, 32, 64), metavar="N",
                        help="most pieces to cut a triangle into: 1, the default, is the tree of std/bvh")
    parser.add_argument("--times", type=Path, metavar="JSON", help="a report of run.py, to set its times beside the counts")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the counts here as JSON")
    args = parser.parse_args()
    times = json.loads(args.times.read_text()) if args.times else None
    if args.show:
        print(tables(json.loads(args.show.read_text()), times), end="")
        return
    pieces = args.pieces or ([1, 4] if args.smoke else [1])
    sizes = run.SMOKE if args.smoke else {**run.USUAL, **run.MILLION} if args.million else run.USUAL
    with tempfile.TemporaryDirectory() as tmp:
        binary = compile_traversal(Path(tmp), args.kern and args.kern.resolve())
        report = {
            "std_bvh_sha256": run.sha256(run.ROOT / "std/bvh.kern"),
            "picking_sha256": run.sha256(HERE / "picking.kern"),
            "traversal_sha256": run.sha256(HERE / "traversal.kern"),
            "cases": count(binary, sizes, pieces),
        }
    if args.output:
        run.write(report, args.output)
    print(tables(report, times), end="")
    print("\nEvery answer agreed, and every count was possible.")


if __name__ == "__main__":
    main()
