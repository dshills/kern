"""Bake ambient occlusion into the Porcelain gallery, and measure its worth.

    python3 bench/occlusion/baking.py --smoke       every check, thinly
    python3 bench/occlusion/baking.py               every study
    python3 bench/occlusion/baking.py --captures    and the pictures
    python3 bench/occlusion/baking.py --captures --renderer
                                                    held to the real renderer

README.md explains the measurement.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import platform
import subprocess
import sys
import tempfile
import time
import zlib

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "bvh"))
import run as picking  # noqa: E402

ROOT = picking.ROOT
CLASSES = ("skin", "hollow", "lip", "plinth")
DISTANCES = (0.5, 1.0, 2.0, 4.0)
BAKES = {"near": 0.5, "far": 2.0}
VIEWS = ("rest", "glide", "close")
MODES = {
    "gallery": "gallery: tilted normals", "plain": "true normals, no occlusion",
    "ambient-near": "bake to 0.5, on ambient light", "fill-near": "and on the lamps without shadows",
    "ambient-far": "bake to 2, on ambient light", "fill-far": "and on the lamps without shadows",
    "lamps-far": "bake to 2, every lamp casts", "pixel-far": "occlusion to 2 at each pixel, every lamp casts",
    "reference": "open sky at each pixel, every lamp casts",
}
SPREAD = ("count", "mean", "p95", "p99", "max")
LIMIT = 16 * 1024 * 1024  # bytes of a frame, scene_output_bytes

# name: the fields of its records. A field that ends in "=" is a fraction,
# which the program prints in millionths. "*" stands for a Spread.
RECORDS = {
    "exhibit": "exhibit vertices triangles tree_bytes build_ns",
    "truth": "class$ ours= other= error=",
    "tilt": "class$ over_90 *",
    "bias": "class$ bias= count own= near= mean= moved=",
    "contact": "exhibit raised over_hole under *",
    "samples": "samples point_ns *",
    "distance": "distance= class$ count point_ns baked= gallery= apart= correlation=",
    "spin": "exhibit what$ *",
    "spacing": "frames nearest spacing= girth= plinth=",
    "profile": "distance= exhibit edge= *",
    "moving": "what$ distance= frame *",
    "floor": "distance= count baked= gallery= apart= correlation=",
    "floor-time": "vertices ns",
    "whole": "distance= samples vertices mean= rounding=",
    "error": "view$ against$ mode$ class$ pixels rms= mean=",
}


class BadOutput(Exception):
    """The program's output is not a complete, consistent run."""


def fields(kind):
    names = []
    for name in RECORDS[kind].split():
        names += ["count"] + [n + "=" for n in SPREAD[1:]] if name == "*" else [name]
    return names


def parse(text):
    """Turn output into a list of records, and refuse anything odd."""
    lines = [line.split() for line in text.splitlines()]
    if not lines or lines[-1] != ["done"]:
        raise BadOutput("the run did not finish: " + text[-300:])
    records = []
    for kind, *values in lines[:-1]:
        if kind not in RECORDS or len(values) != len(fields(kind)):
            raise BadOutput("unexpected line: " + " ".join([kind, *values]))
        record = {"kind": kind}
        for name, value in zip(fields(kind), values):
            if name.endswith("$"):
                record[name[:-1]] = value
            elif name.endswith("="):
                record[name[:-1]] = int(value) / 1e6
            else:
                record[name] = int(value)
        records.append(record)
    if not records:
        raise BadOutput("the run printed nothing")
    return records


def program(binary, *args):
    done = subprocess.run([binary, *map(str, args)], capture_output=True, text=True, timeout=3600)
    if done.returncode:
        raise SystemExit(f"{' '.join(map(str, args))}: exit {done.returncode}\n" + done.stdout[-800:] + done.stderr[-2000:])
    return parse(done.stdout)


def prepare(work, kern):
    """Build the program, and the scene with the same compiler."""
    if not (ROOT / "std/occlusion.kern").exists():
        raise SystemExit("This needs std/occlusion.kern, which this checkout does not have.")
    if kern is None:
        kern = work / "kern"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"], cwd=ROOT, check=True)
    binary, scene = work / "baking", work / "scene.bin"
    with ThreadPoolExecutor(2) as pool:
        made = pool.submit(subprocess.run, ["node", HERE / "scene.mjs", kern, work, scene], cwd=ROOT, capture_output=True, text=True)
        built = pool.submit(subprocess.run, [kern, "build", "--opt=release", "-o", binary, HERE / "baking.kern"],
                            cwd=ROOT, capture_output=True, text=True)
    for done in (built.result(), made.result()):
        if done.returncode:
            raise SystemExit("Preparing failed.\n" + done.stdout + done.stderr)
    return binary, scene, json.loads(made.result().stdout)


