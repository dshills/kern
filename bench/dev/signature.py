"""Time a return type edit in a warm eight-unit kern dev session."""

import csv
import json
from pathlib import Path
import statistics
import subprocess
import sys
import tempfile
import time


# Keep declaration spans and the line table identical. Only the callee and
# the caller need new code. Padding crosses the eight-object cache threshold.
SOURCE = """module app
func main() { print_u64(u64(answer())) }
func answer() -> u32 { return 42u32 }
""" + "".join(f"func spare{i}() {{}}\n" for i in range(512))


def sample(driver):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        (root / "kern.mod").write_text('{"entry":"app.kern"}')
        source = root / "app.kern"
        command = [driver, "dev", "--stdio", "-o", "product"]
        source.write_text(SOURCE)
        with subprocess.Popen(command, cwd=root, text=True, stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE) as process:
            for edit in (False, True):
                if edit:
                    source.write_text(SOURCE.replace("u32", "u16"))
                start = time.perf_counter_ns()
                process.stdin.write("run\n")
                process.stdin.flush()
                line = process.stdout.readline()
                elapsed = time.perf_counter_ns() - start
                reply = json.loads(line)
                if not reply["ok"] or reply["result"]["run"]["stdout"] != "42":
                    raise ValueError(line)
                objects = reply["result"]["objects"]
                if objects["units"] != 8 or (not edit and objects["hits"]):
                    raise ValueError(objects)
            process.stdin.close()
            if process.wait():
                raise RuntimeError("kern dev failed")
            return elapsed, objects["hits"]


def main():
    if len(sys.argv) != 3:
        sys.exit("usage: signature.py BEFORE AFTER")
    drivers = [Path(path).resolve() for path in sys.argv[1:]]
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["pair", "reference_ns", "selfhost_ns", "reference_hits", "selfhost_hits"])
    samples = []
    for i in range(13):
        row = [0] * 4
        for j in (i % 2, 1 - i % 2):
            row[j], row[j + 2] = sample(drivers[j])
        if i:
            samples.append(row)
            writer.writerow([i, *row])
    before, after, old_hits, new_hits = map(statistics.median, zip(*samples))
    print("median ms", round(before / 1e6, 2), round(after / 1e6, 2),
          "median object hits", old_hits, new_hits, file=sys.stderr)


if __name__ == "__main__":
    main()
