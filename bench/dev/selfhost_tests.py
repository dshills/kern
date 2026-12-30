"""Time the complete native test cycle with and without affected selection."""
import argparse
import csv
import json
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
    return elapsed


def measure(compiler, rounds, count, cases, writer):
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
        command = [compiler, "dev", "--stdio"]
        streams = dict(cwd=root, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        samples = []
        with subprocess.Popen(command, **streams) as full, \
                subprocess.Popen(command + ["--affected"], **streams) as selected:
            for proc in (full, selected):
                request(proc, count, 0, cases)
            for i in range(1, rounds + 1):
                source.write_text(body.replace("1u64", "2u64") if i % 2 else body)
                if i % 2:
                    all_ns = request(full, count, 0, cases)
                one_ns = request(selected, 1, count - 1, cases)
                if not i % 2:
                    all_ns = request(full, count, 0, cases)
                writer.writerow([count, cases, i, all_ns, one_ns])
                samples.append((all_ns, one_ns))
            for proc in (full, selected):
                proc.stdin.close()
                assert proc.wait(timeout=10) == 0
        medians = [round(statistics.median(col) / 1e6, 3) for col in zip(*samples)]
        print(count, "tests,", cases, "cases each, median ms (full, affected)", *medians, file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--rounds", type=int, default=10)
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("--rounds must be positive")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["tests", "cases_each", "round", "full_ns", "affected_ns"])
    for count, cases in [(4, 0), (64, 0), (4, 25)]:
        measure(args.compiler.resolve(), args.rounds, count, cases, writer)


if __name__ == "__main__":
    main()
