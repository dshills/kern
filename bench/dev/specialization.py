"""Time warm method and generic edits against the previous Kern driver."""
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
assert len(drivers) == 2, "usage: specialization.py BEFORE AFTER"
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(["mode", "round", "before_ns", "after_ns", "ir_hits", "ir_functions"])


def source(n, switch):
    # Two callers share one specialization on even switch rounds.
    bits = 64 if switch and n % 2 == 0 else 32
    a, b = (10, 20) if switch else (10 + n, 20 + n)
    (root / "app.kern").write_text(f"""module app
struct Cell[T: Copy] {{ v: T }}
impl[T: Copy] Cell[T] {{
    func score(view self) -> u64 {{ return width(self.v) + {a}u64 }}
}}
func width[T: Copy](x: T) -> u64 {{ return u64(size_of[T]()) + {b}u64 }}
func first() -> u64 {{ c := Cell[u{bits}] {{ v: 0u{bits} }}; return c.score() }}
func second() -> u64 {{ c := Cell[u64] {{ v: 0u64 }}; return c.score() }}
func main() -> i32 {{ return i32(first() + second()) }}
""" + helpers)
    return bits // 8 + 8 + 2 * (a + b)


def measure(mode):
    flags = {"affected": ["--affected"], "build": ["-o", "app"], "switch": ["-o", "app"]}
    action = {"affected": b"test\n", "check": b"check\n"}.get(mode, b"build\n")
    samples = [[], []]
    with ExitStack() as stack:
        jobs = [stack.enter_context(subprocess.Popen(
            [exe, "dev", "--stdio", *flags.get(mode, [])], cwd=root,
            stdin=subprocess.PIPE, stdout=subprocess.PIPE)) for exe in drivers]
        try:
            for n in range(22):
                expected = source(n, mode == "switch")
                for j in (n % 2, 1 - n % 2):
                    proc = jobs[j]
                    start = time.perf_counter_ns()
                    proc.stdin.write(action)
                    proc.stdin.flush()
                    raw = proc.stdout.readline()
                    elapsed = time.perf_counter_ns() - start
                    doc = json.loads(raw)
                    r = doc["result"]
                    assert doc["ok"] and not doc["diagnostics"] and r["sequence"] == n + 1, doc
                    if mode == "affected":
                        omitted = 12 if j and n else 0
                        assert r.get("omitted", 0) == omitted and r["tests"]["pass"] == 14 - omitted, r
                    if action == b"build\n":
                        assert subprocess.run([root / "app"], cwd=root).returncode == expected
                    if j and n:
                        hits = count = 0
                        if mode == "switch":
                            assert r["function"] == "app.first", r
                        else:
                            assert r["functions"] == ["app.Cell.score", "app.width"], r
                        if mode != "check":
                            hits, count = r["ir"]["hits"], r["ir"]["functions"]
                            rebuilt = 1 if mode == "switch" and n % 2 == 0 else 4
                            assert hits == count - rebuilt > 0, r
                    if n > 1:
                        samples[j].append(elapsed)
                if n > 1:
                    writer.writerow([mode, n - 1, samples[0][-1], samples[1][-1], hits, count])
        finally:
            for proc in jobs:
                proc.stdin.close()
        assert all(proc.wait() == 0 for proc in jobs)
    print(mode, *[round(statistics.median(s) / 1e6, 3) for s in samples], file=sys.stderr)


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    (root / "kern.mod").write_text('{"entry":"app.kern"}')
    helpers = "".join(
        f"func add{i}(x: u64) -> u64 {{ return x + {i}u64 }}\n" for i in range(100))
    (root / "app_test.kern").write_text("""module app
func test_first() { expect(first() >= 34u64) }
func test_second() { expect(second() >= 38u64) }
""" + "".join(f"func test_{i}() {{ expect(add{i}(0u64) == {i}u64) }}\n" for i in range(12)))
    for mode in ("check", "affected", "build", "switch"):
        measure(mode)
