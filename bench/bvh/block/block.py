"""Time std/bvh against testing every triangle on City Block Study.

    python3 bench/bvh/block/block.py --smoke    answers only
    python3 bench/bvh/block/block.py            answers and times

README.md explains the measurement. The parts shared with the synthetic
benchmark come from ../run.py and ../picking.kern.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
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
sys.path.insert(0, str(HERE.parent))
import run as picking  # noqa: E402

ROOT = picking.ROOT
DEMO = ROOT / "examples/web-graphics/block-study"
MESHES = ("block", "tilted", "torus", "needles")
PATTERNS = ("picture", "pointer", "aimed")
CLASSES = 36
TIMED_PART = 4  # as in block.kern
BadOutput = picking.BadOutput


# ---- classes of triangles, as class_of in block.kern numbers them ----

def thin(k):
    return k // 9


def long(k):
    return k // 3 % 3


def loose(k):
    return k % 3


def needle_like(k):
    """10 or more times as long as high, and 1% of the mesh's diagonal."""
    return thin(k) >= 1 and long(k) >= 1


def askew(k):
    """needle_like, in a box of 10 or more times the least surface."""
    return needle_like(k) and loose(k) >= 1


def share(counts, chosen):
    total = sum(counts.values())
    return sum(n for k, n in counts.items() if chosen(int(k))) / total if total else 0


# ---- the program and its output ----

def records(text):
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise BadOutput("the run did not finish: " + text[-200:])
    return lines[:-1]


def parse(checked, timed, mesh, rays, rounds, builds):
    """Turn the output of both runs on a mesh into a record, and refuse
    anything odd."""
    case = {"mesh": mesh, "build_ns": [], "shapes": {}, "pairs": {p: [] for p in PATTERNS}}
    hits, searches, tested = {}, {p: [] for p in PATTERNS}, {p: {} for p in PATTERNS}
    try:
        for kind, *f in records(checked) + records(timed):
            if kind == "build" and int(f[0]) == len(case["build_ns"]):
                case["build_ns"].append(int(f[1]))
            elif kind == "mesh" and f[0] == mesh and "triangles" not in case:
                case.update(zip(("triangles", "positions", "tree_bytes", "nodes"), map(int, f[1:]), strict=True))
            elif kind == "work" and "expected" not in case:
                case["expected"] = [int(x) / 1000 for x in f]
            elif kind == "flat" and "flat" not in case:
                case["flat"] = int(f[0])
            elif kind == "shape" and f[0] not in case["shapes"] and 0 <= int(f[0]) < CLASSES:
                case["shapes"][f[0]] = int(f[1])
            elif kind == "rays" and int(f[1]) == rays and f[0] not in hits:
                hits[f[0]] = int(f[2])
            elif kind == "search":
                boxes, tests, hit = map(int, f[1:])
                searches[f[0]].append((boxes, tests, hit))
            elif kind == "tested" and f[1] not in tested[f[0]]:
                tested[f[0]][f[1]] = int(f[2])
            elif kind == "timed" and "timed" not in case and int(f[0]) == rays // TIMED_PART:
                case["timed"] = int(f[0])
            elif kind == "pair" and int(f[1]) == len(case["pairs"][f[0]]):
                first, times = f[2], [int(x) for x in f[3:]]
                if first not in ("scan", "tree") or len(times) != 3 or min(times) <= 0:
                    raise BadOutput("bad pair: " + " ".join(f))
                case["pairs"][f[0]].append([first, *times])
            else:
                raise BadOutput("unexpected line: " + " ".join([kind, *f]))
    except (KeyError, IndexError, ValueError) as e:
        raise BadOutput(f"unreadable line: {kind} {' '.join(f)}") from e
    if (any(k not in case for k in ("triangles", "expected", "flat", "timed")) or len(case["build_ns"]) != builds
            or set(hits) != set(PATTERNS) or any(len(p) != rounds for p in case["pairs"].values())
            or any(len(s) != rays for s in searches.values())):
        raise BadOutput("records are missing")
    if sum(case["shapes"].values()) + case["flat"] != case["triangles"]:
        raise BadOutput("the classes do not add up to the mesh")
    case["work"] = {}
    for p in PATTERNS:
        boxes, tests, hit = zip(*searches[p])
        if sum(hit) != hits[p] or sum(tested[p].values()) != sum(tests):
            raise BadOutput("the counts do not add up: " + p)
        case["work"][p] = {"rays": rays, "hits": hits[p], "boxes": spread(boxes), "tests": spread(tests), "tested": tested[p]}
    return case


