"""Compare two --affected selectors on identical property lab edits."""
import csv
import json
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

before, after = (Path(arg).resolve() for arg in sys.argv[1:])
lab = Path(__file__).resolve().parents[2] / "examples/property_lab"
cases = {"marker": 250, "division": 100, "records": 30, "stack": 20}
edits = [
    ("marker", "lab.kern", "d == 4u8", "4u8 == d", "marker"),
    ("record", "lab_test.kern", "99u64", "98u64", "records"),
    ("valid", "stack_test.kern", "actual.depth ==", "actual.depth <=", "stack"),
]
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(["function", "round", "before_ns", "after_ns"])


def request(proc, expected, fn=None):
    start = time.perf_counter_ns()
    proc.stdin.write(b"test\n")
    proc.stdin.flush()
    raw = proc.stdout.readline()
    elapsed = time.perf_counter_ns() - start
    doc = json.loads(raw)
    assert doc["ok"] and not doc["diagnostics"], doc
    r = doc["result"]
    if fn:
        assert r["function"] == "lab." + fn, r
        assert r["ir"]["hits"] == r["ir"]["functions"] - 1, r
    assert r["tests"]["pass"] == len(expected), r
    assert r.get("omitted", 0) == len(cases) - len(expected), r
    assert set(r["coverage"]) == {"lab.test_" + name for name in expected}, r
    assert r["property_cases"] == sum(cases[name] for name in expected), r
    return elapsed


with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
    root = Path(tmp) / "lab"
    shutil.copytree(lab, root, ignore=shutil.ignore_patterns("kern.regressions"))
    jobs = [stack.enter_context(subprocess.Popen(
        [exe, "dev", "--stdio", "--affected", "--fuzz"], cwd=root,
        stdin=subprocess.PIPE, stdout=subprocess.PIPE)) for exe in (before, after)]
    try:
        for job in jobs:
            request(job, set(cases))
        for fn, file, old, new, name in edits:
            path = root / file
            original = path.read_text()
            assert original.count(old) == 1 and len(old) == len(new)
            changed = original.replace(old, new)
            expected = [{"records", "stack", name}, {name}]
            samples = [[], []]
            for i in range(22):
                path.write_text(original if i % 2 else changed)
                for j in (i % 2, 1 - i % 2):
                    elapsed = request(jobs[j], expected[j], fn)
                    if i >= 2:
                        samples[j].append(elapsed)
                if i >= 2:
                    writer.writerow([fn, i - 1, samples[0][-1], samples[1][-1]])
            print(fn, *[round(statistics.median(s) / 1e6, 3) for s in samples],
                  file=sys.stderr)
        for job in jobs:
            request(job, set(cases))  # unchanged request restores all tests
    finally:
        for job in jobs:
            job.stdin.close()
    assert all(job.wait() == 0 for job in jobs)
