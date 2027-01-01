"""Compare JIT test latency with and without idle runners on Apple silicon.

Run each session separately so background launches cannot slow its competitor.
Alternate session order across four blocks. Sleep outside each request timer.
Supply --baseline-compiler or --baseline-runner to compare two prewarmed
builds. Use --engine native with --baseline-compiler for a paired native
comparison without standby runners. Use --rerun-only to isolate a continuous
stream of unchanged tests. The selfhost workload reruns a single lexer test
with --affected over the compiler's entire source tree. When comparing test_runner.c changes, supply
--baseline-root for the old compiler support tree. Both sides always run
the benchmark sources from this checkout. Use --engine native --native-prewarm
to compare native property startup with and without speculative launches.
"""
import argparse
import os
import platform
from pathlib import Path
import shutil
import statistics
import subprocess
import tempfile
import time

from jit_tests import ROOT, WORKLOADS, normal, request


# Unmodified example projects. Check counts as well as verdicts so a
# regression that silently omits generated cases cannot look faster.
EXAMPLES = ("properties", "property_lab")
PROPERTY_COUNTS = {"properties": (1, 100), "property_lab": (5, 400), "props-4x25": (4, 100)}


def session(args, name, compiler, runner, enabled, root):
    if name == "selfhost":
        phases, flags = [], ["--affected", "--run=^front.test_bad_lexeme$"]
    elif name in EXAMPLES:
        phases, flags = [], []
    else:
        phases, flags, prepare = WORKLOADS[name]
    command = [compiler, "dev", "--stdio", f"--engine={args.engine}", *flags]
    env = dict(os.environ, KERN_ROOT=str(root))
    if args.engine == "jit":
        env.update(KERN_DEV_JIT=str(runner), KERN_DEV_JIT_PREWARM=str(enabled))
    elif args.native_prewarm:
        env["KERN_DEV_NATIVE_PREWARM"] = str(enabled)
    samples = {"rerun": []} if args.rerun_only else {phase: [] for phase in phases + ["rerun"]}
    replies = []
    with tempfile.TemporaryDirectory() as tmp:
        if name == "selfhost":
            shutil.copytree(ROOT / "selfhost", tmp, dirs_exist_ok=True)
        elif name in EXAMPLES:
            shutil.copytree(ROOT / "examples" / name, tmp, dirs_exist_ok=True)
        else:
            edit = prepare(Path(tmp))
            if args.rerun_only:
                # Start from a passing project, including krg's repaired body.
                edit(150000, phases[-1])
        with subprocess.Popen(command, cwd=tmp, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            try:
                for i in range(args.rounds + 2):
                    for j, phase in enumerate(samples):
                        if phase != "rerun":
                            edit(150000 + 8 * i + j, phase)
                        if args.gap_ms:
                            time.sleep(args.gap_ms / 1000)
                        # The first request in an unedited project builds its image.
                        first = (args.rerun_only or not phases) and i == 0
                        ns, reply = request(proc, args.engine, "edit" if first else phase)
                        if name == "selfhost" and reply["result"]["tests"]["pass"] != 1:
                            raise RuntimeError(f"expected one compiler test: {reply}")
                        if name in PROPERTY_COUNTS:
                            result = reply["result"]
                            counts = (result["tests"]["pass"], result["property_cases"])
                            if counts != PROPERTY_COUNTS[name]:
                                raise RuntimeError(f"{name}: unexpected test or case count: {reply}")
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
    baseline = args.baseline_compiler or args.baseline_runner or args.baseline_root
    labels = ("baseline", "candidate") if baseline else ("off", "on")
    variants = [(args.baseline_compiler or args.compiler,
                 args.baseline_runner or args.runner, int(bool(baseline)), args.baseline_root or args.root),
                (args.compiler, args.runner, 1, args.root)]
    results = [{}, {}]
    for block in range(4):
        reference = None
        for index in (block % 2, 1 - block % 2):
            samples, replies = session(args, name, *variants[index])
            if reference is not None and reference != replies:
                raise RuntimeError(f"{name} block {block}: {args.engine} results differ")
            reference = replies
            for phase, values in samples.items():
                results[index].setdefault(phase, []).extend(values)
    for phase, left in results[0].items():
        right = results[1][phase]
        wins = sum(b < a for a, b in zip(left, right))
        print(f"{name} {phase}: median ms {labels[0]} {statistics.median(left):.3f} "
              f"{labels[1]} {statistics.median(right):.3f}, faster {wins}/{len(left)}", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--native-prewarm", action="store_true", help="compare native property prewarming off and on")
    parser.add_argument("--engine", choices=("jit", "native"), default="jit")
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--runner", type=Path, default=ROOT / "dist/bootstrap/kern-jit-runner")
    parser.add_argument("--root", type=Path, default=ROOT, help="compiler support tree for both variants unless overridden")
    parser.add_argument("--baseline-root", type=Path, help="separate reference support tree, including selfhost/test_runner.c")
    parser.add_argument("--baseline-compiler", type=Path, help="reference compiler (prewarmed in JIT mode)")
    parser.add_argument("--baseline-runner", type=Path, help="reference runner with prewarming enabled")
    parser.add_argument("--rerun-only", action="store_true", help="build once and repeat unchanged test requests")
    parser.add_argument("--workloads", nargs="+", choices=[*WORKLOADS, *EXAMPLES, "selfhost"], default=["tests-4", "krg", "tests-64"])
    parser.add_argument("--rounds", type=int, default=6, help="measured rounds per block")
    parser.add_argument("--gap-ms", type=int, default=0)
    args = parser.parse_args()
    if args.native_prewarm:
        if args.engine != "native" or args.baseline_compiler or args.baseline_root or args.baseline_runner:
            parser.error("--native-prewarm requires --engine native and no baseline overrides")
        if platform.system() != "Darwin" or platform.machine() != "arm64":
            parser.error("native property prewarming requires Apple silicon")
    elif args.engine == "native" and (not (args.baseline_compiler or args.baseline_root) or args.baseline_runner):
        parser.error("native comparisons require --baseline-compiler or --baseline-root and omit --baseline-runner")
    args.root = args.root.resolve()
    if args.baseline_root:
        args.baseline_root = args.baseline_root.resolve()
    args.compiler = args.compiler.resolve()
    args.runner = args.runner.resolve()
    if args.baseline_compiler:
        args.baseline_compiler = args.baseline_compiler.resolve()
    if args.baseline_runner:
        args.baseline_runner = args.baseline_runner.resolve()
    if args.rounds < 1 or args.gap_ms < 0:
        parser.error("rounds must be positive and gap nonnegative")
    for workload in args.workloads:
        compare(args, workload)
