"""Compare picks of std/bvh in City Block Study with Three.js' Raycaster.

    python3 bench/bvh/block/raycaster.py --three DIR

Optional: unlike block.py it needs the three package that
examples/web-graphics/package.json names. DIR is its directory; without
--three it is the one that `npm ci` puts in examples/web-graphics. README.md
explains what is compared.
"""
import argparse
from array import array
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from fractions import Fraction
import json
import math
import os
from pathlib import Path
import struct
import sys
import tempfile

import block

HERE, ROOT = block.HERE, block.ROOT
HOST = ROOT / "examples/web-graphics"
SETS = ("picture", "pointer", "pixels", "seams")
VISITS = ("below", "inside", "deep", "cut")
GROUPS = SETS + VISITS  # the flight's picks by set, then the visits' by view
RAYS = ("same", "own")
SIDES = ("both", "front")
PARTS = 20
# In units of the scene, where a pixel covers about 0.02. Depths this close
# are level, and a ray this close to an edge is on it. The largest that
# occurred are reported.
LEVEL = EDGE = 1e-9
KINDS = ("none", "same", "seam", "overlap", "edge", "clip", "unexplained")
BadOutput = block.BadOutput


# ---- geometry ----

def sub(a, b):
    return [x - y for x, y in zip(a, b)]


def dot(a, b):
    return sum(x * y for x, y in zip(a, b))


def cross(a, b):
    return [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]]


def edge_distance(ray, corners):
    """How far a ray passes from the nearest edge of a triangle."""
    d = ray[3:6]
    size = math.hypot(*d)
    d = [x / size for x in d]
    least = min(range(3), key=lambda i: abs(d[i]))
    u = cross(d, [float(i == least) for i in range(3)])
    size = math.hypot(*u)
    u = [x / size for x in u]
    v = cross(d, u)
    # the corners as seen along the ray, which is at 0, 0
    flat = [(dot(q, u), dot(q, v)) for q in (sub(c, ray[:3]) for c in corners)]
    best = math.inf
    for (ax, ay), (bx, by) in zip(flat, flat[1:] + flat[:1]):
        ex, ey = bx - ax, by - ay
        square = ex * ex + ey * ey
        t = min(1.0, max(0.0, -(ax * ex + ay * ey) / square)) if square else 0.0
        best = min(best, math.hypot(ax + t * ex, ay + t * ey))
    return best


def truly_hit(ray, corners):
    """Whether the ray as given meets the triangle as given, edges included,
    without any rounding."""
    o, d = ([Fraction(x) for x in part] for part in (ray[:3], ray[3:6]))
    a, b, c = (sub([Fraction(x) for x in corner], o) for corner in corners)
    weights = [dot(d, cross(p, q)) for p, q in ((b, c), (c, a), (a, b))]
    return sum(weights) != 0 and (min(weights) >= 0 or max(weights) <= 0)


def explain(ray, limits, kern, three, corners):
    """Why two answers differ, if they do, and by how much. Each is a
    triangle and a distance, or None; corners gives those of a triangle."""
    if kern is None and three is None:
        return "none", 0.0
    if kern and three and abs(kern[1] - three[1]) <= LEVEL:
        if kern[0] == three[0]:
            return "same", abs(kern[1] - three[1])
        off = max(edge_distance(ray, corners(hit[0])) for hit in (kern, three))
        return ("seam", off) if off <= EDGE else ("overlap", abs(kern[1] - three[1]))
    if kern and three and kern[0] == three[0]:
        return "unexplained", abs(kern[1] - three[1])
    # only one of the two has the nearer hit
    nearer = min((hit for hit in (kern, three) if hit), key=lambda hit: hit[1])
    off = edge_distance(ray, corners(nearer[0]))
    if off <= EDGE:
        return "edge", off
    off = min(abs(nearer[1] - limit) for limit in limits)
    return ("clip", off) if off <= LEVEL else ("unexplained", off)


