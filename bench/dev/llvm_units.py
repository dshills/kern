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

import llvm_functions


# Only instrument program objects. Keep C runtime jobs, probes and the linker
# untouched. Preserve the input after Kern removes its private build directory.
WRAPPER = """#!/bin/sh
set -eu
for arg do
    case "$arg" in
        *program.ll*.o.ll)
            file="$UNIT_DIR/${arg##*/}"
            ln "$arg" "$file" 2>/dev/null || cp "$arg" "$file"
            if [ -n "$UNIT_PHI_BUDGET" ]; then
                set -- -mllvm "-slp-phi-vectorization-budget=$UNIT_PHI_BUDGET" "$@"
            fi
            if [ "$UNIT_DETAIL" = 1 ]; then set -- -ftime-trace-granularity=0 "$@"; fi
            exec "$UNIT_CLANG" -ftime-trace="$file.json" "$@" ;;
    esac
done
exec "$UNIT_CLANG" "$@"
"""


def trace_row(path, functions=None):
    ir = path.read_bytes()
    events = json.loads(Path(str(path) + ".json").read_bytes())["traceEvents"]
    # Total events already aggregate passes. Summing nested spans double counts.
    times = {e["name"]: e["dur"] for e in events if e["name"].startswith("Total ")}
    unit = int(re.fullmatch(r"program\.ll(\d+)\.o\.ll", path.name)[1])
    detail = functions.add_unit(unit, ir, events) if functions is not None else ()
    definitions = llvm_functions.DEFINITION.findall(ir)
    imports = sum(bool(imported) for imported, _ in definitions)
    return (unit, len(ir), len(definitions) - imports, imports,
            times["Total ExecuteCompiler"], times.get("Total Optimizer", 0),
            times.get("Total CodeGenPasses", 0), times.get("Total SLPVectorizerPass", 0),
            times.get("Total InlinerPass", 0), times.get("Total InstCombinePass", 0),
            times.get("Total LoopVectorizePass", 0), *detail)


def profile(args, directory, env, compiler, functions):
    directory.mkdir()
    exe = directory / "product"
    project = args.source.is_dir()
    command = [compiler, "build", "--opt=" + args.opt, "-o", exe]
    if not project:
        command.append(args.source)
    cwd = args.source if project else None
    subprocess.run(command, cwd=cwd, env=dict(env, UNIT_DIR=str(directory)),
                   stdout=subprocess.PIPE, check=True)
    if args.expect is not None:
        output = subprocess.check_output([exe], cwd=cwd).strip()
        if output != args.expect.encode():
            raise ValueError(f"unexpected output from {exe}: {output!r}")
    rows = sorted(trace_row(p, functions) for p in directory.glob("program.ll*.o.ll"))
    if len(rows) < 2 or [r[0] for r in rows] != list(range(len(rows))):
        raise ValueError("expected a split native build with consecutive LLVM unit IDs")
    return rows


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="Kern file or project directory")
    parser.add_argument("--selfhost", type=Path, required=True)
    parser.add_argument("--reference", type=Path)
    parser.add_argument("--rounds", type=int, default=5)
    parser.add_argument("--opt", choices=("release", "debug"), default="release")
    parser.add_argument("--slp-phi-budget", type=int,
                        help="set LLVM's PHI search budget for both drivers' release IR jobs")
    parser.add_argument("--expect", help="execute each build and check its stripped stdout")
    parser.add_argument("--functions", type=Path, metavar="CSV",
                        help="record detailed traces and write median function costs to CSV")
    args = parser.parse_args()
    clang = shutil.which("clang")
    if not clang or args.rounds < 1:
        parser.error("need clang on PATH and at least one round")
    if args.slp_phi_budget is not None:
        if args.slp_phi_budget <= 0 or args.opt != "release":
            parser.error("--slp-phi-budget requires a positive integer and a release build")
        print("SLP PHI budget:", args.slp_phi_budget, file=sys.stderr)
    elif args.opt == "release" and sys.platform == "darwin" and re.fullmatch(
            r"/opt/homebrew/Cellar/llvm/23[.][^/]+/bin/clang-23", os.path.realpath(clang)):
        print("The Clang wrapper disables Kern's Homebrew 23 PHI budget. "
              "Use --slp-phi-budget to reproduce the driver's setting.", file=sys.stderr)
    drivers = [("selfhost", args.selfhost.resolve())]
    if args.reference:
        drivers.insert(0, ("reference", args.reference.resolve()))
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["driver", "round", "unit", "ir_bytes", "definitions", "imports",
                     "clang_us", "optimizer_us", "codegen_us", "slp_us",
                     "inliner_us", "instcombine_us", "loop_vectorize_us",
                     *(llvm_functions.UNIT_FIELDS if args.functions else [])])
    samples = {name: [] for name, _ in drivers}
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        wrapper = root / "clang"
        wrapper.write_text(WRAPPER)
        wrapper.chmod(0o700)
        env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"],
                   UNIT_CLANG=os.path.abspath(clang), XDG_CACHE_HOME=str(root / "cache"),
                   KERN_NO_RUNTIME_CACHE="", UNIT_DETAIL="1" if args.functions else "0",
                   UNIT_PHI_BUDGET=str(args.slp_phi_budget or ""))
        for i in range(args.rounds + 1):
            for name, compiler in (drivers if i % 2 == 0 else drivers[::-1]):
                functions = llvm_functions.Functions() if args.functions and i else None
                with tempfile.TemporaryDirectory(dir=root) as work:
                    rows = profile(args, Path(work) / "trace", env, compiler, functions)
                if not i:  # discard one warmup per compiler
                    continue
                if functions is not None:
                    samples[name].append(list(functions.rows()))
                writer.writerows((name, i, *row) for row in rows)
                times = [row[4] / 1000 for row in rows]
                print(name, i, "units", len(rows), "min/median/max ms",
                      round(min(times)), round(statistics.median(times)), round(max(times)),
                      file=sys.stderr)
    if args.functions:
        with args.functions.open("w", newline="", encoding="utf-8") as stream:
            writer = csv.writer(stream, lineterminator="\n")
            writer.writerow(["driver", *llvm_functions.FIELDS])
            for name, _ in drivers:
                llvm_functions.report(writer, name, samples[name])


if __name__ == "__main__":
    main()
