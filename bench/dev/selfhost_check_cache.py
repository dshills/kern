"""Compare fresh, edited and unchanged checks across separate Kern processes."""
import argparse
import csv
import json
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import sys
import tempfile
import time

from selfhost import PROJECTS, ROOT


def measure(compiler, rounds, writer, project, filename, old, *_):
    with tempfile.TemporaryDirectory() as tmp:
        root = shutil.copytree(ROOT / project, Path(tmp) / "project")
        cache = Path(tmp) / "cache"
        path = root / filename
        original = path.read_text()
        if original.count(old) != 1 or not old.endswith("u64"):
            raise ValueError(f"expected one editable integer in {path}")
        env = dict(os.environ, KERN_ROOT=str(ROOT))

        def check(cached):
            command = [compiler, "check"]
            if cached:
                command.append(f"--cache={cache}")
            start = time.perf_counter_ns()
            data = subprocess.check_output(command, cwd=root, stdin=subprocess.DEVNULL, env=env)
            elapsed = time.perf_counter_ns() - start
            reply = json.loads(data)
            if not reply["ok"] or reply["diagnostics"]:
                raise ValueError(reply)
            return elapsed, data

        _, expected = check(False)
        _, initial = check(True)
        if initial != expected or not list(cache.glob("kern-check-v1/*.graph")):
            raise ValueError("cache did not populate correctly")
        samples = []
        for i in range(1, rounds + 1):
            # Use a different literal on every edit to avoid recycling an
            # older module entry. Only the last two digits change for i < 100.
            prefix, _, _ = old.rpartition(" ")
            value = (prefix + " " if prefix else "") + f"{1000 + i}u64"
            path.write_text(original.replace(old, value))
            if i % 2:
                fresh, plain = check(False)
            edited, changed = check(True)
            repeat, same = check(True)
            if not i % 2:
                fresh, plain = check(False)
            if not plain == changed == same == expected:
                raise ValueError(f"{project} round {i} responses differ")
            samples.append((fresh, edited, repeat))
            writer.writerow([project, i, fresh, edited, repeat])
        medians = [round(statistics.median(col) / 1e6, 3) for col in zip(*samples)]
        print(project, "median ms (fresh, edited, unchanged)", *medians, file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--rounds", type=int, default=16)
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("--rounds must be positive")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["project", "round", "fresh_ns", "edited_ns", "unchanged_ns"])
    for work in PROJECTS:
        measure(args.compiler.resolve(), args.rounds, writer, *work)


if __name__ == "__main__":
    main()
