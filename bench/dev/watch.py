"""Time atomic saves through the complete watch loop, including debounce."""
import csv
import json
import select
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

kern = Path(sys.argv[1]).resolve()
example = Path(__file__).resolve().parents[2] / "examples/testing"
out = csv.writer(sys.stdout, lineterminator="\n")
out.writerow(["round", "expected", "elapsed_ns"])

with tempfile.TemporaryDirectory() as work:
    root = Path(work) / "testing"
    shutil.copytree(example, root)
    test = root / "app_test.kern"
    stage = root / "save.tmp"
    good = test.read_bytes()
    bad = good.replace(b"== 12u64", b"== 13u64")
    assert good != bad
    times = []
    with subprocess.Popen([kern, "dev", "--json"], cwd=root,
                          stdout=subprocess.PIPE) as watcher:
        try:
            for i in range(31):
                if i:
                    # Spread saves across different phases of the poll timer.
                    time.sleep((i * 7 % 25) / 1000)
                    stage.write_bytes(bad if i % 2 else good)
                    start = time.perf_counter_ns()
                    stage.replace(test)
                if not select.select([watcher.stdout], [], [], 10)[0]:
                    raise TimeoutError("no response after save")
                reply = watcher.stdout.readline()
                end = time.perf_counter_ns()
                event = json.loads(reply)
                result = event["result"]
                assert result["sequence"] == i + 1, event
                assert event["ok"] == (i % 2 == 0), event
                assert result["tests"]["fail"] == i % 2, event
                if i:
                    times.append(end - start)
                    out.writerow([i, "fail" if i % 2 else "pass", times[-1]])
        finally:
            watcher.terminate()
    assert watcher.returncode == 0
    print("watch median ms", round(statistics.median(times) / 1e6, 2),
          file=sys.stderr)
