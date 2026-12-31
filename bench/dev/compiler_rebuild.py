#!/usr/bin/env python3
"""Alternate clean rebuilds of the Go seed and the self-hosted compiler.

These are different implementations. Use realworld.py -w go-kern for
matched source workloads. No repository build outputs are overwritten.
"""
import argparse
import json
import os
from pathlib import Path
import platform
import shutil
import statistics
import subprocess
import tempfile
import time

from realworld import (ROOT, build_kern_probe, inspect_kern_runtime_cache,
                       make_go_env, make_kern_env, sha256_file)


def run(cmd, env, cwd=ROOT):
    return subprocess.run(cmd, env=env, cwd=cwd, check=True, timeout=600,
                          stdout=subprocess.PIPE, text=True).stdout


def compare(work, compiler, rounds, go):
    probe = build_kern_probe(work)
    std = work / "go-stdlib"
    go_env = make_go_env(os.environ, std, work)
    go_env.update(CGO_ENABLED="0", GOWORK="off", GOPROXY="off")
    cache = work / "runtime"
    cache.mkdir()
    kern_env = make_kern_env(os.environ, cache, ROOT, None)
    flags = ["-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-buildid="]
    # Listing without -export does not compile any project packages.
    deps = run([go, "list", "-deps", "-f", "{{if .Standard}}{{.ImportPath}}{{end}}",
                "./cmd/kern"], go_env).split()
    run([go, "build", *flags, *deps], go_env)
    rows = []
    hashes = {}
    for i in range(rounds + 1):
        pair = {}
        for kind in (["go", "kern"] if i % 2 == 0 else ["kern", "go"]):
            with tempfile.TemporaryDirectory(dir=work) as out:
                binary = Path(out) / "kern"
                if kind == "go":
                    # Start every run from an independent stdlib-only cache.
                    fresh = shutil.copytree(std, Path(out) / "cache")
                    env = dict(go_env, GOCACHE=str(fresh))
                    cmd = [go, "build", *flags, "-o", binary, "./cmd/kern"]
                else:
                    env = kern_env
                    cmd = [compiler, "build", "--opt=release", "-o", binary,
                           ROOT / "selfhost/main.kern"]
                started = time.perf_counter_ns()
                run(cmd, env, ROOT if kind == "go" else work)
                ms = (time.perf_counter_ns() - started) / 1e6
                digest = sha256_file(binary)
                if hashes.setdefault(kind, digest) != digest:
                    raise RuntimeError(f"{kind} produced inconsistent compiler binaries")
                if not run([binary, "--version"], kern_env, work).strip():
                    raise RuntimeError(f"{kind} version check failed")
                run([binary, "check", probe], kern_env, work)
                inspect_kern_runtime_cache(cache)
                pair[kind] = ms
        rows.append(pair)
    medians = {k: statistics.median(row[k] for row in rows[1:]) for k in hashes}
    return dict(host=platform.platform(), go=run([go, "version"], go_env).strip(),
                compiler_sha256=sha256_file(compiler), outputs=hashes,
                warmup_ms=rows[0], samples_ms=rows[1:], median_ms=medians,
                ratio=medians["kern"] / medians["go"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, default=ROOT / "dist/bootstrap/kern-self")
    parser.add_argument("--rounds", type=int, default=5)
    parser.add_argument("--go", default="go")
    args = parser.parse_args()
    if args.rounds < 1:
        parser.error("expected positive rounds")
    with tempfile.TemporaryDirectory(prefix="kern-rebuild-") as temp:
        print(json.dumps(compare(Path(temp), args.compiler.resolve(), args.rounds, args.go),
                         indent=2))
