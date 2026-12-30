"""Compare warm Kern sessions across edits to three functions in two modules."""
import csv
import json
import statistics
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

drivers = [Path(arg).resolve() for arg in sys.argv[1:]]
assert len(drivers) == 2, "usage: batch.py BEFORE AFTER"
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(["mode", "round", "before_ns", "after_ns", "ir_hits", "ir_functions"])


def library(i, n):
    # Value calls another edited function in lib0. Hold declaration offsets
    # fixed, and leave enough unrelated code to measure the cost of a miss.
    first = n if i == 0 else 0
    second = n if i < 2 else 0
    helpers = [f"func add{k}(x: u64) -> u64 {{ return x + {k}u64 }}" for k in range(20)]
    body = [f"module lib{i}", f"func Leaf() -> u64 {{ return {100+first}u64 }}",
            f"func Value() -> u64 {{ return Leaf() + {100+second}u64 }}", *helpers]
    (root / f"lib{i}/values.kern").write_text("\n".join(body) + "\n")


def measure(mode):
    action = b"test\n" if mode == "affected" else (mode + "\n").encode()
    flags = ["--affected"] if mode == "affected" else []
    if mode == "build":
        flags = ["-o", "app"]
    samples = [[], []]
    with ExitStack() as stack:
        jobs = [stack.enter_context(subprocess.Popen(
            [exe, "dev", "--stdio", *flags], cwd=root, stdin=subprocess.PIPE,
            stdout=subprocess.PIPE)) for exe in drivers]
        try:
            for n in range(22):
                library(0, n)
                library(1, n)
                for j in (n % 2, 1 - n % 2):
                    proc = jobs[j]
                    start = time.perf_counter_ns()
                    proc.stdin.write(action)
                    proc.stdin.flush()
                    raw = proc.stdout.readline()
                    elapsed = time.perf_counter_ns() - start
                    doc = json.loads(raw)
                    r = doc["result"]
                    assert not doc["diagnostics"] and r["sequence"] == n + 1, doc
                    if j and n:
                        assert r["functions"] == ["lib0.Leaf", "lib0.Value", "lib1.Value"], r
                        assert r["hits"] == 11 and r["rechecked"] == ["lib0", "lib1"], r
                    if mode == "check":
                        assert doc["ok"], doc
                        hits = count = 0
                    elif mode == "build":
                        assert doc["ok"], doc
                        # Execute each binary outside the timing window.
                        assert subprocess.run([root / "app"], cwd=root).returncode == 3 * n
                        hits, count = (r["ir"]["hits"], r["ir"]["functions"]) if j else (0, 0)
                        if j and n:
                            assert hits == count - 3 > 0, r
                    else:
                        omitted = 10 if mode == "affected" and j and n else 0
                        assert r.get("omitted", 0) == omitted, r
                        assert r["tests"]["pass"] == 13 - omitted - n % 2, r
                        assert doc["ok"] == (n % 2 == 0), doc
                        if n % 2:
                            assert [t["name"] for t in r["failures"]] == ["app.test_mix"], r
                        hits, count = r["ir"]["hits"], r["ir"]["functions"]
                        if j and n:
                            assert hits == count - 3 > 0, r
                        else:
                            assert hits == 0, r
                    if n > 1:
                        samples[j].append(elapsed)
                        if j:
                            reused = (hits, count)
                if n > 1:
                    writer.writerow([mode, n - 1, samples[0][-1], samples[1][-1], *reused])
        finally:
            for proc in jobs:
                proc.stdin.close()
        assert all(proc.wait() == 0 for proc in jobs)
    print(mode, *[round(statistics.median(s) / 1e6, 3) for s in samples], file=sys.stderr)


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    (root / "kern.mod").write_text('{"entry":"app.kern"}')
    imports, tests = [], []
    for i in range(12):
        (root / f"lib{i}").mkdir()
        library(i, 0)
        imports.append(f'import "lib{i}"')
        tests.append(f"func test_{i}() {{ expect(lib{i}.Value() >= 200u64) }}")
    tests.append("func test_mix() { expect((lib0.Value() + lib1.Value()) % 2u64 == 0u64) }")
    (root / "app.kern").write_text("\n".join(["module app", *imports,
                                               "func main() -> i32 { return 0i32 }", ""]))
    (root / "app_test.kern").write_text("\n".join(["module app", *tests, ""]))
    for mode in ("check", "test", "affected"):
        measure(mode)
    app = root / "app.kern"
    app.write_text(app.read_text().replace("return 0i32",
        "return i32((lib0.Value() + lib1.Value()) % 100u64)"))
    measure("build")