def spread(values):
    """The mean, the value that 95% do not exceed, and the largest."""
    ordered = sorted(values)
    return [round(statistics.mean(values), 3), ordered[-(-95 * len(ordered) // 100) - 1], ordered[-1]]


def call(args, cwd=ROOT):
    done = subprocess.run([str(a) for a in args], cwd=cwd, capture_output=True, text=True, timeout=1800)
    if done.returncode:
        raise SystemExit(f"{args[0]}: exit {done.returncode}\n" + done.stdout[-2000:] + done.stderr[-2000:])
    return done.stdout


def joined_source():
    """picking.kern with its main out of the way, to go beside block.kern."""
    source, main = (HERE.parent / "picking.kern").read_text(), "\nfunc main() -> i32 {"
    if source.count(main) != 1:
        raise SystemExit("picking.kern has no main to rename")
    return source.replace(main, "\nfunc picking_main() -> i32 {")


def prepare(work, kern):
    """Build the demo and the benchmark. Returns the program, the city's
    file and what extract.mjs says of it."""
    if kern is None:
        kern = work / "kern"
        call(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"])
    source = work / "source"
    source.mkdir()
    (source / "picking.kern").write_text(joined_source())
    (source / "block.kern").write_text((HERE / "block.kern").read_text())
    binary, wasm, city = work / "block", work / "scene.wasm", work / "city.bin"
    with ThreadPoolExecutor() as pool:
        native = pool.submit(call, [kern, "build", "--opt=release", "-o", binary, "block.kern", "picking.kern"], source)
        call([kern, "build", "--target=wasm32", "--opt=release", "-o", wasm], DEMO)
        about = json.loads(call(["node", HERE / "extract.mjs", wasm, city]))
        native.result()
    return binary, city, about


def measure(binary, city, about, rounds, builds, together):
    """Check every answer, on all meshes at once, and only then time them:
    one by one unless the times do not matter."""
    def program(mesh, *numbers):
        return call([binary, city, mesh, *numbers, time.CLOCK_THREAD_CPUTIME_ID])

    def one(mesh, checked):
        print("timing " + mesh, file=sys.stderr, flush=True)
        load = os.getloadavg()[0]
        case = parse(checked, program(mesh, rounds, builds), mesh, about["rays"], rounds, builds)
        if mesh in ("block", "tilted") and case["triangles"] != about["triangles"]:
            raise BadOutput("triangles were lost on the way")
        return {**case, "load": round(load, 1)}

    print("checking the answers", file=sys.stderr, flush=True)
    with ThreadPoolExecutor(len(MESHES)) as pool:
        checked = list(pool.map(lambda mesh: program(mesh, 0, 1), MESHES))
    with ThreadPoolExecutor(len(MESHES) if together else 1) as pool:
        return list(pool.map(one, MESHES, checked))


# ---- tables ----

def percent(x):
    return "0" if x == 0 else f"{100 * x:.2g}%" if x < 0.1 else f"{100 * x:.0f}%"


def row(*cells):
    return "| " + " | ".join(str(c) for c in cells) + " |"


def heading(left, *right):
    """left columns of text, and the rest of numbers."""
    return [row(*left, *right), row(*["---"] * len(left), *["---:"] * len(right))]


def tables(report):
    cases = report["cases"]
    out = heading(["Mesh"], "Triangles", "10:1", "100:1", "1000:1", "Long, thin", "Long, thin, askew", "Build")
    for c in cases:
        s = c["shapes"]
        out.append(row(c["mesh"], f"{c['triangles']:,}", *(percent(share(s, lambda k, n=n: thin(k) >= n)) for n in (1, 2, 3)),
                       percent(share(s, needle_like)), percent(share(s, askew)),
                       picking.time_text(statistics.median(c["build_ns"]))))
    out += ["", *heading(["Mesh", "Rays"], "Hit", "Boxes", "Tests", "95%", "most", "Long, thin", "Long, thin, askew")]
    for c in cases:
        for p in PATTERNS:
            w = c["work"][p]
            out.append(row(c["mesh"], p, f"{w['hits'] / w['rays']:.0%}", picking.count_text(w["boxes"][0]),
                           picking.count_text(w["tests"][0]), f"{w['tests'][1]:,}", f"{w['tests'][2]:,}",
                           percent(share(w["tested"], needle_like)), percent(share(w["tested"], askew))))
    out += ["", *heading(["Mesh", "Rays"], "Scan", "Tree", "Tree, repeated", "Scan / tree", "range")]
    for c in cases:
        for p in PATTERNS:
            s = picking.summary({"pairs": c["pairs"], "rays": c["timed"], "hits": {p: 0}}, p)
            out.append(row(c["mesh"], p, *(picking.time_text(s[k]) for k in ("scan", "tree", "again")),
                           picking.count_text(s["ratio"]) + "x",
                           f"{picking.count_text(s['low'])} to {picking.count_text(s['high'])}"))
    return "\n".join(out) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="check every answer, all meshes at once; the times mean little")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--rounds", type=int, help="timed pairs for each row (default 6, smoke 1)")
    parser.add_argument("--builds", type=int, help="timed builds of each mesh (default 3, smoke 1)")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the samples here as JSON")
    args = parser.parse_args()
    if args.show:
        print(tables(json.loads(args.show.read_text())), end="")
        return
    rounds = args.rounds if args.rounds is not None else 1 if args.smoke else 6
    builds = args.builds if args.builds is not None else 1 if args.smoke else 3
    if rounds < 1 or builds < 1:
        parser.error("--rounds and --builds must be positive")
    with tempfile.TemporaryDirectory() as tmp:
        binary, city, about = prepare(Path(tmp), args.kern and args.kern.resolve())
        report = {
            "revision": picking.output("git", "rev-parse", "HEAD"),
            "sources_sha256": {str(p.relative_to(ROOT)): picking.sha256(p) for p in (
                ROOT / "std/bvh.kern", HERE.parent / "picking.kern", HERE / "block.kern", HERE / "extract.mjs")},
            "compiler": "given with --kern" if args.kern else "./cmd/kern",
            "clang": picking.output("clang", "--version").splitlines()[0],
            "node": picking.output("node", "--version"),
            "host": platform.platform(), "processor": picking.processor(),
            "clock": "CLOCK_THREAD_CPUTIME_ID", "rounds": rounds, "builds": builds, "repeats": picking.REPEATS,
            "city": about,
            "cases": measure(binary, city, about, rounds, builds, args.smoke),
        }
    if args.output:
        picking.write(report, args.output)
    print(tables(report), end="")
    loads = [case["load"] for case in report["cases"]]
    print(f"\nEvery answer agreed. One-minute load {min(loads)} to {max(loads)}.")


if __name__ == "__main__":
    main()
