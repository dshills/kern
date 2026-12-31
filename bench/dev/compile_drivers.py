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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("--reference", type=Path, required=True)
    parser.add_argument("--selfhost", type=Path, required=True)
    args = parser.parse_args()
    drivers = [args.reference.resolve(), args.selfhost.resolve()]
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["task", "pair", "reference_ns", "selfhost_ns"])
    with tempfile.TemporaryDirectory() as tmp:
        for task in ("check", "debug", "release"):
            samples = []
            for pair in range(7):
                times = [0, 0]
                for i in ((0, 1) if pair % 2 else (1, 0)):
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