# ---- the two outputs ----

def read_picks(text):
    about, *picks = map(json.loads, text.splitlines())
    if about["picks"] != len(picks) or not picks:
        raise BadOutput("picks are missing")
    return about, picks


def read_answers(text, count):
    """Each ray's nearest hit, whether that is a back, and its nearest front."""
    def hit(triangle, t):
        return None if (triangle, t) == ("-", "-") else (int(triangle), float(t))

    answers = []
    for f in block.records(text):
        if len(f) == 2:
            answers.append((hit(*f), False, hit(*f)))
        elif len(f) == 5 and f[2] == "back":
            answers.append((hit(*f[:2]), True, hit(*f[3:])))
        else:
            raise BadOutput("unexpected line: " + " ".join(f))
    if len(answers) != count:
        raise BadOutput("answers are missing")
    return answers


class City:
    """The mesh in the file of extract.mjs, and whose each triangle is."""
    def __init__(self, data, nodes):
        positions, indices = struct.unpack_from("<2Q", data, 8)
        self.positions = array("d", data[56:56 + 24 * positions])
        self.indices = array("Q", data[56 + 24 * positions:][:8 * indices])
        if sys.byteorder != "little":
            self.positions.byteswap()
            self.indices.byteswap()
        self.nodes = nodes

    def corners(self, triangle):
        return [self.positions[3 * p:3 * p + 3].tolist() for p in self.indices[3 * triangle:3 * triangle + 3]]

    def owner(self, triangle):
        """The ID and the instance that the host would report."""
        for node, first, size, instances in self.nodes:
            if first <= triangle < first + size * max(1, instances):
                return [node, (triangle - first) // size if instances else None]
        raise BadOutput("a triangle of no object")


# ---- comparing ----

def empty():
    return {"picks": 0, "hits": 0, "kinds": dict.fromkeys(KINDS, 0), "objects": 0}


def compare(city, picks, rays, answers, result):
    """Add some picks to the result."""
    worst, examples = result["worst"], result["unexplained"]
    for n, p in enumerate(picks):
        flight = p["view"].startswith("flight ")
        group = p["set"] if flight else p["view"]
        if p["front"]:
            # The host breaks exact ties its own way. Its answer must still
            # be one of the nearest hits found here.
            first = p["front"][0][1]
            if [p["id"], p["instance"]] not in [city.owner(t) for t, d in p["front"] if d == first]:
                raise BadOutput("the host's pick is not the Raycaster's")
        elif p["id"]:
            raise BadOutput("the host picked what the Raycaster did not hit")
        for name, ray, (nearest, back, front) in zip(RAYS, rays[2 * n:2 * n + 2][::-1], answers[2 * n:2 * n + 2][::-1]):
            scale = math.hypot(*ray[3:6])  # t to distance
            limits = [t * scale for t in ray[6:]]
            for side, hit in zip(SIDES, (nearest, front)):
                row = result["rows"][f"{name} {side} {group}"]
                kern = hit and (hit[0], hit[1] * scale)
                three = p[side][0] if p[side] else None
                kind, off = explain(ray, limits, kern, three, city.corners)
                row["picks"] += 1
                row["hits"] += three is not None
                row["kinds"][kind] += 1
                worst[kind] = max(worst.get(kind, 0.0), off)
                if kind == "unexplained" and len(examples) < 20:
                    examples.append({"view": p["view"], "set": p["set"], "at": p["at"], "rays": name, "side": side,
                                     "kern": kern, "three": three})
                if side == "front":
                    row["objects"] += (city.owner(kern[0]) if kern else [0, None]) != [p["id"], p["instance"]]
                elif kind == "edge" and name == "same":
                    # Both had this very ray. Who was right?
                    ours = three is None or kern is not None and kern[1] < three[1]
                    hit = truly_hit(ray, city.corners((kern if ours else three)[0]))
                    result["edges"][f"{'kern' if ours else 'three'} {'hit' if hit else 'miss'}"] += 1
            if name == "same" and back:
                result["backs"][group] += 1
                result["behind"][group] += front is not None
                if flight:
                    node = str(city.owner(nearest[0])[0])
                    result["back_objects"][node] = result["back_objects"].get(node, 0) + 1
        ours, theirs = rays[2 * n], rays[2 * n + 1]
        turn = math.hypot(*cross(ours[3:6], theirs[3:6])) / math.hypot(*ours[3:6])
        worst["turn"] = max(worst.get("turn", 0.0), turn)
        worst["origin"] = max(worst.get("origin", 0.0), math.dist(ours[:3], theirs[:3]))


def fresh():
    return {"rows": {f"{r} {s} {g}": empty() for r in RAYS for s in SIDES for g in GROUPS}, "worst": {}, "unexplained": [],
            "edges": {f"{who} {what}": 0 for who in ("kern", "three") for what in ("hit", "miss")},
            "backs": dict.fromkeys(GROUPS, 0), "behind": dict.fromkeys(GROUPS, 0), "back_objects": {}}


# ---- running ----

def find_three(path):
    """The package's directory and version, which must be the demo's."""
    path = (path or HOST / "node_modules/three").resolve()
    wanted = json.loads((HOST / "package.json").read_text())["dependencies"]["three"]
    try:
        version = json.loads((path / "package.json").read_text())["version"]
    except OSError:
        raise SystemExit(f"No three package at {path}. Give one with --three, or run npm ci in {HOST}.")
    if version != wanted:
        raise SystemExit(f"{path} is three {version}, and the demo uses {wanted}.")
    return path, version


def prepare(work, kern):
    if kern is None:
        kern = work / "kern"
        block.call(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"])
    source = work / "source"
    source.mkdir()
    (source / "picking.kern").write_text(block.joined_source())
    text, main = (HERE / "block.kern").read_text(), "\nfunc main() -> i32 {"
    if text.count(main) != 1:
        raise SystemExit("block.kern has no main to rename")
    (source / "block.kern").write_text(text.replace(main, "\nfunc block_main() -> i32 {"))
    (source / "raycaster.kern").write_text((HERE / "raycaster.kern").read_text())
    binary, wasm, city = work / "raycaster", work / "scene.wasm", work / "city.bin"
    with ThreadPoolExecutor() as pool:
        native = pool.submit(block.call, [kern, "build", "--opt=release", "-o", binary, "raycaster.kern", "block.kern", "picking.kern"], source)
        block.call([kern, "build", "--target=wasm32", "--opt=release", "-o", wasm], block.DEMO)
        about = json.loads(block.call(["node", HERE / "extract.mjs", wasm, city]))
        native.result()
    return binary, wasm, city, about


def check_view(picks, index):
    flight = PARTS - len(VISITS)
    view = f"flight {index}" if index < flight else VISITS[index - flight]
    counts = Counter(p["set"] for p in picks)
    if counts != {"picture": 64, "pointer": 64, "pixels": 256, "seams": 256} or any(
            p["view"] != view for p in picks):
        raise BadOutput(f"incomplete or misplaced picks for {view}: {counts}")


def run(work, kern, three):
    binary, wasm, city_file, extracted = prepare(work, kern)

    def part(i):
        rays = work / f"rays{i}.bin"
        about, picks = read_picks(block.call(["node", HERE / "raycaster.mjs", three, wasm, city_file, rays, i, PARTS]))
        check_view(picks, i)
        rows = list(struct.iter_unpack("<8d", rays.read_bytes()))
        if len(rows) != 2 * len(picks):
            raise BadOutput("rays are missing")
        return about, picks, rows, read_answers(block.call([binary, city_file, rays]), len(rows))

    with ThreadPoolExecutor(min(8, os.cpu_count() or 1)) as pool:
        parts = list(pool.map(part, range(PARTS)))
    about = parts[0][0]
    if about["flight"] + len(about["visits"]) != PARTS or tuple(about["visits"]) != VISITS:
        raise BadOutput("views are missing")
    if about["triangles"] != extracted["triangles"] or about["apart"] != 0:
        raise BadOutput("the two meshes differ")
    city, result = City(city_file.read_bytes(), about["nodes"]), fresh()
    for _, picks, rows, answers in parts:
        compare(city, picks, rows, answers, result)
    return {"city": extracted, **result}


# ---- tables ----

LABELS = {"below": "below ground", "inside": "inside a wall", "deep": "deep inside", "cut": "against a wall"}


def tables(report):
    rows, out = report["rows"], []
    for name in RAYS:
        out += ["", *block.heading(["Two-sided, " + ("the same ray" if name == "same" else "each its own ray")],
                                   "Picks", "Hit", "Same triangle", "Seam", "Overlap", "Edge", "Clip", "Unexplained")]
        for g in GROUPS:
            r = rows[f"{name} both {g}"]
            out.append(block.row(LABELS.get(g, g), *(f"{x:,}" for x in (r["picks"], r["hits"], *(r["kinds"][k] for k in KINDS[1:])))))
    out += ["", *block.heading(["Against the host"], "Picks", "Host hit", "Back first", "and a front behind", "Same triangle",
                               "Seam", "Overlap", "Edge", "Clip", "Unexplained", "Other object")]
    for g in GROUPS:
        r = rows[f"own front {g}"]
        out.append(block.row(LABELS.get(g, g), *(f"{x:,}" for x in (
            r["picks"], r["hits"], report["backs"][g], report["behind"][g], *(r["kinds"][k] for k in KINDS[1:]), r["objects"]))))
    return "\n".join(out[1:]) + "\n"


def notes(report):
    w, e = report["worst"], report["edges"]
    small = lambda k: f"{w.get(k, 0.0):.1g}"
    return "\n".join([
        f"Rays differ by at most {small('turn')} radians and {small('origin')} in origin.",
        f"Largest difference in depth on the same triangle {small('same')}, on overlaps {small('overlap')}.",
        f"Farthest from an edge: seams {small('seam')}, edges {small('edge')}.",
        f"Edges, two-sided, same ray: only std/bvh hit the nearer triangle in {e['kern hit'] + e['kern miss']}, "
        f"exactly right in {e['kern hit']}; only Three.js in {e['three hit'] + e['three miss']}, right in {e['three hit']}.",
        "Backs met first in the flight, by object: " + (", ".join(f"{k}: {n}" for k, n in sorted(report["back_objects"].items())) or "none") + ".",
    ]) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--three", type=Path, metavar="DIR", help="an installed three package")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("-o", "--output", type=Path, help="write the counts here as JSON")
    parser.add_argument("--show", type=Path, metavar="JSON", help="print the tables of an earlier report and exit")
    args = parser.parse_args()
    if args.show:
        report = json.loads(args.show.read_text())
        print(tables(report) + "\n" + notes(report), end="")
        return
    three, version = find_three(args.three)
    with tempfile.TemporaryDirectory() as tmp:
        report = {
            "revision": block.picking.output("git", "rev-parse", "HEAD"),
            "sources_sha256": {str(p.relative_to(ROOT)): block.picking.sha256(p) for p in (
                ROOT / "std/bvh.kern", HOST / "scene-view.mjs", HERE / "extract.mjs", HERE / "raycaster.mjs", HERE / "raycaster.kern")},
            "three": version, "node": block.picking.output("node", "--version"),
            **run(Path(tmp), args.kern and args.kern.resolve(), three),
        }
    if args.output:
        args.output.write_text(json.dumps(report, indent=1) + "\n")
    print(tables(report) + "\n" + notes(report), end="")
    if report["worst"].get("unexplained") is not None:
        print("\nUnexplained differences:", *map(json.dumps, report["unexplained"]), sep="\n")
        sys.exit(1)


if __name__ == "__main__":
    main()
