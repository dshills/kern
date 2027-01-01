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
FIELDS = "frame hits ru rq bu bq au aq metric rebuild ratio_ppm initial".split()


def compile_bench(work):
    subprocess.run(["go", "build", "-buildvcs=false", "-o", work / "kern", "./cmd/kern"],
                   cwd=ROOT, check=True)
    subprocess.run([work / "kern", "build", "--opt=release", "-o", work / "bench",
                    HERE / "adaptive.kern"], cwd=ROOT, check=True)
    return work / "bench"


def parse(output, frames, rays):
    rows = []
    for line in output.splitlines():
        values = list(map(int, line.split()))
        if len(values) != len(FIELDS):
            raise ValueError(line)
        row = dict(zip(FIELDS, values))
        if (row["frame"] != len(rows) or not 0 < row["hits"] < rays
                or min(values[2:9]) <= 0 or row["metric"] > row["au"]
                or row["rebuild"] not in (0, 1) or min(values[10:]) <= 0
                or (rows and any(row[k] != rows[0][k] for k in ("hits", "initial")))):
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
    initial = rows[0]["initial"]
    refit, build, adaptive = (sum(r[k + "u"] + r[k + "q"] for r in rows) for k in "rba")
    metric = initial + sum(r["metric"] for r in rows)
    return refit, build, adaptive + initial, metric


def summarize(runs):
    def signature(rows):
        return [(r["hits"], r["rebuild"], r["ratio_ppm"]) for r in rows]

    if any(signature(rows) != signature(runs[0]) for rows in runs):
        raise ValueError("nonrepeatable result")
    return [median(column) / 1e6 for column in zip(*map(totals, runs))]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--json", type=Path)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--calibrate", action="store_true")
    args = parser.parse_args()
    sequences = {"pilot": list(range(9))} if args.calibrate else SEQUENCES
    report = []
    with tempfile.TemporaryDirectory(dir=HERE) as tmp:
        binary = compile_bench(Path(tmp))
        print("triangles motion rays refit_ms build_ms adaptive_ms metric_ms rebuilds")
        for side in ([16] if args.smoke else THRESHOLD):
            threshold = 99999999 if args.calibrate else THRESHOLD[side]
            for name, sequence in sequences.items():
                counts = [4096] if args.smoke or args.calibrate else [1024, 4096, 16384]
                for rays in counts:
                    run(binary, side, rays, [0, 1], 0, threshold)
                    runs = [run(binary, side, rays, sequence, i, threshold)
                            for i in range(1 if args.smoke else 3)]
                    times = summarize(runs)
                    n = 32 * side * side
                    print(n, name, rays, *(f"{x:.3f}" for x in times),
                          sum(r["rebuild"] for r in runs[0]), flush=True)
                    report.append(dict(triangles=n, motion=name, slots=sequence, rays=rays,
                                       threshold=threshold, runs=runs))
    if args.json:
        args.json.write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    main()
