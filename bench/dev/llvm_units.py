"""Collect Clang time traces for individual LLVM units of a native Kern build."""

import argparse
import csv
import json
import os
from pathlib import Path
import re
import shutil
import statistics
import subprocess
import sys
import tempfile


# Only instrument program objects. Keep C runtime jobs, probes and the linker
# untouched. Preserve the input after Kern removes its private build directory.
WRAPPER = """#!/bin/sh
set -eu
for arg do
    case "$arg" in
        *program.ll*.o.ll)
            file="$UNIT_DIR/${arg##*/}"
            ln "$arg" "$file" 2>/dev/null || cp "$arg" "$file"
            exec "$UNIT_CLANG" -ftime-trace="$file.json" "$@" ;;
    esac
done
exec "$UNIT_CLANG" "$@"
"""


def trace_row(path):
    ir = path.read_bytes()
    events = json.loads(Path(str(path) + ".json").read_bytes())["traceEvents"]
    # Total events already aggregate passes. Summing nested spans double counts.
    times = {e["name"]: e["dur"] for e in events if e["name"].startswith("Total ")}
    unit = int(re.fullmatch(r"program\.ll(\d+)\.o\.ll", path.name)[1])
    return (unit, len(ir), ir.count(b"define hidden "), ir.count(b"define available_externally "),
            times["Total ExecuteCompiler"], times.get("Total Optimizer", 0),
            times.get("Total CodeGenPasses", 0), times.get("Total SLPVectorizerPass", 0),
            times.get("Total InlinerPass", 0), times.get("Total InstCombinePass", 0),
            times.get("Total LoopVectorizePass", 0))


def profile(args, directory, env, compiler):
    directory.mkdir()
    exe = directory / "product"
    subprocess.run([compiler, "build", "--opt=" + args.opt, "-o", exe, args.source],
                   env=dict(env, UNIT_DIR=str(directory)), stdout=subprocess.PIPE, check=True)
    if args.expect is not None:
        output = subprocess.check_output([exe]).strip()
        if output != args.expect.encode():
            raise ValueError(f"unexpected output from {exe}: {output!r}")
    rows = sorted(trace_row(p) for p in directory.glob("program.ll*.o.ll"))
    if len(rows) < 2 or [r[0] for r in rows] != list(range(len(rows))):
        raise ValueError("expected a split native build with consecutive LLVM unit IDs")
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("--selfhost", type=Path, required=True)
    parser.add_argument("--reference", type=Path)
    parser.add_argument("--rounds", type=int, default=5)
    parser.add_argument("--opt", choices=("release", "debug"), default="release")
    parser.add_argument("--expect", help="execute each build and check its stripped stdout")
    args = parser.parse_args()
    clang = shutil.which("clang")
    if not clang or args.rounds < 1:
        parser.error("need clang on PATH and at least one round")
    drivers = [("selfhost", args.selfhost.resolve())]
    if args.reference:
        drivers.insert(0, ("reference", args.reference.resolve()))
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["driver", "round", "unit", "ir_bytes", "definitions", "imports",
                     "clang_us", "optimizer_us", "codegen_us", "slp_us",
                     "inliner_us", "instcombine_us", "loop_vectorize_us"])
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        wrapper = root / "clang"
        wrapper.write_text(WRAPPER)
        wrapper.chmod(0o700)
        env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"],
                   UNIT_CLANG=os.path.abspath(clang), XDG_CACHE_HOME=str(root / "cache"),
                   KERN_NO_RUNTIME_CACHE="")
        for i in range(args.rounds + 1):
            for name, compiler in (drivers if i % 2 == 0 else drivers[::-1]):
                with tempfile.TemporaryDirectory(dir=root) as work:
                    rows = profile(args, Path(work) / "trace", env, compiler)
                if not i:  # discard one warmup per compiler
                    continue
                writer.writerows((name, i, *row) for row in rows)
                times = [row[4] / 1000 for row in rows]
                print(name, i, "units", len(rows), "min/median/max ms",
                      round(min(times)), round(statistics.median(times)), round(max(times)),
                      file=sys.stderr)


if __name__ == "__main__":
    main()