def studies(smoke):
    """(name, which, stride) of the studies without times, and of those with."""
    thin = 8 if smoke else 1
    untimed = [("truth", i, 1) for i in range(4)] + [("bias", i, 61 * thin) for i in range(4)]
    untimed += [("spin", i, 1) for i in range(4)] + [("moving", i, 211 * thin) for i in range(3)]
    untimed += [("tilt", 0, 1), ("contact", 0, 1), ("spacing", 0, 1)]
    timed = [("trees", 0, 1), ("samples", 0, 149 * thin), ("distance", 0, 97 * thin), ("floor", 0, 1)]
    return untimed, timed


def measure(binary, scene, work, smoke, samples, jobs):
    """Studies without times run side by side; those with times run alone."""
    untimed, timed = studies(smoke)
    clock = time.CLOCK_THREAD_CPUTIME_ID

    def one(item):
        return program(binary, "study", scene, *item, clock)

    # the long ones first
    order = sorted(untimed, key=lambda u: ("moving", "truth", "spin", "bias").index(u[0]) if u[0] in ("moving", "truth", "spin", "bias") else 9)
    with ThreadPoolExecutor(jobs) as pool:
        found = dict(zip(order, pool.map(one, order)))
    records = [r for item in untimed for r in found[item]]
    load = os.getloadavg()[0]
    for item in timed:
        records += one(item)
    walls = {}
    for name, distance in BAKES.items():
        start = time.monotonic()
        records += program(binary, "bake", scene, round(distance * 1e6), samples, jobs, work / f"{name}.bin")
        walls[name] = round(time.monotonic() - start, 1)
    return records, walls, round(load, 1)


