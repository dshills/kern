"""Run from any directory with Python 3 on a 64-bit POSIX host."""
import argparse
import hashlib
import json
from pathlib import Path
from statistics import median
import subprocess
import tempfile
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]


def compile_bench(work):
    subprocess.run(["go", "build", "-buildvcs=false", "-o", work / "kern", "./cmd/kern"],
                   cwd=ROOT, check=True)
    subprocess.run([work / "kern", "build", "--opt=release", "-o", work / "bench", HERE / "refit.kern"],
                   cwd=ROOT, check=True)
    return work / "bench"


def parse(output, rounds, rays):
    rows = []
    for line in output.splitlines():
        index, hits, ru, bu, rq, bq = map(int, line.split())
        if (index != len(rows) or not 0 < hits < rays or min(ru, bu, rq, bq) <= 0
                or (rows and hits != rows[0][0])):
            raise ValueError(f"invalid pair: {line}")
        rows.append((hits, ru, bu, rq, bq))
    if len(rows) != rounds:
        raise ValueError("incomplete run")
    return rows


def summarize(rows, rays):
    _, ru, bu, rq, bq = map(median, zip(*rows))
    cost = median(b - r for _, r, b, _, _ in rows)
    saved = median(r - b for _, _, _, r, b in rows)
    wins = sum(b + y < r + x for _, r, b, x, y in rows)
    # Avoid extrapolating tiny, inconsistent query advantages.
    consistent = 4 * sum(b < r for _, _, _, r, b in rows) >= 3 * len(rows)
    crossover = round(cost * rays / saved) if consistent and cost > 0 and saved > 0 else None
    return ru / 1e6, bu / 1e6, rq / rays, bq / rays, crossover, wins


def run(binary, side, rays, rounds, severe):
    args = [time.CLOCK_THREAD_CPUTIME_ID, side, rays, rounds, int(severe)]
    return parse(subprocess.check_output([binary, *map(str, args)], text=True), rounds, rays)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--rays", type=int)
    parser.add_argument("--rounds", type=int)
    parser.add_argument("--json", type=Path, help="save raw pairs")
    args = parser.parse_args()
    rounds = args.rounds if args.rounds is not None else (2 if args.smoke else 12)
    rays = args.rays if args.rays is not None else (256 if args.smoke else 16384)
    if rounds < 2 or rounds % 2 or rays < 128:
        parser.error("use positive even rounds and at least 128 rays")
    digest = hashlib.sha256((ROOT / "std/bvh.kern").read_bytes()).hexdigest()
    report = dict(bvh=digest, rounds=rounds, rays=rays, cases=[])
    with tempfile.TemporaryDirectory() as tmp:
        binary = compile_bench(Path(tmp))
        print("triangles motion  refit_ms build_ms refit_ns/ray build_ns/ray equal_rays build_wins")
        for side in ([8] if args.smoke else [16, 32]):
            for severe in (False, True):
                rows = run(binary, side, rays, rounds, severe)
                motion = "severe" if severe else "mild"
                n = 32 * side * side
                report["cases"].append(dict(triangles=n, motion=motion, pairs=rows))
                ru, bu, rq, bq, equal, wins = summarize(rows, rays)
                print(f"{n:9} {motion:6} {ru:9.3f} {bu:8.3f} {rq:12.1f} {bq:12.1f} "
                      f"{equal if equal is not None else '-':>10} {wins}/{rounds}", flush=True)
    if args.json:
        args.json.write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    main()
