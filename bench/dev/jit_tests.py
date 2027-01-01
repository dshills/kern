"""Compare native and in-memory test runs after source edits.

One compiler, two persistent sessions, one per engine. Each pair makes the
same edit with different constants, so neither engine can launch the other's
program. Apart from the engine name and the clock, both must report the same
results. Set KERN_LLVM_WORKER and KERN_DEV_LINKER to give both the warm
toolchain.
"""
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

ROOT = Path(__file__).resolve().parents[2]
ENGINES = ("native", "jit")
KRG_ANCHOR = "    if b >= 65u8 && b <= 90u8 { return b | 32u8 }\n    return b"


def suite(count, header="", parameter="", body="expect(value() > 0u64)"):
    """A project whose every test depends on the edited function."""
    def prepare(project):
        (project / "kern.mod").write_text('{"entry":"app.kern"}')
        tests = "".join("%sfunc test_%d(%s) { %s }\n" % (header, i, parameter, body) for i in range(count))
        (project / "app_test.kern").write_text("module app\n" + tests)

        def edit(value, phase):
            (project / "app.kern").write_text("module app\nfunc value() -> u64 { return %du64 }\n" % value)
        return edit
    return ["edit"], [], prepare


def krg(project):
    shutil.copytree(ROOT / "tools/krg", project, dirs_exist_ok=True)
    source = project / "literal.kern"
    text = source.read_text()
    if text.count(KRG_ANCHOR) != 1:
        raise RuntimeError("no single ascii_lower body in literal.kern")

    def edit(value, phase):
        # The added line is never true. It moves every later line.
        body = "    if u64(b) == %du64 { return 0u8 }\n" % value + KRG_ANCHOR
        if phase == "fail":
            body = body.replace("return b | 32u8", "return b")
        source.write_text(text.replace(KRG_ANCHOR, body))
    return edit


# Edit phases in order, session flags, and the project. Every session
# repeats the last phase without an edit.
WORKLOADS = {
    "krg": (["fail", "repair"], ["--affected"], krg),
    "krg-all": (["repair"], [], krg),
    "tests-4": suite(4),
    "tests-64": suite(64),
    "traps-16": suite(16, "//! expect: trap explicit\n", "", "expect(value() == 0u64)"),
    "props-4x25": suite(4, "//! prop: cases=25\n", "x: u16"),
}
DEFAULT_WORKLOADS = list(WORKLOADS)
WORKLOADS.update({f"tests-{n}": suite(n) for n in (1, 2, 8, 16, 32)})
TEST_COUNTS = {"krg-all": 12, "traps-16": 16, "selfhost": 1}
PROPERTY_COUNTS = {"properties": (1, 100), "property_lab": (5, 400), "props-4x25": (4, 100)}


def check_counts(name, result):
    """Equal replies can still mean both engines omitted the same tests."""
    tests = result["tests"]
    if name == "krg":
        total = tests["pass"] + tests["fail"] + result.get("omitted", 0)
        if total != TEST_COUNTS["krg-all"]:
            raise RuntimeError(f"krg: incomplete affected-test accounting: {result}")
    elif name in PROPERTY_COUNTS:
        counts = (tests["pass"], result["property_cases"])
        if counts != PROPERTY_COUNTS[name]:
            raise RuntimeError(f"{name}: unexpected test or case count: {result}")
    else:
        count = int(name[6:]) if name.startswith("tests-") else TEST_COUNTS[name]
        if tests["pass"] != count:
            raise RuntimeError(f"{name}: expected {count} passing tests: {result}")


def normal(value):
    """The reply without the engine's name and measured times."""
    if isinstance(value, dict):
        drop = ("engine", "millis", "elapsed_ms", "objects", "image_reused")
        return {k: normal(v) for k, v in value.items() if k not in drop}
    return [normal(v) for v in value] if isinstance(value, list) else value


def request(proc, engine, phase):
    started = time.perf_counter_ns()
    proc.stdin.write(b"test\n")
    proc.stdin.flush()
    reply = json.loads(proc.stdout.readline())
    elapsed = time.perf_counter_ns() - started
    result = reply["result"]
    if reply["diagnostics"] or reply["ok"] != (phase != "fail"):
        raise RuntimeError(reply)
    if result["binary_reused"] != (phase == "rerun"):
        raise RuntimeError((phase, result))
    tests = result["tests"]
    if (phase == "fail") != (tests["fail"] > 0) or tests["pass"] + tests["fail"] == 0 or tests["timeout"]:
        raise RuntimeError((phase, tests))
    for failure in result.get("failures", []):
        if any(run["engine"] != engine for run in failure["runs"]):
            raise RuntimeError(failure)
    return elapsed, reply


def measure(args, name, writer):
    phases, flags, prepare = WORKLOADS[name]
    samples, ran = {}, {}
    with tempfile.TemporaryDirectory() as tmp:
        sessions = {}
        for engine in ENGINES:
            project = Path(tmp) / engine
            project.mkdir()
            edit = prepare(project)
            proc = subprocess.Popen(
                [args.compiler, "dev", "--stdio", "--engine=" + engine] + flags, cwd=project,
                stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                env=dict(os.environ, KERN_ROOT=str(ROOT), KERN_DEV_JIT=str(args.runner)))
            sessions[engine] = proc, edit
        for i in range(args.rounds + 1):
            for k, phase in enumerate(phases + ["rerun"]):
                replies = {}
                for engine in ENGINES[::-1 if (i + k) % 2 else 1]:
                    proc, edit = sessions[engine]
                    if phase != "rerun":
                        edit(args.seed + 8 * i + 2 * k + ENGINES.index(engine), phase)
                    # The first request has nothing to compare with.
                    ns, replies[engine] = request(proc, engine, phase)
                    check_counts(name, replies[engine]["result"])
                    if i:
                        tests = replies[engine]["result"]["tests"]
                        writer.writerow([name, engine, phase, i, ns, tests["pass"], tests["fail"]])
                        samples.setdefault((phase, engine), []).append(ns / 1e6)
                        ran[phase] = tests["pass"] + tests["fail"]
                if normal(replies["native"]) != normal(replies["jit"]):
                    raise RuntimeError(replies)
        for proc, _ in sessions.values():
            proc.stdin.close()
            if proc.wait(timeout=10):
                raise RuntimeError("dev session failed")
    for phase in phases + ["rerun"]:
        native, jit = samples[phase, "native"], samples[phase, "jit"]
        wins = sum(b < a for a, b in zip(native, jit))
        print("%-10s %-6s %3d tests  native %7.2f  jit %7.2f ms median, max %7.2f / %7.2f, jit faster in %d of %d" % (
            name, phase, ran[phase], statistics.median(native), statistics.median(jit), max(native), max(jit), wins, len(jit)),
            file=sys.stderr)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--runner", type=Path, default=ROOT / "dist/bootstrap/kern-jit-runner")
    parser.add_argument("--workloads", nargs="+", choices=WORKLOADS, default=DEFAULT_WORKLOADS)
    parser.add_argument("--rounds", type=int, default=12)
    parser.add_argument("--seed", type=int, default=100000)
    args = parser.parse_args()
    args.compiler = args.compiler.resolve()
    args.runner = args.runner.resolve()
    if args.rounds < 1 or args.seed < 1000:
        parser.error("rounds must be positive and seed at least 1000")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["workload", "engine", "phase", "pair", "request_ns", "passed", "failed"])
    for name in args.workloads:
        measure(args, name, writer)
