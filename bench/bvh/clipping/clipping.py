"""Compare picks of std/bvh in wasm32 with the web graphics host's where the
camera's planes cut the scene and where backs come first.

    python3 bench/bvh/clipping/clipping.py --three DIR            everything
    python3 bench/bvh/clipping/clipping.py --three DIR --smoke    without the city

DIR is an installed three package of the version that
examples/web-graphics/package.json names. Without --three it is the one that
`npm ci` puts in examples/web-graphics. README.md explains what is compared.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import sys
import tempfile

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "block"))
import block  # noqa: E402
import raycaster  # noqa: E402

CASE_COLUMNS = ("host", "clip", "moved", "forward", "dropped", "radial", "both")
WAYS = ("clip", "moved", "forward", "dropped", "radial")


def run(work, kern, three, smoke):
    """Build the library for release and for debug, which must answer alike."""
    if kern is None:
        kern = work / "kern"
        block.call(["go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern"])
    source = work / "source"
    source.mkdir()
    for path in (HERE / "clip.kern", HERE.parent / "wasm/pick.kern"):
        (source / path.name).write_text(path.read_text())

    def library(opt):
        block.call([kern, "build", "--target=wasm32", "--opt=" + opt, "-o", work / (opt + ".wasm"), "clip.kern", "pick.kern"], source)

    def scene():
        block.call([kern, "build", "--target=wasm32", "--opt=release", "-o", work / "scene.wasm"], block.DEMO)

    with ThreadPoolExecutor() as pool:
        jobs = [pool.submit(library, "release"), pool.submit(library, "debug")] + ([] if smoke else [pool.submit(scene)])
        for job in jobs:
            job.result()

    def compare(opt, *more):
        return json.loads(block.call(["node", HERE / "clipping.mjs", three, work / (opt + ".wasm"), *more]))

    report, debug = compare("release", *([] if smoke else [work / "scene.wasm"])), compare("debug")
    wrong = report.pop("wrong") + ["debug: " + w for w in debug.pop("wrong")]
    wrong += [f"debug and release differ: {k}" for k in debug if debug[k] != report[k]]
    return report, wrong


def tables(report):
    out = block.heading(["Case"], "Host", "clip_pick", "Moved origin", "From the eye", "Dropped after", "By distance", "Both sides")
    for c in report["cases"]:
        out.append(block.row(c["name"], *(c[k] or "-" for k in CASE_COLUMNS)))
    out += ["", *block.heading(["Square at depth"], "Picks", "Host", "clip_pick", "Moved origin")]
    for p in report["planes"]:
        side = "exactly" if not p["offset"] else "one f32 " + ("more" if p["offset"] > 0 else "less")
        out.append(block.row(f"{p['plane']:g}, {side}", *(f"{p[k]:,}" for k in ("picks", "host", "clip", "moved"))))
    out += ["", *block.heading(["Other answer than the host"], "Picks", "Host hit", "clip_pick", "Moved origin",
                               "From the eye", "Dropped after", "By distance")]
    rows = {"loose triangles": report["soup"], **{"city, " + k: v for k, v in report.get("city", {}).get("rows", {}).items()}}
    for name, r in rows.items():
        out.append(block.row(name, *(f"{r[k]:,}" for k in ("picks", "hits", *WAYS))))
    if "city" in report:
        out += ["", *block.heading(["City, every 20th pixel"], "Pixels", "Changed by the planes")]
        for name, r in report["city"]["rows"].items():
            out.append(block.row(name, f"{r['pixels']:,}", f"{r['changed']:,}"))
    return "\n".join(out) + "\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--three", type=Path, metavar="DIR", help="an installed three package")
    parser.add_argument("--kern", type=Path, help="compiler to use instead of building ./cmd/kern")
    parser.add_argument("--smoke", action="store_true", help="leave out City Block Study")
    parser.add_argument("-o", "--output", type=Path, help="write the report here as JSON")
    args = parser.parse_args()
    three, _ = raycaster.find_three(args.three)
    with tempfile.TemporaryDirectory() as tmp:
        report, wrong = run(Path(tmp), args.kern and args.kern.resolve(), three, args.smoke)
    print(tables(report), end="")
    if wrong:
        raise SystemExit(f"\n{len(wrong)} wrong answers:\n" + "\n".join(wrong[:20]))
    if args.output:
        args.output.write_text(json.dumps(report, indent=1) + "\n")
    print("\nEvery answer was the expected one.")


if __name__ == "__main__":
    main()
