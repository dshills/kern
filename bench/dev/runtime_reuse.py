"""Measure fresh application builds with reference, empty and warm runtime storage."""

import argparse
import csv
import itertools
import os
from pathlib import Path
import statistics
import subprocess
import sys
import tempfile
import time


def build(driver, source, level, output, cache, expected):
    env = dict(os.environ, XDG_CACHE_HOME=str(cache), KERN_NO_RUNTIME_CACHE="")
    args = [driver, "build", "--opt=" + level, "-o", output, source]
    start = time.perf_counter_ns()
    subprocess.run(args, check=True, stdout=subprocess.PIPE, env=env)
    elapsed = time.perf_counter_ns() - start
    result = subprocess.check_output([output]).strip()
    if result != expected:
        raise ValueError(f"{output} produced {result!r}")
    return elapsed


def measure(writer, drivers, directory, name, source, expected, level):
    # Prime the warm case separately. A fresh output path and no --cache
    # force a new application compilation and link on every invocation.
    warm = directory / "warm"
    build(drivers[1], source, level, directory / "prime", warm, expected)
    samples = []
    for i, order in enumerate(itertools.permutations(range(3))):
        values = [0, 0, 0]
        caches = [directory / f"reference-{i}", directory / f"cold-{i}", warm]
        for j in order:
            out = directory / f"app-{i}-{j}"
            values[j] = build(drivers[j], source, level, out, caches[j], expected)
            if j:
                entries = list((caches[j] / "kern-runtime-v1").glob("*.obj"))
                if len(entries) != 1 or (caches[j] / "kern-llvm-v1").exists():
                    raise ValueError(f"unexpected cache contents in {caches[j]}")
        writer.writerow([name, level, i + 1, *values])
        samples.append(values)
    print(name, level, "median ms (reference, cold, warm)",
          *[round(statistics.median(v) / 1e6, 3) for v in zip(*samples)], file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("stress", type=Path)
    parser.add_argument("--reference", type=Path, required=True)
    parser.add_argument("--selfhost", type=Path, required=True)
    args = parser.parse_args()
    drivers = [args.reference.resolve(), args.selfhost.resolve(), args.selfhost.resolve()]
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["program", "opt", "round", "reference_ns", "cold_ns", "warm_ns"])
    for name, source, expected in [
        ("sum", Path("examples/selfhost_ir/main.kern"), b"sum = 50"),
        ("stress", args.stress, b"checksum=12749891652333117353"),
    ]:
        for level in ["debug", "release"]:
            with tempfile.TemporaryDirectory() as tmp:
                measure(writer, drivers, Path(tmp), name, source, expected, level)


if __name__ == "__main__":
    main()
