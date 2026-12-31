"""Compare fresh, repeated and reverted native launches in two Kern dev sessions."""
import argparse
import csv
import json
import os
from pathlib import Path
import statistics
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]


def request(proc, action, value):
    started = time.perf_counter_ns()
    proc.stdin.write((action + "\n").encode())
    proc.stdin.flush()
    reply = json.loads(proc.stdout.readline())
    elapsed = time.perf_counter_ns() - started
    result = reply["result"]
    if action == "run":
        valid = result["run"]["stdout"] == str(value) and result["run"]["status"] == 0
    else:
        valid = result["tests"]["pass"] == 1
    if not valid or not reply["ok"] or reply["diagnostics"]:
        raise RuntimeError(reply)
    return elapsed, result


def measure(args, action, writer):
    with tempfile.TemporaryDirectory() as tmp:
        project = Path(tmp)
        source = project / "app.kern"
        (project / "kern.mod").write_text('{"entry":"app.kern"}')
        (project / "app_test.kern").write_text(
            'module app\nfunc test_value() { expect(value() > 0u64) }\n')
        options = dict(cwd=project, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                       env=dict(os.environ, KERN_ROOT=str(ROOT)))
        with subprocess.Popen([args.before, "dev", "--stdio"], **options) as before, \
                subprocess.Popen([args.compiler, "dev", "--stdio"], **options) as after:
            samples = {"new": [], "rerun": [], "revert": []}
            for i in range(args.rounds + 1):
                pair = {phase: [0, 0] for phase in samples}
                for side in ([1, 0] if i % 2 else [0, 1]):
                    # Distinct constants prevent the first driver from warming
                    # the second driver's first launch of identical code.
                    value = args.seed + 4 * i + 2 * side
                    for phase, n in [("new", value), ("rerun", value),
                                     ("change", value + 1), ("revert", value)]:
                        if phase != "rerun":
                            source.write_text("module app\nfunc value() -> u64 { return %du64 }\n"
                                              "func main() { print_u64(value()) }\n" % n)
                        ns, result = request((before, after)[side], action, n)
                        if result["binary_reused"] != (phase == "rerun"):
                            raise RuntimeError((phase, result))
                        if side and bool(result.get("image_reused")) != (phase in ("rerun", "revert")):
                            raise RuntimeError((phase, result))
                        if phase != "change":
                            pair[phase][side] = ns
                if i:
                    for phase, row in pair.items():
                        writer.writerow([action, phase, i, *row])
                        samples[phase].append(row)
            for proc in (before, after):
                proc.stdin.close()
                if proc.wait(timeout=10):
                    raise RuntimeError("dev session failed")
            for phase, rows in samples.items():
                ms = [round(statistics.median(col) / 1e6, 3) for col in zip(*rows)]
                print(action, phase, "median ms before/after", *ms, file=sys.stderr)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--before", required=True, type=Path)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--rounds", type=int, default=12)
    parser.add_argument("--seed", type=int, default=100000)
    args = parser.parse_args()
    args.before = args.before.resolve()
    args.compiler = args.compiler.resolve()
    if args.rounds < 1 or args.seed < 1:
        parser.error("rounds and seed must be positive")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["action", "phase", "pair", "before_ns", "after_ns"])
    for action in ("run", "test"):
        measure(args, action, writer)
