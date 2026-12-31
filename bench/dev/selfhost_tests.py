"""Time the complete native test cycle with and without affected selection."""
import argparse
import csv
import json
import os
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def request(proc, expected, omitted, cases):
    start = time.perf_counter_ns()
    proc.stdin.write(b"test\n")
    proc.stdin.flush()
    line = proc.stdout.readline()
    elapsed = time.perf_counter_ns() - start
    reply = json.loads(line)
    result = reply["result"]
    assert reply["ok"] and not reply["diagnostics"], reply
    assert not result["binary_reused"], result
    assert result["tests"]["pass"] == expected, result
    assert result.get("omitted", 0) == omitted, result
    assert result.get("property_cases", 0) == expected * cases, result
    return elapsed, result.get("objects")


def measure(compiler, rounds, count, cases, writer, before, worker, linker):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        root.joinpath("kern.mod").write_text('{"entry":"app.kern"}')
        source = root / "app.kern"
        body = "module app\nfunc value() -> u64 { return 1u64 }\n"
        source.write_text(body)
        tests = ["module app"]
        for i in range(count):
            if cases:
                tests.append(f"//! prop: cases={cases}")
            arg = "x: u16" if cases else ""
            assertion = "value() > 0u64" if i == count - 1 else "true"
            tests.append(f"func test_{i}({arg}) {{ expect({assertion}) }}")
        root.joinpath("app_test.kern").write_text("\n".join(tests) + "\n")
        # --before holds selection fixed and compares compiler generations.
        # Use the same runtime tree even for a relocated baseline executable.
        first = [before or compiler, "dev", "--stdio"]
        second = [compiler, "dev", "--stdio", "--affected"]
        expected = count
        if before:
            first.append("--affected")
            expected = 1
        streams = dict(cwd=root, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                       env=dict(os.environ, KERN_ROOT=str(ROOT)))
        candidate = dict(streams)
        if worker:
            streams["env"].pop("KERN_LLVM_WORKER", None)
            candidate["env"] = dict(streams["env"], KERN_LLVM_WORKER=str(worker))
        if linker:
            streams["env"].pop("KERN_DEV_LINKER", None)
            candidate["env"] = dict(candidate["env"], KERN_DEV_LINKER=str(linker))
        samples = []
        with subprocess.Popen(first, **streams) as left, subprocess.Popen(second, **candidate) as right:
            for proc in (left, right):
                request(proc, count, 0, cases)
            for i in range(1, rounds + 1):
                # Vary the binary each time to include first-launch costs.
                source.write_text(body.replace("1u64", f"{i + 1}u64"))
                if i % 2:
                    left_ns, _ = request(left, expected, count - expected, cases)
                right_ns, objects = request(right, 1, count - 1, cases)
                if not i % 2:
                    left_ns, _ = request(left, expected, count - expected, cases)
                row = [count, cases, i, left_ns, right_ns]
                if before:
                    assert objects and objects["support_hits"] == objects["support_units"] == 2, objects
                    assert objects["hits"] == objects["units"] - 1, objects
                    row.extend([objects["units"], objects["hits"], objects["support_hits"],
                                int(objects.get("planned_link", False)),
                                int(objects.get("link_plan_reused", False))])
                if worker:
                    if not objects or objects.get("worker_units") != 1:
                        raise RuntimeError(f"expected one worker-emitted object: {objects}")
                    row.append(objects["worker_units"])
                if linker:
                    if not objects or not objects.get("fast_link"):
                        raise RuntimeError(f"link worker fell back: {objects}")
                    row.append(1)
                writer.writerow(row)
                samples.append((left_ns, right_ns))
            for proc in (left, right):
                proc.stdin.close()
                assert proc.wait(timeout=10) == 0
        medians = [round(statistics.median(col) / 1e6, 3) for col in zip(*samples)]
        modes = "(before, after)" if before else "(full, affected)"
        print(count, "tests,", cases, "cases each, median ms", modes, *medians, file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--before", type=Path, help="compare two compilers, both with --affected")
    parser.add_argument("--worker", type=Path, help="compare ordinary Clang with this persistent LLVM worker")
    parser.add_argument("--linker", type=Path, help="compare the default linker with a persistent LLD helper")
    parser.add_argument("--rounds", type=int, default=10)
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("--rounds must be positive")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    before = args.before.resolve() if args.before else None
    worker = args.worker.resolve() if args.worker else None
    linker = args.linker.resolve() if args.linker else None
    if (worker or linker) and before is None:
        before = args.compiler.resolve()
    columns = ["before_ns", "after_ns", "units", "hits", "support_hits", "planned_link", "link_plan_reused"] if before else ["full_ns", "affected_ns"]
    if worker:
        columns.append("worker_units")
    if linker:
        columns.append("fast_link")
    writer.writerow(["tests", "cases_each", "round", *columns])
    for count, cases in [(4, 0), (64, 0), (4, 25)]:
        measure(args.compiler.resolve(), args.rounds, count, cases, writer, before, worker, linker)


if __name__ == "__main__":
    main()
