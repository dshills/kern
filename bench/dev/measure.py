"""Measure real edits. Pass paths to a Kern binary and scale-1 stress.kern."""
import csv
import json
import statistics
import subprocess as sp
import sys
import tempfile
import time
from pathlib import Path

kern = str(Path(sys.argv[1]).resolve())
stress = Path(sys.argv[2]).read_text()
out = csv.writer(sys.stdout, lineterminator="\n")
out.writerow(["workload", "action", "round", "cli_ns", "dev_ns", "hits", "units"])


def measure(root, workload, action, edit, runs, expected):
    cmd = [kern, action]
    if action == "test":
        cmd += ["--engine=interp", "--opt=debug"]
    if action == "build":
        cmd += ["-o", "cli-app", "--cache=objects"]
    with sp.Popen([kern, "dev", "--stdio", "-o", "dev-app"], cwd=root,
                  stdin=sp.PIPE, stdout=sp.PIPE) as p:
        cli, dev = [], []
        for i in range(runs + 1):
            edit(i)
            for mode in (["cli", "dev"] if i % 2 else ["dev", "cli"]):
                start = time.perf_counter_ns()
                if mode == "dev":
                    p.stdin.write((action + "\n").encode())
                    p.stdin.flush()
                    reply = p.stdout.readline()
                    dev.append(time.perf_counter_ns() - start)
                    event = json.loads(reply)
                    assert event["ok"], event
                    report = event["result"]
                    assert report["sequence"] == i + 1
                    if action == "test":
                        assert report["tests"]["pass"] == 12, report
                else:
                    reply = sp.check_output(cmd, cwd=root)
                    cli.append(time.perf_counter_ns() - start)
                    if action == "test":
                        assert json.loads(reply)["result"]["summary"]["pass"] == 12
                if action == "build":
                    result = sp.check_output(["./" + mode + "-app"], cwd=root)
                    if mode == "dev":
                        dev_result = result
                    else:
                        cli_result = result
            if action == "build":
                assert dev_result == cli_result and dev_result.startswith(b"checksum=")
                assert i == 0 or dev_result != previous
                previous = dev_result
                units, hits = (report["objects"][s] for s in ("units", "hits"))
            else:
                units, hits = report["modules"], report["hits"]
                if i:
                    assert hits == expected and hits < units, report
                    if action == "check":
                        assert report.get("function"), report
            if i:
                out.writerow([workload, action, i, cli[-1], dev[-1], hits, units])
                sys.stdout.flush()
        p.stdin.close()
        assert p.wait() == 0
        print(workload, action, *[round(statistics.median(t[1:]) / 1e6, 2)
                                  for t in (cli, dev)], file=sys.stderr)


with tempfile.TemporaryDirectory() as work:
    root = Path(work)
    (root / "kern.mod").write_text('{"entry":"app.kern"}')
    imports = []
    tests = []
    for n in range(12):
        name = "lib" + str(n)
        (root / name).mkdir()
        imports.append(f'import "{name}"')
        body = [f"module {name}", "func Value() -> u64 { return 100u64 }"]
        for j in range(20):
            body.append(f"func add{j}(x: u64) -> u64 {{ return x + {j}u64 }}")
        (root / name / "lib.kern").write_text("\n".join(body) + "\n")
        tests.append(f"func test_{n}() {{ expect({name}.Value() >= 100u64) }}")
    app = root / "app.kern"
    app.write_text("\n".join(["module app", *imports, "func main() -> i32 { return 0i32 }", ""]))
    test_file = root / "app_test.kern"
    test_file.write_text("\n".join(["module app", *tests, ""]))
    leaf = root / "lib0/lib.kern"
    text = leaf.read_text()

    def change_leaf(i):
        leaf.write_text(text.replace("100u64", f"{100+i}u64"))

    for action in ("check", "test"):
        measure(root, "modules", action, change_leaf, 24, 12)
    test_file.unlink()
    assert stress.count("dag_fn_119(acc, 120u64") == 1

    def change_stress(i):
        app.write_text(stress.replace("dag_fn_119(acc, 120u64", f"dag_fn_119(acc, {120+i}u64"))

    measure(root, "stress", "check", change_stress, 16, 0)
    measure(root, "stress", "build", change_stress, 12, None)