def storage(baked):
    """Bytes of a bake as it is, packed, and packed in 64 levels."""
    coarse = bytes((b * 63 + 127) // 255 for b in baked)
    steps = bytes((b - a) % 64 for a, b in zip(b"\0" + coarse, coarse))
    return {"raw": len(baked), "packed": len(zlib.compress(baked, 9)), "packed_64": len(zlib.compress(steps, 9)),
            "sha256": picking.hashlib.sha256(baked).hexdigest()}


def captures(binary, scene, work, out, size, grid, samples, jobs):
    """One view after another, since each uses all of the jobs."""
    out.mkdir(parents=True, exist_ok=True)
    records = []
    for i in range(len(VIEWS)):
        records += program(binary, "capture", scene, i + 1, work / "near.bin", work / "far.bin", *size, grid, samples, jobs, out)
    return records


def contact_sheet(out):
    """One page with every picture that exists, view by view."""
    page = ["<!doctype html><meta charset=utf-8><title>Porcelain occlusion</title>",
            "<style>body{background:#222;color:#ddd;font:14px sans-serif}div{display:grid;grid-template-columns:repeat(auto-fill,minmax(440px,1fr));gap:8px}"
            "figure{margin:0}img{width:100%}</style>"]
    for view in VIEWS:
        page.append(f"<h2>{view}</h2><div>")
        for mode in [*MODES, "map-near", "map-far", "map-reference"]:
            if (out / f"{view}-{mode}.png").exists():
                page.append(f"<figure><img src='{view}-{mode}.png'><figcaption>{mode}: {MODES.get(mode, 'openness alone')}</figcaption></figure>")
        page.append("</div>")
    (out / "index.html").write_text("\n".join(page))


def hold_to_renderer(work, out):
    """Compare a traced picture with the real renderer's, on both backends."""
    done = subprocess.run(["node", HERE / "check.mjs", work / "gallery.wasm", out / "rest-unshadowed.png"], cwd=ROOT, capture_output=True, text=True)
    if done.returncode:
        raise SystemExit("The renderer check failed.\n" + done.stdout + done.stderr)
    return [json.loads(line) for line in done.stdout.splitlines()]


def pick(report, kind, **want):
    return [r for r in report["records"] if r["kind"] == kind and all(r[k] == v for k, v in want.items())]


def number(x):
    return "0" if x == 0 else f"{x:.4f}" if x < 0.01 else f"{x:.3f}"


def table(head, rows):
    return ["| " + " | ".join(head) + " |", "|" + " --- |" + " ---: |" * (len(head) - 1)] + ["| " + " | ".join(map(str, r)) + " |" for r in rows] + [""]


def spread(r):
    return [number(r[k]) for k in SPREAD[1:]]


def tables(report):
    time_text, out = picking.time_text, []
    out += table(["Exhibit", "Vertices", "Triangles", "Tree", "Build"],
                 [[r["exhibit"], f"{r['vertices']:,}", f"{r['triangles']:,}", f"{r['tree_bytes'] / 1e6:.1f} MB", time_text(r["build_ns"])] for r in pick(report, "exhibit")])
    out += table(["Surface", "Mean turn", "95%", "Largest", "Turned over 90°"],
                 [[r["class"], *(f"{r[k]:.1f}°" for k in ("mean", "p95", "max")), f"{r['over_90']:,} of {r['count']:,}"] for r in pick(report, "tilt")])
    biases = [r["bias"] for r in pick(report, "bias", **{"class": "lip"})]
    out += table(["Bias", *(f"{c}: {w}" for c in CLASSES[:3] for w in ("near hits", "changed"))],
                 [[f"{b:g}", *(f"{100 * r[k]:.1f}%" for c in CLASSES[:3] for r in pick(report, "bias", bias=b, **{"class": c}) for k in ("near", "moved"))] for b in biases])
    out += table(["Exhibit", "Vertices under the foot", "Rays start below the top", "Mean openness", "Raised"],
                 [[a["exhibit"], a["count"], a["under"], number(a["mean"]), number(b["mean"])]
                  for a, b in zip(pick(report, "contact", raised=0), pick(report, "contact", raised=1))])
    out += table(["Samples", "Mean error", "95%", "99%", "Largest", "One vertex", "All vertices"],
                 [[f"{r['samples']:,}", *spread(r), time_text(r["point_ns"]), time_text(r["point_ns"] * report["storage"]["near"]["raw"])] for r in pick(report, "samples")])
    out += table(["Distance", "One vertex", *(f"{c}: {w}" for c in CLASSES for w in ("bake", "r"))],
                 [[f"{d:g}", time_text(pick(report, "distance", distance=d)[0]["point_ns"]),
                   *(x for c in CLASSES for r in pick(report, "distance", distance=d, **{"class": c}) for x in (f"{r['baked']:.2f}", f"{r['correlation']:.2f}"))]
                  for d in sorted({r["distance"] for r in pick(report, "distance")})]
                 + [["gallery", "", *(x for c in CLASSES for x in (f"{pick(report, 'distance', **{'class': c})[0]['gallery']:.2f}", ""))]])
    names = {"top-kept": "plinth top, left in place", "top-carried": "plinth top, turned with the vessel", "vessel": "vessel, over a plinth that stays"}
    out += table(["Exhibit", "What", "Mean change", "95%", "99%", "Largest"], [[r["exhibit"], names[r["what"]], *spread(r)] for r in pick(report, "spin")])
    worst = {}
    for r in pick(report, "moving"):
        key = r["distance"], r["what"]
        if key not in worst or (r["mean"], r["max"]) > (worst[key]["mean"], worst[key]["max"]):
            worst[key] = r
    names = {"exhibits": "exhibit, without its neighbors", "vertices": "floor, at vertices", "surface-1": "floor, between vertices",
             "surface-2": "floor, grid twice as fine", "surface-4": "floor, grid four times as fine"}
    out += table(["Distance", "What", "Mean error", "95%", "99%", "Largest"], [[f"{d:g}", names[w], *spread(r)] for (d, w), r in worst.items()])
    rows = []
    for name, s in report["storage"].items():
        rows.append([f"{BAKES[name]:g}", f"{s['raw']:,} B", f"{s['packed']:,} B", f"{s['packed_64']:,} B", f"{report['wall_s'][name]:.1f} s"])
    out += table(["Distance", "One byte each", "Packed", "64 levels, packed", "Wall time"], rows)
    for view, against in ((v, a) for a in ("pixel-far", "reference") for v in VIEWS):
        records = pick(report, "error", view=view, against=against)
        if records:
            seen = [c for c in (*CLASSES, "floor") if any(r["class"] == c for r in records)]
            out += table([f"{view}, against {against}", *seen],
                         [[MODES[m], *(f"{r['rms']:.1f} ({r['mean']:+.1f})" for c in seen for r in pick(report, "error", view=view, against=against, mode=m, **{"class": c}))]
                          for m in MODES if any(r["mode"] == m for r in records)])
    if "renderer" in report:
        out += table(["Backend", "Median", "Mean", "95%", "Within 3 levels"],
                     [[r["backend"], r["median"], f"{r['mean']:.2f}", r["p95"], f"{100 * r['within_3']:.1f}%"] for r in report["renderer"]])
    return "\n".join(out)


def check(report):
    """What the recommendation rests on. Other figures are never a failure."""
    for name, most in (("near", 0), ("far", 1 / 510)):  # half a step of a byte
        found = pick(report, "moving", what="exhibits", distance=BAKES[name])
        if not found or any(r["max"] > most for r in found):
            raise SystemExit(f"A neighbor changes an exhibit at the {name} distance.")
    gap = pick(report, "spacing")[0]
    if gap["spacing"] - 2 * gap["girth"] < BAKES["near"]:
        raise SystemExit("Two exhibits come within the near distance.")
    if gap["spacing"] - 2 * gap["plinth"] < 2 * BAKES["near"]:
        raise SystemExit("Two plinths can shade one point of the floor at the near distance.")
    for r in pick(report, "profile", distance=BAKES["near"]):
        if r["max"] > 1e-6:
            raise SystemExit("The floor needs a profile for each exhibit at the near distance.")


def write(report, path):
    """JSON with one record a line."""
    head = json.dumps({k: v for k, v in report.items() if k != "records"}, indent=1)
    path.write_text(head[:-2] + ',\n "records": [\n' + ",\n".join("  " + json.dumps(r) for r in report["records"]) + "\n ]\n}\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--smoke", action="store_true", help="fewer vertices and samples: checks answers, not figures")
    mode.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    parser.add_argument("--captures", type=Path, nargs="?", const=ROOT / "dist/occlusion", metavar="DIR", help="draw pictures too (default dist/occlusion)")
    parser.add_argument("--renderer", action="store_true", help="with --captures, hold them to the real renderer in Chrome")
    parser.add_argument("--size", type=int, nargs=2, default=(640, 400), metavar=("WIDTH", "HEIGHT"))
    parser.add_argument("--grid", type=int, default=2, help="GRID x GRID rays for each pixel (default 2)")
    parser.add_argument("--samples", type=int, default=256, help="rays for each vertex of the whole bake")
    parser.add_argument("--jobs", type=int, default=max(1, min(4, (os.cpu_count() or 2) // 2)), help="processes or threads at a time")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the records here as JSON")
    args = parser.parse_args()
    if args.show:
        print(tables(json.loads(args.show.read_text())), end="")
        return
    if args.renderer and not args.captures:
        parser.error("--renderer needs --captures")
    if min(args.jobs, args.grid) < 1 or min(args.size) < 2 or not 1 <= args.samples <= 4096:
        parser.error("numbers out of range")
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        binary, scene, about = prepare(work, args.kern and args.kern.resolve())
        records, walls, load = measure(binary, scene, work, args.smoke, 16 if args.smoke else args.samples, args.jobs)
        report = {
            "revision": picking.output("git", "rev-parse", "HEAD"),
            "std_occlusion_sha256": picking.sha256(ROOT / "std/occlusion.kern"),
            "baking_sha256": picking.sha256(HERE / "baking.kern"),
            "scene_sha256": picking.sha256(scene), "scene": about,
            "compiler": "given with --kern" if args.kern else "./cmd/kern",
            "clang": picking.output("clang", "--version").splitlines()[0],
            "host": platform.platform(), "processor": picking.processor(), "load": load, "jobs": args.jobs,
            "storage": {name: storage((work / f"{name}.bin").read_bytes()) for name in BAKES}, "wall_s": walls,
            "records": records,
        }
        check(report)
        if args.captures:
            report["captures"] = {"size": args.size, "grid": args.grid}
            report["records"] += captures(binary, scene, work, args.captures.resolve(), args.size, args.grid, 64, args.jobs)
            contact_sheet(args.captures)
            if args.renderer:
                report["renderer"] = hold_to_renderer(work, args.captures.resolve())
    if args.output:
        write(report, args.output)
    print(tables(report), end="")
    print(f"Every check passed. One-minute load {load}.")
    if args.captures:
        print("Pictures: " + str(args.captures.resolve()))


if __name__ == "__main__":
    main()
