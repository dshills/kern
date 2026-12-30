"""Paired debug builds and warm interpreter runs for edits and unchanged relinks."""
import csv
import json
import statistics
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

assert len(sys.argv) in (3, 4), "usage: native.py BEFORE AFTER [stress.kern]"
drivers = [Path(p).resolve() for p in sys.argv[1:3]]
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(["workload", "round", "before_ns", "after_ns", "run_ns",
                 "ir_hits", "ir_functions", "llvm_hits", "object_hits", "units", "planned_link"])


def request(proc, action):
    start = time.perf_counter_ns()
    proc.stdin.write(action)
    proc.stdin.flush()
    raw = proc.stdout.readline()
    elapsed = time.perf_counter_ns() - start
    doc = json.loads(raw)
    assert doc["ok"] and not doc["diagnostics"], doc
    return doc["result"], elapsed


def measure(count):
    unchanged = count == "unchanged"
    if count == "stress":
        body = Path(sys.argv[3]).read_text()
        marker = "dag_fn_119(acc, 120u64"
        assert body.count(marker) == 1
    elif count == "kzip":
        app = Path(__file__).resolve().parents[2] / "examples/kzip"
        body = (app / "kzip.kern").read_text()
        output = (app / "kzip.out").read_text()
        marker = "-- compressed and restored"
    else:
        helpers = "".join(f"func add{i}(x: u64) -> u64 {{ return x + {i}u64 }}\n"
                          for i in range(100 if unchanged else count))
        body = "module app\n" + helpers + """
func main() -> i32 { print_u64(value()); return 0i32 }
func value() -> u64 { return add0(100u64) }
"""
    samples = [[], [], []]
    with ExitStack() as stack:
        # Separate interpreter session so it cannot warm either build.
        jobs = [stack.enter_context(subprocess.Popen(
            [exe, "dev", "--stdio", "-o", f"bin{i}"], cwd=root,
            stdin=subprocess.PIPE, stdout=subprocess.PIPE))
            for i, exe in enumerate([*drivers, drivers[1]])]
        try:
            previous = None
            for n in range(22):
                if count == "stress":
                    source = body.replace(marker, f"dag_fn_119(acc, {120+n}u64")
                    expected = None
                elif count == "kzip":
                    replacement = f"{10+n} compressed and restored"
                    source = body.replace(marker, replacement)
                    expected = output.replace(marker, replacement)
                else:
                    expected = str(100 if unchanged else 100 + n)
                    source = body.replace("add0(100u64)", f"add0({expected}u64)")
                (root / "app.kern").write_text(source)
                for i in (n % 2, 1 - n % 2, 2):
                    r, elapsed = request(jobs[i], b"run\n" if i == 2 else b"build\n")
                    assert r["sequence"] == n + 1, r
                    if n and count != "kzip":
                        assert r["ir"]["functions"] - r["ir"]["hits"] == (0 if unchanged else 1), r
                    if i == 2:
                        assert r["run"]["stdout"] == expected and r["run"]["status"] == 0, r
                    else:
                        actual = subprocess.check_output([root / f"bin{i}"], cwd=root).decode()
                        if expected is None:
                            assert actual.startswith("checksum=") and actual != previous
                            expected = previous = actual
                        assert actual == expected
                        if i == 1:
                            o, ir = r["objects"], r["ir"]
                            if n:
                                assert o["hits"] == o["units"] - (0 if unchanged else 1), r
                                if count != "kzip":
                                    assert o.get("llvm_hits", 0) == o["hits"], r
                    if n > 1:
                        samples[i].append(elapsed)
                if n > 1:
                    writer.writerow([count, n - 1, *(s[-1] for s in samples),
                                     ir["hits"], ir["functions"], o.get("llvm_hits", 0), o["hits"], o["units"],
                                     int(o.get("planned_link", False))])
        finally:
            for job in jobs:
                job.stdin.close()
        assert all(job.wait() == 0 for job in jobs)
    print(count, *[round(statistics.median(s) / 1e6, 3) for s in samples], file=sys.stderr)


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    (root / "kern.mod").write_text('{"entry":"app.kern"}')
    for size in (["stress"] if len(sys.argv) == 4 else ["unchanged", 1, 100, 1000, "kzip"]):
        measure(size)
