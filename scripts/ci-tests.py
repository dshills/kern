#!/usr/bin/env python3
"""Run one Linux CI lane. No source-file allowlist or affected-test filtering."""

import argparse
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile

LANES = ("packages", "fixtures", "selfhost", "integration-a", "integration-b")


def lane(name):
    # Keep the fixture pool together and share the bootstrap across compiler tests.
    if name == "TestFixtures":
        return "fixtures"
    if name.startswith("TestSelfhost"):
        return "selfhost"
    if name < "TestQ":
        return "integration-a"
    return "integration-b"


def selection(group):
    if group == "packages":
        packages = subprocess.check_output(["go", "list", "./..."], text=True).splitlines()
        packages.remove("github.com/dshills/kern/tests")
        return packages, set()
    # Use this runner's build tags and architecture. Include examples and fuzz seeds.
    listing = subprocess.check_output(["go", "test", "./tests", "-list=."], text=True)
    names = {s for s in listing.splitlines() if s.isidentifier() and s.startswith(("Test", "Fuzz", "Example"))}
    selected = {s for s in names if lane(s) == group}
    if not selected:
        sys.exit(f"no tests discovered for {group}")
    pattern = "^(" + "|".join(map(re.escape, sorted(selected))) + ")$"
    return ["./tests", "-run", pattern], selected


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("group", choices=LANES)
    group = parser.parse_args().group
    try:
        args, expected = selection(group)
    except subprocess.CalledProcessError as exc:
        print(exc.output or "", end="", file=sys.stderr)
        sys.exit(exc.returncode)
    print(f"{group}: {len(expected)} tests" if expected else f"{len(args)} packages", flush=True)
    with tempfile.TemporaryDirectory() as folder:
        events = Path(folder) / "events.jsonl"
        with events.open("wb") as out:
            result = subprocess.run(["go", "test", "-json", "-count=1", "-timeout=40m", *args], stdout=out)
        # Preserve Go's status and diagnostics even if the timing report fails.
        if result.returncode:
            with events.open() as stream:
                for line in stream:
                    try:
                        event = json.loads(line)
                    except json.JSONDecodeError:
                        print(line, end="")
                        continue
                    output = event.get("Output", "")
                    if not output.lstrip().startswith(("=== RUN ", "=== PAUSE ", "=== CONT ",
                                                       "=== NAME ", "--- PASS:", "--- SKIP:")):
                        print(output, end="")
        report = subprocess.run([sys.executable, str(Path(__file__).with_name("test-timings.py")), str(events)])
        if result.returncode or report.returncode:
            sys.exit(1)
        if expected:
            with events.open() as stream:
                ran = {e["Test"] for e in map(json.loads, stream)
                       if e["Action"] == "run" and "/" not in e.get("Test", "")}
            if ran != expected:
                sys.exit(f"unexpected test selection: {sorted(ran ^ expected)}")


if __name__ == "__main__":
    main()
