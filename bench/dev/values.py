"""Paired edits to initializers and a real function that reads constants."""
import csv
import json
import statistics
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

assert len(sys.argv) == 3, "usage: values.py BEFORE AFTER"
drivers = [Path(p).resolve() for p in sys.argv[1:]]
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(["action", "round", "before_ns", "after_ns", "ir_hits",
                 "ir_functions", "llvm_hits", "object_hits", "units"])


def measure(action, edit):
    command = b"build\n" if action == "kzip" else (action + "\n").encode()
    samples = [[], []]
    with ExitStack() as stack:
        jobs = [stack.enter_context(subprocess.Popen(
            [exe, "dev", "--stdio", "--affected", "-o", f"bin{i}"], cwd=root,
            stdin=subprocess.PIPE, stdout=subprocess.PIPE)) for i, exe in enumerate(drivers)]
        try:
            for n in range(22):
                expected = edit(n)
                for i in (n % 2, 1 - n % 2):
                    proc = jobs[i]
                    start = time.perf_counter_ns()
                    proc.stdin.write(command)
                    proc.stdin.flush()
                    raw = proc.stdout.readline()
                    elapsed = time.perf_counter_ns() - start
                    doc = json.loads(raw)
                    r = doc["result"]
                    assert doc["ok"] and not doc["diagnostics"] and r["sequence"] == n + 1, doc
                    if i and n:
                        if action == "kzip":
                            assert r["function"] == "kzip.demo", r
                        else:
                            assert r["initializers"] == ["app.total", "lib.Base"], r
                            assert r["rechecked"] == ["app", "lib"], r
                    if command == b"build\n":
                        assert subprocess.check_output([root / f"bin{i}"], cwd=root) == expected
                    elif action == "run":
                        assert r["run"]["stdout"].encode() == expected, r
                    elif action == "test":
                        omitted = 12 if i and n else 0
                        assert r.get("omitted", 0) == omitted and r["tests"]["pass"] == 14 - omitted, r
                    if n > 1:
                        samples[i].append(elapsed)
                        if i:
                            ir, obj = r.get("ir", {}), r.get("objects", {})
                            if ir:
                                assert ir["hits"] > 0, r
                                assert ir["functions"] - ir["hits"] == (1 if action == "kzip" else 2), r
                            if obj:
                                assert obj["hits"] == obj["units"] - 1, r
                if n > 1:
                    writer.writerow([action, n - 1, *(s[-1] for s in samples), ir.get("hits", 0),
                                     ir.get("functions", 0), obj.get("llvm_hits", 0),
                                     obj.get("hits", 0), obj.get("units", 0)])
        finally:
            for job in jobs:
                job.stdin.close()
        assert all(job.wait() == 0 for job in jobs)
    print(action, *[round(statistics.median(s) / 1e6, 3) for s in samples], file=sys.stderr)


def values(n):
    (root / "lib/data.kern").write_text(f"""module lib
const Base: u64 = {100+n}u64
const Table: [2]u64 = [Base, 5u64]
""")
    (root / "app.kern").write_text(f"""module app
import "lib"
thread_local total: u64 = {200+n}u64
func tick() -> u64 {{ total = total + 1u64; return total }}
func first() -> u64 {{ return lib.Table[0usize] }}
func main() -> i32 {{ print_u64(tick() + first()); return 0i32 }}
""" + helpers)
    return str(301 + 2*n).encode()


def banner(n):
    def change(text):
        return text.replace("-- compressed and restored", f"{10+n} compressed and restored")
    (root / "app.kern").write_text(change(source))
    return change(output).encode()


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    (root / "kern.mod").write_text('{"entry":"app.kern"}')
    (root / "lib").mkdir()
    helpers = "".join(f"func add{i}(x: u64) -> u64 {{ return x + {i}u64 }}\n" for i in range(100))
    (root / "app_test.kern").write_text("""module app
func test_tick() { expect(tick() >= 201u64) }
func test_first() { expect(first() >= 100u64) }
""" + "".join(f"func test_{i}() {{ expect(add{i}(0u64) == {i}u64) }}\n" for i in range(12)))
    for mode in ("check", "test", "run", "build"):
        measure(mode, values)
    (root / "app_test.kern").unlink()
    app = Path(__file__).resolve().parents[2] / "examples/kzip"
    source = (app / "kzip.kern").read_text()
    output = (app / "kzip.out").read_text()
    measure("kzip", banner)
