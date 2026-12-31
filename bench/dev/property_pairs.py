"""Compare two self-hosted dev compilers and their own native test runners."""

import argparse
from contextlib import ExitStack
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

ROOT = Path(__file__).resolve().parents[2]


def request(proc, source, text, repair, retry):
    source.write_text(text, encoding="utf-8")
    start = time.perf_counter_ns()
    proc.stdin.write(b"test\n")
    proc.stdin.flush()
    response = proc.stdout.readline()
    elapsed = time.perf_counter_ns() - start
    reply = json.loads(response)
    result = reply["result"]
    if reply["ok"] != repair or reply["diagnostics"]:
        raise RuntimeError(reply)
    if repair:
        if (result["tests"]["pass"] != 1 or result["property_cases"] != 100 or
                result.get("property_retries", 0) != int(retry)):
            raise RuntimeError(result)
        return elapsed, None
    prop = result["failures"][0]["prop"]
    if result["tests"]["fail"] != 1 or prop["replay"] != "0,1,1":
        raise RuntimeError(result)
    return elapsed, prop


def compare(args):
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["round", "phase", "before_ns", "after_ns"])
    samples = {"repair": [], "failure": []}
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
        sessions = []
        for name, compiler, root in (("before", args.before, args.before_root),
                                     ("after", args.compiler, args.kern_root)):
            project = shutil.copytree(ROOT / "examples/properties", Path(tmp) / name,
                                      ignore=shutil.ignore_patterns("kern.regressions"))
            proc = subprocess.Popen(
                [compiler.resolve(), "dev", "--stdio", "--affected"], cwd=project,
                stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                env=dict(os.environ, KERN_ROOT=str(root.resolve())))
            stack.enter_context(proc)
            stack.callback(proc.stdin.close)
            sessions.append((proc, project / "bytes.kern"))
        good = sessions[0][1].read_text(encoding="utf-8")
        bad = good.replace("second) << 8u32", "second) << 7u32")
        if bad == good:
            raise RuntimeError("bytes.pack edit anchor missing")
        for i in range(args.rounds + 2):
            for phase, text in (("repair", good), ("failure", bad)):
                results = [None, None]
                for j in (i % 2, 1 - i % 2):
                    results[j] = request(*sessions[j], text, phase == "repair", i > 0)
                if results[0][1] != results[1][1]:
                    raise RuntimeError(f"counterexample divergence: {results}")
                if i >= 2:
                    pair = (results[0][0], results[1][0])
                    samples[phase].append(pair)
                    writer.writerow([i - 1, phase, *pair])
        for proc, _ in sessions:
            proc.stdin.close()
            if proc.wait(timeout=10) != 0:
                raise RuntimeError("dev session failed at shutdown")
    for phase, pairs in samples.items():
        medians = [round(statistics.median(col) / 1e6, 3) for col in zip(*pairs)]
        print(phase, "median ms (before, after)", *medians, "candidate wins",
              sum(a > b for a, b in pairs), "of", len(pairs), file=sys.stderr)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--before", required=True, type=Path)
    parser.add_argument("--before-root", required=True, type=Path,
                        help="baseline tree supplying std, runtime and selfhost/test_runner.c")
    parser.add_argument("--compiler", required=True, type=Path)
    parser.add_argument("--kern-root", default=ROOT, type=Path)
    parser.add_argument("--rounds", default=8, type=int)
    options = parser.parse_args()
    if options.rounds < 1:
        parser.error("rounds must be positive")
    compare(options)
