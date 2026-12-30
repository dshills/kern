"""Compare persistent test sessions before and after incremental lowering."""
import csv
import json
import statistics
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

drivers = [Path(arg).resolve() for arg in sys.argv[1:3]]
stress = Path(sys.argv[3]).read_text()
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(["workload", "round", "before_ns", "after_ns", "hits", "functions"])


def measure(root, label, edit, count, rounds):
    with ExitStack() as stack:
        jobs = [stack.enter_context(subprocess.Popen(
            [exe, "dev", "--stdio"], cwd=root, stdin=subprocess.PIPE,
            stdout=subprocess.PIPE)) for exe in drivers]
        samples = [[], []]
        try:
            for i in range(rounds + 1):
                edit(i)
                for j in [i % 2, 1 - (i % 2)]:
                    proc = jobs[j]
                    start = time.perf_counter_ns()
                    proc.stdin.write(b"test\n")
                    proc.stdin.flush()
                    raw = proc.stdout.readline()
                    elapsed = time.perf_counter_ns() - start
                    reply = json.loads(raw)
                    result = reply["result"]
                    assert not reply["diagnostics"], reply
                    assert result["sequence"] == i + 1, result
                    assert result["tests"]["pass"] == count - i % 2, result
                    assert result["tests"]["fail"] == i % 2, result
                    assert reply["ok"] == (i % 2 == 0), reply
                    if i % 2:
                        assert result["failures"][0]["name"].endswith(".test_value"), result
                    if j == 1:
                        ir = result["ir"]
                        if i:
                            assert ir["hits"] == ir["functions"] - 1 > 0, result
                    if i:
                        samples[j].append(elapsed)
                if i:
                    writer.writerow([label, i, samples[0][-1], samples[1][-1],
                                     ir["hits"], ir["functions"]])
        finally:
            for job in jobs:
                job.stdin.close()
        assert all(job.wait() == 0 for job in jobs)
        print(label, *[round(statistics.median(s) / 1e6, 2) for s in samples],
              ir, file=sys.stderr)


with tempfile.TemporaryDirectory() as work:
    root = Path(work)
    (root / "kern.mod").write_text('{"entry":"app.kern"}')
    app = root / "app.kern"
    tests = root / "app_test.kern"
    imports, checks = [], []
    for n in range(12):
        lib = root / f"lib{n}"
        lib.mkdir()
        imports.append(f'import "lib{n}"')
        funcs = [f"func add{k}(x: u64) -> u64 {{ return x + {k}u64 }}" for k in range(20)]
        body = [f"module lib{n}", "func Value() -> u64 { return 100u64 }", *funcs]
        (lib / "lib.kern").write_text("\n".join(body) + "\n")
        if n:
            checks.append(f"func test_{n}() {{ expect(lib{n}.Value() == 100u64) }}")
    app.write_text("\n".join(["module app", *imports, "func main() -> i32 { return 0i32 }", ""]))
    tests.write_text("\n".join(["module app", *checks,
                                "func test_value() { expect(lib0.Value() % 2u64 == 0u64) }", ""]))
    leaf = root / "lib0/lib.kern"
    initial = leaf.read_text()

    def edit_leaf(i):
        leaf.write_text(initial.replace("100u64", f"{100+i}u64"))

    measure(root, "library", edit_leaf, 12, 24)
    app.write_text(stress)
    tests.write_text("module main\nfunc test_value() { expect(probe() % 2u64 == 0u64) }\n")

    def edit_stress(i):
        app.write_text(stress + f"\nfunc probe() -> u64 {{ return {100+i}u64 }}\n")

    measure(root, "large", edit_stress, 1, 12)

    def edit_test(i):
        tests.write_text(f"module main\nfunc test_value() {{ expect({100+i}u64 % 2u64 == 0u64) }}\n")

    measure(root, "test", edit_test, 1, 12)
