"""Pair fresh compiler processes on the scale-1 Kern compile stress source."""
import argparse
import csv
from pathlib import Path
import statistics
import subprocess
import sys
import tempfile
import time


def measure(driver, task, source, output):
    args = ["check"] if task == "check" else ["build", "--opt=" + task, "-o", output]
    start = time.perf_counter_ns()
    subprocess.run([driver, *args, source], check=True, stdout=subprocess.PIPE)
    elapsed = time.perf_counter_ns() - start
    if task != "check":
        result = subprocess.check_output([output]).strip()
        if result != b"checksum=12749891652333117353":
            raise ValueError(f"{output} produced {result!r}")
    return elapsed


def runtime_programs(drivers, source, directory):
    # Keep the compile benchmark unchanged. Feed the checksum back into
    # the next iteration so LLVM cannot hoist the entire computation.
    text = source.read_text()
    start = "    a := run_generics(seed)"
    end = "    checksum := mix64(mix64(a, b), mix64(c, d))"
    if text.count(start) != 1 or text.count(end) != 1:
        raise ValueError("expected the scale-1 Kern compile stress generator output")
    loop = text.replace(start, "    for round in 0usize..512usize {\n" + start)
    loop = loop.replace(end, end.replace("checksum :=", "seed =") + "\n    }\n    checksum := seed")
    path = directory / "loop.kern"
    path.write_text(loop)
    programs = []
    for i, driver in enumerate(drivers):
        output = directory / f"loop-{i}"
        subprocess.run([driver, "build", "--opt=release", "-o", output, path], check=True)
        programs.append(output)
    return programs


def execute(program):
    start = time.perf_counter_ns()
    result = subprocess.check_output([program]).strip()
    elapsed = time.perf_counter_ns() - start
    if result != b"checksum=7807622276071176027":
        raise ValueError(f"{program} produced {result!r}")
    return elapsed


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("--reference", type=Path, required=True)
    parser.add_argument("--selfhost", type=Path, required=True)
    parser.add_argument("--runtime", action="store_true",
                        help="also time 24 pairs of release executables running 512 iterations")
    args = parser.parse_args()
    drivers = [args.reference.resolve(), args.selfhost.resolve()]
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["task", "pair", "reference_ns", "selfhost_ns"])
    with tempfile.TemporaryDirectory() as tmp:
        tasks = ["check", "debug", "release"]
        if args.runtime:
            tasks.append("runtime")
        for task in tasks:
            programs = runtime_programs(drivers, args.source, Path(tmp)) if task == "runtime" else None
            samples = []
            rounds = 24 if programs else 6
            for pair in range(rounds + 1):
                times = [0, 0]
                for i in ((0, 1) if pair % 2 else (1, 0)):
                    if programs:
                        times[i] = execute(programs[i])
                    else:
                        output = Path(tmp) / f"{task}-{pair}-{i}"
                        times[i] = measure(drivers[i], task, args.source, output)
                if pair:  # discard the warmup pair
                    samples.append(times)
                    writer.writerow([task, pair, *times])
                    sys.stdout.flush()
            medians = [round(statistics.median(s) / 1e6, 3) for s in zip(*samples)]
            print(task, "median ms (reference, self-hosted)", *medians, file=sys.stderr)


if __name__ == "__main__":
    main()
