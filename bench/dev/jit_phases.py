"""Measure ordinary JIT test linking and launch overlap on Apple silicon.

Use jit_standby.py for uninstrumented comparisons. Here every runner appends
one row before entering the test, so wall time includes tracing overhead.
"""
import argparse
import os
from pathlib import Path
from statistics import median
import subprocess
import tempfile
import time

from jit_tests import ROOT, WORKLOADS, normal, request

PHASES = "map parse symbols slots place resolve fill protect monitor".split()
COUNTS = {"krg-all": 12, "tests-4": 4, "tests-64": 64}


def read_rows(stream, count):
    rows = []
    for line in stream.readlines():
        standby, *times = map(int, line.split())
        if (not line.endswith(b"\n") or standby not in (0, 1) or
                len(times) != len(PHASES) + 1 or times != sorted(times)):
            raise ValueError(f"invalid runner trace: {line!r}")
        rows.append((standby, times))
    if len(rows) != count:
        raise ValueError(f"expected {count} traces, got {len(rows)}")
    return rows


def summarize(samples):
    def us(values):
        return f"{median(values) / 1000:.1f}"

    print("Median microseconds per runner")
    print("group count", *PHASES, "total")
    groups = {"standby": [], "cold": [], "last-ready": []}
    spans, starts = [], []
    for _, rows in samples:
        for standby, times in rows:
            groups["standby" if standby else "cold"].append(times)
        last = max((times for _, times in rows), key=lambda t: t[-1])
        groups["last-ready"].append(last)
        first = min(times[0] for _, times in rows)
        spans.append(last[-1] - first)
        starts.append(max(times[0] for _, times in rows) - first)
    for name, group in groups.items():
        if group:
            phases = [us(t[i+1] - t[i] for t in group) for i in range(len(PHASES))]
            print(name, len(group), *phases, us(t[-1] - t[0] for t in group))
    print("Median microseconds per request")
    print("first to last map start", us(starts))
    print("first map to last ready", us(spans))
    print("wall including tracing", us(elapsed for elapsed, _ in samples))


def measure(args, tmp):
    runner = tmp / "runner"
    subprocess.run([ROOT / "tools/kern-jit-runner/build.sh", "--profile", runner], check=True)
    log = tmp / "trace"
    project = tmp / "project"
    project.mkdir()
    _, flags, prepare = WORKLOADS[args.workload]
    prepare(project)(1000, "repair")
    count = COUNTS[args.workload]
    env = dict(os.environ, KERN_ROOT=str(ROOT), KERN_DEV_JIT=str(runner),
               KERN_DEV_JIT_PREWARM=str(int(not args.cold)), KERN_JIT_PROFILE_LOG=str(log))
    cmd = [args.compiler.resolve(), "dev", "--stdio", "--engine=jit", *flags]
    samples = []
    with log.open("w+b") as stream, subprocess.Popen(
            cmd, cwd=project, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        try:
            for i in range(args.rounds + 2):
                if i and args.gap_ms:
                    time.sleep(args.gap_ms / 1000)
                elapsed, reply = request(proc, "jit", "rerun" if i else "edit")
                rows = read_rows(stream, count)
                if args.cold and any(standby for standby, _ in rows):
                    raise RuntimeError("standby helper used with prewarming disabled")
                if reply["result"].pop("sequence") != i + 1 or reply["result"]["tests"]["pass"] != count:
                    raise RuntimeError(reply)
                if i == 1:
                    reference = normal(reply)
                if i >= 2:
                    if normal(reply) != reference:
                        raise RuntimeError("rerun changed results")
                    samples.append((elapsed, rows))
            proc.stdin.close()
            if proc.wait(timeout=10):
                raise RuntimeError("dev session failed")
        finally:
            if proc.poll() is None:
                proc.kill()
    return samples


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--workload", choices=COUNTS, default="krg-all")
    parser.add_argument("--rounds", type=int, default=30)
    parser.add_argument("--gap-ms", type=int, default=0)
    parser.add_argument("--cold", action="store_true", help="disable standby helpers")
    options = parser.parse_args()
    if options.rounds < 1 or options.gap_ms < 0:
        parser.error("need positive rounds and a nonnegative gap")
    with tempfile.TemporaryDirectory() as directory:
        summarize(measure(options, Path(directory).resolve()))
