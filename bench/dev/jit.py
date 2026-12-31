"""Compare native and in-memory application runs after source edits.

One compiler, two persistent sessions. Each pair makes the same kind of edit
with different constants, so neither engine can launch the other's program.
Set KERN_LLVM_WORKER and KERN_DEV_LINKER to give both the warm toolchain.
"""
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
import time

ROOT = Path(__file__).resolve().parents[2]
ENGINES = ("native", "jit")
# Name, source directory, entry file, arguments.
WORKLOADS = {
    "small": (None, "app.kern", []),
    "klisp": ("examples/klisp", "klisp.kern", []),
    "kawk": ("examples/kawk", "kawk.kern", ["BEGIN { print 6 * 7 }"]),
    "krg": ("tools/krg", "main.kern", ["func main", "main.kern"]),
}


def prepare(name, project):
    source, entry, arguments = WORKLOADS[name]
    if source is None:
        text = 'module app\nimport "std/io"\nfunc main() {\n    print_u64(42u64)\n}\n'
        (project / "kern.mod").write_text('{"entry":"app.kern"}')
    else:
        shutil.copytree(ROOT / source, project, dirs_exist_ok=True, ignore=shutil.ignore_patterns("*_test.kern"))
        if not (project / "kern.mod").exists():
            (project / "kern.mod").write_text(json.dumps({"entry": entry}))
        text = (project / entry).read_text()
    head = re.search(r"^func main\(\)[^\n]*\{$", text, re.M)
    if not head:
        raise RuntimeError("no main in " + entry)

    def edit(value):
        # Reached on every run. Never true.
        probe = "\n    if io.args().len() == %dusize { return%s }" % (
            value, " 0i32" if "->" in head.group() else "")
        (project / entry).write_text(text[:head.end()] + probe + text[head.end():])

    return edit, arguments


def request(proc, engine, arguments):
    line = json.dumps({"engine": engine, "args": arguments})
    started = time.perf_counter_ns()
    proc.stdin.write(("run " + line + "\n").encode())
    proc.stdin.flush()
    reply = json.loads(proc.stdout.readline())
    elapsed = time.perf_counter_ns() - started
    run = (reply["result"] or {}).get("run")
    if not reply["ok"] or reply["diagnostics"] or run["engine"] != engine or run["status"]:
        raise RuntimeError(reply)
    return elapsed, reply["result"]


def measure(args, name, writer):
    samples = {}
    with tempfile.TemporaryDirectory() as tmp:
        sessions = {}
        for engine in ENGINES:
            project = Path(tmp) / engine
            project.mkdir()
            edit, arguments = prepare(name, project)
            proc = subprocess.Popen(
                [args.compiler, "dev", "--stdio"], cwd=project, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                env=dict(os.environ, KERN_ROOT=str(ROOT), KERN_DEV_JIT=str(args.runner)))
            sessions[engine] = proc, edit
        for i in range(args.rounds + 1):
            outputs = {}
            for engine in ENGINES[::-1 if i % 2 else 1]:
                proc, edit = sessions[engine]
                value = args.seed + 2 * i + ENGINES.index(engine)
                for phase in ("edit", "rerun"):
                    if phase == "edit":
                        edit(value)
                    ns, result = request(proc, engine, arguments)
                    if result["binary_reused"] != (phase == "rerun"):
                        raise RuntimeError((phase, result))
                    outputs[engine] = result["run"]["stdout"]
                    if i:
                        writer.writerow([name, engine, phase, i, ns, result["run"]["millis"]])
                        samples.setdefault((phase, engine), []).append(ns / 1e6)
            if outputs["native"] != outputs["jit"] or not outputs["jit"]:
                raise RuntimeError(outputs)
        for proc, _ in sessions.values():
            proc.stdin.close()
            if proc.wait(timeout=10):
                raise RuntimeError("dev session failed")
    for phase in ("edit", "rerun"):
        native, jit = samples[phase, "native"], samples[phase, "jit"]
        wins = sum(b < a for a, b in zip(native, jit))
        print("%-6s %-5s native %7.2f jit %7.2f ms median, max %7.2f / %7.2f, jit faster in %d of %d" % (
            name, phase, statistics.median(native), statistics.median(jit), max(native), max(jit), wins, len(jit)),
            file=sys.stderr)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--runner", type=Path, default=ROOT / "dist/bootstrap/kern-jit-runner")
    parser.add_argument("--workloads", nargs="+", choices=WORKLOADS, default=list(WORKLOADS))
    parser.add_argument("--rounds", type=int, default=12)
    parser.add_argument("--seed", type=int, default=100000)
    args = parser.parse_args()
    args.compiler = args.compiler.resolve()
    args.runner = args.runner.resolve()
    if args.rounds < 1 or args.seed < 100:
        parser.error("rounds must be positive and seed at least 100")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["workload", "engine", "phase", "pair", "request_ns", "run_ms"])
    for name in args.workloads:
        measure(args, name, writer)
