"""Compare fresh and persistent native checks on disposable project copies."""
import argparse
import csv
import json
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PROJECTS = [
    ("examples/testing", "app_test.kern", "12u64", "13u64", "app.test_product"),
    ("selfhost", "resolve/dev.kern", "delay = 25u64", "delay = 26u64", "resolve.run_dev"),
]


def measure(compiler, runs, writer, project, filename, old, new, function):
    with tempfile.TemporaryDirectory() as tmp:
        # The syntax module is a relative symlink in the checkout. Include
        # its contents so the copied compiler has a complete module tree.
        root = shutil.copytree(ROOT / project, Path(tmp) / "project")
        path = root / filename
        original = path.read_text()
        assert original.count(old) == 1, (path, old)
        samples = []
        with subprocess.Popen([compiler, "dev", "--stdio"], cwd=root,
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            def request():
                start = time.perf_counter_ns()
                proc.stdin.write(b"check\n")
                proc.stdin.flush()
                line = proc.stdout.readline()
                elapsed = time.perf_counter_ns() - start
                reply = json.loads(line)
                assert reply["ok"] and not reply["diagnostics"], reply
                return elapsed, reply["result"]

            def fresh():
                start = time.perf_counter_ns()
                line = subprocess.check_output([compiler, "check"], cwd=root)
                elapsed = time.perf_counter_ns() - start
                reply = json.loads(line)
                assert reply["ok"] and not reply["diagnostics"], reply
                return elapsed

            request()
            fresh()
            for i in range(1, runs + 1):
                path.write_text(original.replace(old, new) if i % 2 else original)
                if i % 2:
                    cold = fresh()
                edit, changed = request()
                repeat, same = request()
                if not i % 2:
                    cold = fresh()
                assert changed.get("function") == function, changed
                assert changed["sequence"] == 2 * i, changed
                assert same["hits"] == same["modules"] > 0 and not same["rechecked"], same
                assert same["trees_reused"] == changed["trees_reused"] + 1, same
                samples.append((cold, edit, repeat))
                writer.writerow([project, i, cold, edit, repeat, changed["trees_reused"]])
            proc.stdin.close()
            assert proc.wait(timeout=10) == 0
        medians = [round(statistics.median(values) / 1e6, 3) for values in zip(*samples)]
        print(project, "median ms (fresh, edited, unchanged)", *medians, file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--rounds", type=int, default=16)
    args = parser.parse_args()
    if args.rounds <= 0:
        parser.error("--rounds must be positive")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["project", "round", "fresh_ns", "edited_ns", "unchanged_ns", "trees_reused"])
    for workload in PROJECTS:
        measure(args.compiler.resolve(), args.rounds, writer, *workload)


if __name__ == "__main__":
    main()
