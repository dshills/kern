"""Compare persistent BVH policies on identical poses and rays."""
import argparse
import json
from pathlib import Path
from statistics import median
import subprocess
import tempfile
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
THRESHOLD = {16: 18000, 32: 60000}
SEQUENCES = {
    "holds": [0, 0, 11, 11, 11, 11, 17, 17, 17, 17, 17, 0, 0, 0, 0, 0],
    "bursts": [0, 13, 0, 0, 19, 23, 0, 0, 29, 31, 37, 0, 41, 0, 0, 0],
}
# Two excursions with a three-frame recovery after each.
for length in (1, 2, 3, 4, 6, 8):
    for kind in (["held"] if length == 1 else ["held", "changing"]):
        slots = [0]
        for first in (43, 67):
            slots.extend([first] * length if kind == "held" else range(first, first + length))
            slots.extend([0] * 3)
        SEQUENCES[f"{kind}-{length}"] = slots

FIELDS = "frame hits ru rq bu bq".split() + [
    prefix + field for prefix in "ad"
    for field in ("u", "q", "metric", "rebuild", "ratio_ppm", "initial")
]


def compile_bench(work):
    subprocess.run(["go", "build", "-buildvcs=false", "-o", work / "kern", "./cmd/kern"],
                   cwd=ROOT, check=True)
    subprocess.run([work / "kern", "build", "--opt=release", "-o", work / "bench",
                    HERE / "persistence.kern"], cwd=ROOT, check=True)
    return work / "bench"


def parse(output, frames, rays):
    rows = []
    for line in output.splitlines():
        values = list(map(int, line.split()))
        if len(values) != len(FIELDS):
            raise ValueError(line)
        row = dict(zip(FIELDS, values))
        if (row["frame"] != len(rows) or not 0 < row["hits"] < rays
                or any(v not in (0, 1) if k.endswith("rebuild") else v <= 0
                       for k, v in row.items() if k != "frame")
                or any(row[k + "metric"] > row[k + "u"] for k in "ad")
                or (rows and any(row[k] != rows[0][k] for k in ("hits", "ainitial", "dinitial")))):
            raise ValueError(line)
        rows.append(row)
    if len(rows) != frames:
        raise ValueError("incomplete sequence")
    return rows


def run(binary, side, rays, sequence, offset, threshold):
    args = [time.CLOCK_THREAD_CPUTIME_ID, side, rays, threshold, offset, *sequence]
    output = subprocess.check_output([binary, *map(str, args)], text=True)
    return parse(output, len(sequence), rays)


def totals(rows):
    return tuple(sum(r[k + "u"] + r[k + "q"] for r in rows)
                 + rows[0].get(k + "initial", 0) for k in "rbad")


def summarize(runs):
    def signature(rows):
        return [(r["hits"], r["arebuild"], r["aratio_ppm"],
                 r["drebuild"], r["dratio_ppm"]) for r in rows]

    if any(signature(rows) != signature(runs[0]) for rows in runs):
        raise ValueError("nonrepeatable result")
    return [median(column) / 1e6 for column in zip(*map(totals, runs))]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--json", type=Path)
    parser.add_argument("--smoke", action="store_true")
    args = parser.parse_args()
    report = []
    with tempfile.TemporaryDirectory(dir=HERE) as tmp:
        binary = compile_bench(Path(tmp))
        print("triangles motion rays refit_ms build_ms immediate_ms delayed_ms builds_a builds_d")
        for side, threshold in THRESHOLD.items():
            for name, sequence in SEQUENCES.items():
                if args.smoke and (side != 16 or name not in ("holds", "bursts")):
                    continue
                counts = [4096]
                if not args.smoke and name in ("holds", "bursts"):
                    counts = [1024, 4096, 16384]
                for rays in counts:
                    run(binary, side, rays, [0, 11, 11], 0, threshold)
                    runs = [run(binary, side, rays, sequence, i, threshold)
                            for i in range(1 if args.smoke else 4)]
                    times = summarize(runs)
                    n = 32 * side * side
                    print(n, name, rays, *(f"{x:.3f}" for x in times),
                          *(sum(r[k + "rebuild"] for r in runs[0]) for k in "ad"), flush=True)
                    report.append(dict(triangles=n, motion=name, slots=sequence, rays=rays,
                                       threshold=threshold, runs=runs))
    if args.json:
        args.json.write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    main()
