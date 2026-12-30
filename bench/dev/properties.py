"""Measure generation and shrinking, or persistent regressions with --capture."""
import argparse
import csv
import json
import shutil
import statistics
import subprocess as sp
import sys
import tempfile
import time
from pathlib import Path

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("kern", type=Path)
parser.add_argument("--capture", action="store_true")
args = parser.parse_args()
kern = args.kern.resolve()
example = Path(__file__).resolve().parents[2] / "examples/properties"
out = csv.writer(sys.stdout, lineterminator="\n")
out.writerow(["round", "pass_ns", "regression_ns" if args.capture else "shrink_ns", "replay"])


def matrix(*args):
    run = sp.run([kern, "test", *args], cwd=root, stdout=sp.PIPE)
    response = json.loads(run.stdout)
    assert not response["diagnostics"], response
    test = response["result"]["tests"][0]
    assert len(test["runs"]) == 4, response
    assert run.returncode == (0 if test["status"] == "pass" else 1)
    return test


with tempfile.TemporaryDirectory() as work:
    root = Path(work) / "properties"
    shutil.copytree(example, root, ignore=shutil.ignore_patterns("kern.regressions"))
    src = root / "bytes.kern"
    good = src.read_text()
    bad = good.replace("second) << 8u32", "second) << 7u32")
    assert bad != good
    success, failure = [], []
    command = [kern, "dev", "--stdio"]
    if args.capture:
        command.append("--capture")
    with sp.Popen(command, cwd=root, stdin=sp.PIPE,
                  stdout=sp.PIPE) as proc:
        try:
            for i in range(21):
                for text, samples in [(good, success), (bad, failure)]:
                    src.write_text(text)
                    start = time.perf_counter_ns()
                    proc.stdin.write(b"test\n")
                    proc.stdin.flush()
                    raw = proc.stdout.readline()
                    elapsed = time.perf_counter_ns() - start
                    reply = json.loads(raw)
                    r = reply["result"]
                    assert not reply["diagnostics"], reply
                    if i:
                        assert r["function"] == "bytes.pack", r
                        assert r["ir"]["hits"] == r["ir"]["functions"] - 1, r
                        samples.append(elapsed)
                    if text == good:
                        assert reply["ok"] and r["property_cases"] == 100, r
                        assert r.get("property_retries", 0) == int(i > 0 and not args.capture), r
                        assert r.get("regression_cases", 0) == int(i > 0 and args.capture), r
                    else:
                        assert not reply["ok"] and r["tests"]["fail"] == 1, r
                        prop = r["failures"][0]["prop"]
                        assert prop["replay"] == "0,1,1", prop
                        assert [a["value"] for a in prop["arguments"]] == ["0", "1", "true"]
                        if args.capture:
                            if not i:
                                saved = prop["captured"]
                                assert json.loads((root / saved).read_text())["replay"] == prop["replay"]
                            else:
                                assert prop["regression"] == saved and "captured" not in r, r
                                assert r["regression_cases"] == 1 and "property_cases" not in r, r
                if i:
                    out.writerow([i, success[-1], failure[-1], prop["replay"]])
        finally:
            proc.stdin.close()
    assert proc.returncode == 0
    if args.capture:
        # A new process with only trial zero would miss this bug without the saved case.
        result = matrix("--cases=1", "--seed=111", "--capture")
        assert result["status"] == "fail" and result["prop"]["regression"] == saved
        assert list((root / "kern.regressions").iterdir()) == [root / saved]
    assert matrix("--replay=0,1,1")["status"] == "fail"
    src.write_text(good)
    assert matrix("--replay=0,1,1")["status"] == "pass"
    repaired = matrix()["prop"]
    assert repaired["passed"] == 100 and repaired.get("regressions", 0) == int(args.capture)
    print("100 cases /", "saved failure" if args.capture else "shrink", "medians (ms)",
          *[round(statistics.median(s) / 1e6, 3) for s in (success, failure)],
          file=sys.stderr)
