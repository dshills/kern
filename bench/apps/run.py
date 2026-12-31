"""Build and compare five real CLI applications with checked deterministic inputs."""
import argparse
import gzip
import json
import os
import platform
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]
os.environ.update(LC_ALL="C")
os.environ.pop("RIPGREP_CONFIG_PATH", None)


def run(*args, cwd=ROOT):
    proc = subprocess.run(args, cwd=cwd, text=True, stdout=subprocess.PIPE)
    if proc.returncode:
        raise RuntimeError(f"{args} failed: {proc.stdout}")
    return proc.stdout.strip()


def measure(work, compiler=None):
    if compiler is None:
        kern = work / "kern"
        run("go", "build", "-buildvcs=false", "-o", kern, "./cmd/kern")
    else:
        kern = compiler.resolve(strict=True)
    logs = "".join(
        f"event {i % 97} {'timeout' if i % 113 == 0 else 'complete'} record-{i:06d}\n"
        for i in range(100000)
    ).encode()
    (work / "log").write_bytes(logs)
    (work / "log.gz").write_bytes(gzip.compress(logs, mtime=0))
    rows = [{"id": i, "ok": i % 7 != 0} for i in range(50000)]
    (work / "records").write_text(json.dumps(rows, separators=(",", ":")))
    query = ".[] | select(.ok == false) | .id"
    awk = "{ total += $2 } END { print total }"
    search = ["-j1", "-n", "-H", "timeout", "log"]
    suites = [
        ("krg", "log", search, ["rg", *search]),
        ("kawk", "log", [awk, "log"], ["awk", awk, "log"]),
        ("kq", "records", ["-c", query, "records"], ["jq", "-c", query, "records"]),
        ("ksort", "log", ["log"], ["sort", "log"]),
        ("kzip", "log.gz", ["-d"], ["gzip", "-dc"]),
    ]
    result = {"host": [platform.system(), platform.release(), platform.machine()],
              "base": run("git", "rev-parse", "HEAD"), "tools": {}, "cases": {}}
    result["compiler"] = run(kern, "--version")
    if platform.system() == "Darwin":
        result["cpu"] = run("sysctl", "-n", "machdep.cpu.brand_string")
    result["tools"]["clang"] = run("clang", "--version").splitlines()[0]
    for name, corpus, args, rival in suites:
        build = [kern, "build", "--opt=release", "-o", work / name]
        if name == "krg":
            run(*build, cwd=ROOT / "tools/krg")
        else:
            run(*build, f"examples/{name}/{name}.kern")
        tool = shutil.which(rival[0])
        if not tool:
            raise RuntimeError(f"Install {rival[0]} first")
        result["tools"][rival[0]] = tool
        options = ["--input=log.gz"] if name == "kzip" else []
        report = json.loads(run(kern, "bench", "--runs=10", *options, "--",
                                "./"+name, *args, "--vs", *rival, cwd=work))
        report["input_bytes"] = (work / corpus).stat().st_size
        result["cases"][name] = report
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path,
                        help="use an existing Kern driver instead of building the Go reference")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        print(json.dumps(measure(Path(directory), args.compiler), indent=2))
