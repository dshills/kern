"""Exercise generation, guided search, stateful shrinking and saved regressions."""
import json
from pathlib import Path
import shutil
import statistics
import subprocess as sp
import sys
import tempfile
import time

kern = Path(sys.argv[1]).resolve()
example = Path(__file__).resolve().parents[2] / "examples/property_lab"


def run(*args, code=0):
    proc = sp.run([kern, *args], cwd=root, stdout=sp.PIPE, check=False)
    doc = json.loads(proc.stdout)
    assert proc.returncode == code and not doc["diagnostics"], doc
    return doc["result"]


def matrix(code, *args):
    tests = run("test", *args, code=code)["tests"]
    assert len(tests) == 4 and all(len(t["runs"]) == 4 for t in tests), tests
    return {t["name"]: t for t in tests}


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp) / "lab"
    shutil.copytree(example, root, ignore=shutil.ignore_patterns("kern.regressions"))
    src = root / "lab.kern"
    good = src.read_text()
    bad = good.replace("return d == 4u8", "return false")
    stack = root / "stack_test.kern"
    fixed = stack.read_text()
    broken = fixed.replace("return self.slots[self.depth]", "return self.slots[0usize]")
    assert good != bad and fixed != broken
    src.write_text(bad)
    stack.write_text(broken)
    # Keep the same seed and budget for both searches.
    plain = run("dev", "--once", "--json", "--run=test_marker", "--cases=500")
    assert plain["property_cases"] == 500 and plain["tests"]["pass"] == 1
    guided = run("dev", "--once", "--json", "--run=test_marker", "--cases=500",
                 "--fuzz", code=1)
    assert guided["failures"][0]["prop"]["replay"] == "1,2,3,4"
    found = run("dev", "--once", "--json", "--capture", "--fuzz", code=1)
    assert len(found["captured"]) == 2 and len(found["coverage"]) == 4, found
    failures = {f["name"]: f for f in found["failures"]}
    marker = failures["lab.test_marker"]["prop"]
    assert marker["replay"] == "1,2,3,4" and marker["passed"] + 1 == guided["property_cases"]
    stack_case = failures["lab.test_stack"]
    assert stack_case["prop"]["replay"] == "1,3,2", stack_case
    trace = stack_case["runs"][0]["message"]
    assert "push(0), push(1), pop(0)" in trace, trace
    fresh = matrix(1, "--cases=1", "--seed=999")
    for name in failures:
        assert fresh[name]["status"] == "fail" and fresh[name]["prop"]["regressions"] == 1
    src.write_text(good)
    stack.write_text(fixed)
    repaired = matrix(0)
    assert sum(t["prop"]["passed"] for t in repaired.values()) == 400
    assert sum(t["prop"].get("regressions", 0) for t in repaired.values()) == 2
    print("ordinary trials without failure", plain["property_cases"])
    print("guided discovery trial", guided["property_cases"], marker["coverage"])
    print(trace)
    print("repaired matrix passed 400 generated cases and 2 regressions")

    # Each pair edits one function, reusing the same checked interpreter IR.
    # Use an equal-width edit so declaration positions stay fixed.
    wrong = good.replace("d == 4u8", "d == 5u8")
    assert wrong != good
    samples = [[], []]
    with sp.Popen([kern, "dev", "--stdio", "--fuzz", "--run=test_marker"],
                  cwd=root, stdin=sp.PIPE, stdout=sp.PIPE) as proc:
        try:
            for i in range(21):
                for j, text in enumerate([wrong, good]):
                    src.write_text(text)
                    start = time.perf_counter_ns()
                    proc.stdin.write(b"test\n")
                    proc.stdin.flush()
                    raw = proc.stdout.readline()
                    elapsed = time.perf_counter_ns() - start
                    doc = json.loads(raw)
                    r = doc["result"]
                    assert doc["ok"] == bool(j) and r["regression_cases"] == 1, doc
                    assert r.get("property_cases", 0) == j * 250, doc
                    if i:
                        assert r["function"] == "lab.marker", doc
                        assert r["ir"]["hits"] == r["ir"]["functions"] - 1, doc
                        samples[j].append(elapsed)
        finally:
            proc.stdin.close()
    assert proc.returncode == 0
    print("saved failure / repaired + 250 guided cases (ms)",
          *[round(statistics.median(s) / 1e6, 3) for s in samples])
    print("round,fail_ns,pass_ns")
    for n, (fail, passed) in enumerate(zip(*samples), 1):
        print(f"{n},{fail},{passed}")
