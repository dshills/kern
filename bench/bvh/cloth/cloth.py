"""Run from any directory with Python 3 on a 64-bit POSIX host."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
sys.path.insert(0, str(HERE.parent / "refit"))
from refit import summarize


def compile_bench(work):
    subprocess.run(["go", "build", "-buildvcs=false", "-o", work / "kern", "./cmd/kern"],
                   cwd=ROOT, check=True)
    subprocess.run([work / "kern", "build", "--opt=release", "-o", work / "bench", HERE / "cloth.kern"],
                   cwd=ROOT, check=True)
    return work / "bench"


def parse(output, rounds, rays):
    rows = []
    sums = []
    for line in output.splitlines():
        index, hits, triangles, ru, bu, rq, bq = map(int, line.split())
        if (index != len(rows) or not 0 < hits < rays or triangles < 0
                or (rows and hits != rows[0][0]) or min(ru, bu, rq, bq) <= 0):
            raise ValueError(f"invalid pair: {line}")
        sums.append(triangles)
        rows.append((hits, ru, bu, rq, bq))
    if len(rows) != rounds:
        raise ValueError("incomplete run")
    return rows, sums


def run(binary, side, rays, rounds, peak):
    args = [time.CLOCK_THREAD_CPUTIME_ID, side, rays, rounds, peak]
    return parse(subprocess.check_output([binary, *map(str, args)], text=True), rounds, rays)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--smoke", action="store_true")
    parser.add_argument("--rays", type=int)
    parser.add_argument("--rounds", type=int)
    parser.add_argument("--repeat", type=int, default=1, help="independent cycles per case")
    parser.add_argument("--json", type=Path, help="save raw pairs")
    args = parser.parse_args()
    rounds = args.rounds if args.rounds is not None else (2 if args.smoke else 12)
    rays = args.rays if args.rays is not None else (256 if args.smoke else 16384)
    if args.repeat < 1:
        parser.error("repeat must be positive")
    if rounds < 2 or rounds % 2 or rays < 128:
        parser.error("use positive even rounds and at least 128 rays")
    digest = hashlib.sha256((ROOT / "std/bvh.kern").read_bytes()).hexdigest()
    report = dict(bvh=digest, rounds=rounds, repeat=args.repeat, rays=rays, cases=[])
    with tempfile.TemporaryDirectory() as tmp:
        binary = compile_bench(Path(tmp))
        print("triangles motion  refit_ms build_ms refit_ns/ray build_ns/ray equal_rays build_wins")
        for side in ([32] if args.smoke else [64, 128]):
            for peak in (30, 165):
                rows = []
                sums = []
                for _ in range(args.repeat):
                    cycle, ids = run(binary, side, rays, rounds, peak)
                    if sums and ids != sums:
                        raise ValueError("triangle sums changed across repetitions")
                    sums = ids
                    rows.extend(cycle)
                motion = "fold" if peak == 165 else "bend"
                n = 2 * side * side
                report["cases"].append(dict(triangles=n, motion=motion, peak_degrees=peak,
                                            triangle_sums=sums, pairs=rows))
                ru, bu, rq, bq, equal, wins = summarize(rows, rays)
                print(f"{n:9} {motion:6} {ru:9.3f} {bu:8.3f} {rq:12.1f} {bq:12.1f} "
                      f"{equal if equal is not None else '-':>10} {wins}/{len(rows)}", flush=True)
    if args.json:
        args.json.write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    main()
