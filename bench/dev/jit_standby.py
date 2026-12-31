"""Compare JIT test latency with and without idle runners on Apple silicon.

Run each session separately so background launches cannot slow its competitor.
Alternate session order across four blocks. Sleep outside each request timer.
"""
import argparse
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import tempfile
import time

from jit_tests import ROOT, WORKLOADS, normal, request


# Unmodified example projects. Check counts as well as verdicts so a
# regression that silently omits generated cases cannot look faster.
EXAMPLES = {"properties": 100, "property_lab": 400}


def session(args, name, enabled):
    if name in EXAMPLES:
        phases, flags = [], []
    else:
        phases, flags, prepare = WORKLOADS[name]
    command = [args.compiler, "dev", "--stdio", "--engine=jit", *flags]
    env = dict(os.environ, KERN_ROOT=str(ROOT), KERN_DEV_JIT=str(args.runner),
               KERN_DEV_JIT_PREWARM=str(enabled))
    samples = {phase: [] for phase in phases + ["rerun"]}
    replies = []
    with tempfile.TemporaryDirectory() as tmp:
        if name in EXAMPLES:
            shutil.copytree(ROOT / "examples" / name, tmp, dirs_exist_ok=True)
        else:
            edit = prepare(Path(tmp))
        with subprocess.Popen(command, cwd=tmp, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            try:
                for i in range(args.rounds + 2):
                    for j, phase in enumerate(samples):
                        if phase != "rerun":
                            edit(150000 + 8 * i + j, phase)
                        if args.gap_ms:
                            time.sleep(args.gap_ms / 1000)
                        # The first request in an unedited project builds its image.
                        first = name in EXAMPLES and i == 0
                        ns, reply = request(proc, "jit", "edit" if first else phase)
                        if name in EXAMPLES and reply["result"]["property_cases"] != EXAMPLES[name]:
                            raise RuntimeError(f"{name}: unexpected case count: {reply}")
                        replies.append(reply)
                        if i >= 2:
                            samples[phase].append(ns / 1e6)
                proc.stdin.close()
                if proc.wait(timeout=10):
                    raise RuntimeError("dev session failed")
            finally:
                if proc.poll() is None:
                    proc.kill()
    return samples, normal(replies)


def compare(args, name):
    results = [{}, {}]
    for block in range(4):
        reference = None
        for enabled in (block % 2, 1 - block % 2):
            samples, replies = session(args, name, enabled)
            if reference is not None and reference != replies:
                raise RuntimeError(f"{name} block {block}: JIT results differ")
            reference = replies
            for phase, values in samples.items():
                results[enabled].setdefault(phase, []).extend(values)
    for phase, cold in results[0].items():
        warm = results[1][phase]
        wins = sum(b < a for a, b in zip(cold, warm))
        print(f"{name} {phase}: median ms off {statistics.median(cold):.3f} "
              f"on {statistics.median(warm):.3f}, faster {wins}/{len(cold)}", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--runner", type=Path, default=ROOT / "dist/bootstrap/kern-jit-runner")
    parser.add_argument("--workloads", nargs="+", choices=[*WORKLOADS, *EXAMPLES], default=["tests-4", "krg", "tests-64"])
    parser.add_argument("--rounds", type=int, default=6, help="measured rounds per block")
    parser.add_argument("--gap-ms", type=int, default=0)
    args = parser.parse_args()
    args.compiler = args.compiler.resolve()
    args.runner = args.runner.resolve()
    if args.rounds < 1 or args.gap_ms < 0:
        parser.error("rounds must be positive and gap nonnegative")
    for workload in args.workloads:
        compare(args, workload)
