#!/usr/bin/env python3
"""Practical real-world benchmark suite for the self-hosted Kern compiler.

Workloads:
  selfhost       Kern compiling itself (selfhost/main.kern: check, debug, release)
  krg-release    Real tools/krg clean release build + deterministic search verification
  krg-edit-test  Real tools/krg persistent dev --affected fail/repair with newline shifts
  go-kern        Matched Go/Kern generated stress workload with isolated stdlib/runtime caches,
                 verifying the runtime checksum on every single build

Compatible with Python 3.9+ on Linux and macOS (standard library only).
"""

import argparse
import csv
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import platform
import shlex
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from typing import Any, Dict, List, Optional, Sequence, Tuple

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

import realworld_gen  # noqa: E402

ROOT = SCRIPT_DIR.parents[1]
ALL_WORKLOADS = ("selfhost", "krg-release", "krg-edit-test", "go-kern")
SCHEMA_VERSION = 1

CSV_COLUMNS = [
    "workload",
    "mode",
    "lang",
    "phase",
    "round",
    "elapsed_ns",
    "verify_or_exec_ns",
    "bin_bytes",
    "omitted",
    "object_hits",
    "units",
    "line_delta",
    "runtime_cache_entries",
    "checksum_or_digest",
    "verified",
]


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while True:
            chunk = f.read(1 << 20)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def ns_to_ms(value: float) -> float:
    return round(value / 1e6, 3)


def summarize_ns(values: Sequence[int]) -> Dict[str, Any]:
    if not values:
        return {"count": 0, "min_ms": None, "median_ms": None, "max_ms": None}
    return {
        "count": len(values),
        "min_ms": ns_to_ms(min(values)),
        "median_ms": ns_to_ms(statistics.median(values)),
        "max_ms": ns_to_ms(max(values)),
    }


def run_capture(
    cmd: Sequence[str],
    cwd: Optional[Path] = None,
    env: Optional[Dict[str, str]] = None,
    timeout: Optional[int] = None,
) -> subprocess.CompletedProcess:
    proc = subprocess.run(
        list(cmd),
        cwd=str(cwd) if cwd is not None else None,
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        timeout=timeout,
    )
    return proc


def checked_output_text(cmd: Sequence[str], cwd: Optional[Path] = None) -> str:
    try:
        proc = run_capture(cmd, cwd=cwd, timeout=30)
    except OSError:
        return ""
    if proc.returncode != 0:
        return ""
    return proc.stdout.decode("utf-8", errors="replace").strip()


def resolve_executable(path_str: Optional[str], default_name: str) -> Optional[Path]:
    if path_str:
        p = Path(path_str).expanduser().resolve()
        if not p.is_file() or not os.access(str(p), os.X_OK):
            raise SystemExit("Executable not found or not runnable: %s" % p)
        return p
    found = shutil.which(default_name)
    if not found:
        return None
    return Path(found).resolve()


def is_kern_home(directory: Path) -> bool:
    return (
        (directory / "std").is_dir()
        and (directory / "runtime" / "hosted" / "src" / "kern_rt.c").is_file()
    )


def detect_compiler_home(compiler: Path) -> Optional[Path]:
    # Mirrors selfhost/resolve/driver.kern checkout_home layout:
    # <home>/dist/bootstrap/kern-self or <home>/bin/kern
    for candidate in (compiler.parent, compiler.parent.parent, compiler.parent.parent.parent):
        if is_kern_home(candidate):
            return candidate
    return None


def detect_cpu_model() -> str:
    sys_name = platform.system()
    if sys_name == "Darwin":
        out = checked_output_text(["sysctl", "-n", "machdep.cpu.brand_string"])
        if out:
            return out
    elif sys_name == "Linux":
        cpuinfo = Path("/proc/cpuinfo")
        if cpuinfo.is_file():
            for line in cpuinfo.read_text(encoding="utf-8", errors="replace").splitlines():
                if ":" in line:
                    key, val = line.split(":", 1)
                    if key.strip() in ("model name", "Model", "Hardware"):
                        val = val.strip()
                        if val:
                            return val
    return platform.processor() or platform.machine()


def collect_repo_info() -> Dict[str, Any]:
    rev = checked_output_text(["git", "rev-parse", "HEAD"], cwd=ROOT)
    status = checked_output_text(["git", "status", "--porcelain"], cwd=ROOT)
    return {
        "root": str(ROOT),
        "git_rev": rev or None,
        "git_dirty": bool(status) if rev else None,
    }


def collect_host_info() -> Dict[str, Any]:
    return {
        "system": platform.system(),
        "release": platform.release(),
        "machine": platform.machine(),
        "cpu": detect_cpu_model(),
        "cpu_count": os.cpu_count(),
        "python_version": platform.python_version(),
    }


def prepare_clang_bin_dir(clang_path: Optional[Path], scratch: Path) -> Tuple[Optional[Path], Optional[Path]]:
    """Resolve clang and, when explicitly given, wrap it in a private bin dir."""
    if clang_path is not None:
        bin_dir = scratch / "clang-bin"
        bin_dir.mkdir(parents=True, exist_ok=True)
        shim = bin_dir / "clang"
        shim.write_text("#!/bin/sh\nexec %s \"$@\"\n" % shlex.quote(str(clang_path)), encoding="utf-8")
        shim.chmod(0o700)
        return clang_path, bin_dir
    found = resolve_executable(None, "clang")
    return found, None


def make_kern_env(
    base_env: Dict[str, str],
    cache_dir: Path,
    kern_root_override: Optional[Path],
    clang_bin_dir: Optional[Path],
) -> Dict[str, str]:
    env = dict(base_env)
    for var in ("KERN_FRONT", "KERN_FRONT_SHA256", "KERN_NO_RUNTIME_CACHE"):
        env.pop(var, None)
    env["XDG_CACHE_HOME"] = str(cache_dir)
    env["KERN_NO_RUNTIME_CACHE"] = ""
    if kern_root_override is not None:
        env["KERN_ROOT"] = str(kern_root_override)
    if clang_bin_dir is not None:
        old_path = env.get("PATH", "")
        env["PATH"] = str(clang_bin_dir) + (os.pathsep + old_path if old_path else "")
    return env


def inspect_kern_runtime_cache(cache_dir: Path) -> int:
    """Assert clean builds never populate kern-llvm-v1 and return runtime object count."""
    if (cache_dir / "kern-llvm-v1").exists():
        raise RuntimeError("Unexpected application LLVM object cache in %s" % cache_dir)
    support = cache_dir / "kern-runtime-v1"
    if not support.is_dir():
        return 0
    return len(list(support.glob("*.obj")))


def count_kern_sources(directories: Sequence[Path], include_tests: bool = False) -> Tuple[int, int]:
    seen = set()
    files = 0
    loc = 0
    for d in directories:
        if not d.is_dir():
            continue
        for path in sorted(d.rglob("*.kern")):
            real = path.resolve()
            if real in seen:
                continue
            if not include_tests and path.name.endswith("_test.kern"):
                continue
            seen.add(real)
            files += 1
            loc += path.read_text(encoding="utf-8", errors="replace").count("\n")
    return files, loc


def build_kern_probe(scratch: Path) -> Path:
    probe = scratch / "probe_check.kern"
    if not probe.exists():
        probe.write_text(
            'module probe\n'
            'func main() -> i32 {\n'
            '    x := 40u64 + 2u64\n'
            '    if x == 42u64 { return 0i32 }\n'
            '    return 1i32\n'
            '}\n',
            encoding="utf-8",
        )
    return probe


# ============================================================================
# WORKLOAD 1: selfhost (Kern compiling itself)
# ============================================================================


def format_proc_error(proc: subprocess.CompletedProcess) -> str:
    err = proc.stderr.decode("utf-8", errors="replace").strip()
    out = proc.stdout.decode("utf-8", errors="replace").strip()
    parts: List[str] = []
    if err:
        parts.append("stderr=%s" % err[:400])
    if out:
        parts.append("stdout=%s" % out[:400])
    return "; ".join(parts) if parts else "(no output)"


def run_selfhost(
    compiler: Path,
    kern_root_override: Optional[Path],
    clang_bin_dir: Optional[Path],
    scratch: Path,
    rounds: int,
    warmups: int,
    fresh_runtime_cache: bool,
) -> Dict[str, Any]:
    work = scratch / "selfhost"
    work.mkdir(parents=True, exist_ok=True)
    entry = ROOT / "selfhost" / "main.kern"
    if not entry.is_file():
        raise RuntimeError("Missing selfhost entry: %s" % entry)
    probe = build_kern_probe(work)
    src_files, src_loc = count_kern_sources(
        [ROOT / "selfhost", ROOT / "examples" / "selfhost_parser" / "syntax"],
        include_tests=False,
    )
    shared_cache = work / "xdg-cache"
    shared_cache.mkdir(parents=True, exist_ok=True)

    warmup_rows: List[Dict[str, Any]] = []
    sample_rows: List[Dict[str, Any]] = []

    for mode in ("check", "debug", "release"):
        total_iters = warmups + rounds
        for idx in range(total_iters):
            is_warmup = idx < warmups
            tag = "warm-%d" % (idx + 1) if is_warmup else "run-%d" % (idx - warmups + 1)
            run_num = (idx + 1) if is_warmup else (idx - warmups + 1)
            if fresh_runtime_cache and not is_warmup:
                cache_dir = work / ("cache-%s-%s" % (mode, tag))
                cache_dir.mkdir(parents=True, exist_ok=True)
            else:
                cache_dir = shared_cache
            env = make_kern_env(os.environ, cache_dir, kern_root_override, clang_bin_dir)

            if mode == "check":
                cmd = [str(compiler), "check", str(entry)]
                t0 = time.perf_counter_ns()
                proc = run_capture(cmd, cwd=work, env=env, timeout=300)
                elapsed_ns = time.perf_counter_ns() - t0
                if proc.returncode != 0:
                    raise RuntimeError(
                        "selfhost check failed (%d): %s"
                        % (proc.returncode, format_proc_error(proc))
                    )
                reply = json.loads(proc.stdout.decode("utf-8"))
                if not reply.get("ok") or reply.get("diagnostics"):
                    raise RuntimeError("selfhost check reported diagnostics: %r" % (reply,))
                row: Dict[str, Any] = {
                    "mode": mode,
                    "round": run_num,
                    "elapsed_ns": elapsed_ns,
                    "verified": True,
                }
            else:
                # Keep the output basename constant ("kern-self") so linker
                # ad-hoc signatures on macOS are not perturbed by filenames.
                out_dir = work / ("out-%s-%s" % (mode, tag))
                out_dir.mkdir(parents=True, exist_ok=True)
                out_bin = out_dir / "kern-self"
                cmd = [str(compiler), "build", "--opt=" + mode, "-o", str(out_bin), str(entry)]
                t0 = time.perf_counter_ns()
                proc = run_capture(cmd, cwd=work, env=env, timeout=600)
                elapsed_ns = time.perf_counter_ns() - t0
                if proc.returncode != 0:
                    raise RuntimeError(
                        "selfhost %s build failed (%d): %s"
                        % (mode, proc.returncode, format_proc_error(proc))
                    )
                rt_entries = inspect_kern_runtime_cache(cache_dir)
                bin_bytes = out_bin.stat().st_size
                bin_digest = sha256_file(out_bin)

                # Verify the freshly built compiler executes and checks valid Kern code.
                verify_env = make_kern_env(os.environ, cache_dir, ROOT, clang_bin_dir)
                vt0 = time.perf_counter_ns()
                v_ver = run_capture([str(out_bin), "--version"], cwd=work, env=verify_env, timeout=30)
                if v_ver.returncode != 0 or not v_ver.stdout.strip():
                    raise RuntimeError(
                        "built selfhost %s --version failed (%d): %s"
                        % (mode, v_ver.returncode, v_ver.stderr.decode("utf-8", errors="replace")[:300])
                    )
                v_chk = run_capture([str(out_bin), "check", str(probe)], cwd=work, env=verify_env, timeout=60)
                verify_ns = time.perf_counter_ns() - vt0
                if v_chk.returncode != 0:
                    raise RuntimeError(
                        "built selfhost %s probe check failed (%d): %s"
                        % (mode, v_chk.returncode, v_chk.stderr.decode("utf-8", errors="replace")[:300])
                    )
                v_reply = json.loads(v_chk.stdout.decode("utf-8"))
                if not v_reply.get("ok") or v_reply.get("diagnostics"):
                    raise RuntimeError("built selfhost %s probe check rejected valid file: %r" % (mode, v_reply))
                row = {
                    "mode": mode,
                    "round": run_num,
                    "elapsed_ns": elapsed_ns,
                    "verify_ns": verify_ns,
                    "bin_bytes": bin_bytes,
                    "bin_sha256": bin_digest,
                    "runtime_cache_entries": rt_entries,
                    "verified": True,
                }
                # Clean up intermediate binary after verification to keep scratch small.
                out_bin.unlink()

            if is_warmup:
                warmup_rows.append(row)
            else:
                sample_rows.append(row)

    summary: Dict[str, Any] = {}
    for mode in ("check", "debug", "release"):
        rows = [r for r in sample_rows if r["mode"] == mode]
        entry_summary = summarize_ns([r["elapsed_ns"] for r in rows])
        if mode != "check" and rows:
            entry_summary["bin_bytes_median"] = int(statistics.median([r["bin_bytes"] for r in rows]))
            entry_summary["verify_median_ms"] = ns_to_ms(statistics.median([r["verify_ns"] for r in rows]))
            entry_summary["runtime_cache_entries"] = [r["runtime_cache_entries"] for r in rows]
        summary[mode] = entry_summary

    print(
        "[selfhost] median ms: check=%.2f debug=%.2f release=%.2f"
        % (
            summary["check"]["median_ms"],
            summary["debug"]["median_ms"],
            summary["release"]["median_ms"],
        ),
        file=sys.stderr,
    )

    return {
        "status": "ok",
        "source_entry": "selfhost/main.kern",
        "source_files": src_files,
        "source_loc": src_loc,
        "fresh_runtime_cache": fresh_runtime_cache,
        "warmups": warmup_rows,
        "samples": sample_rows,
        "summary": summary,
    }


# ============================================================================
# WORKLOAD 2: krg-release (real tools/krg clean release build + verification)
# ============================================================================


def prepare_krg_fixture(corpus_dir: Path) -> Dict[str, Any]:
    corpus_dir.mkdir(parents=True, exist_ok=True)
    log_path = corpus_dir / "log.txt"
    total_lines = 25000
    expected_timeouts = 0
    lines: List[bytes] = []
    for i in range(total_lines):
        if i % 113 == 0:
            state = "timeout"
            expected_timeouts += 1
        else:
            state = "complete"
        lines.append(("event %d %s record-%05d\n" % (i % 97, state, i)).encode("ascii"))
    log_bytes = b"".join(lines)
    log_path.write_bytes(log_bytes)

    tree = corpus_dir / "tree"
    tree.mkdir(parents=True, exist_ok=True)
    (tree / ".git").mkdir(exist_ok=True)
    (tree / ".gitignore").write_text("ignored.kern\n", encoding="utf-8")
    (tree / "ignored.kern").write_text("module ignored\nfunc hidden() {}\n", encoding="utf-8")
    sub = tree / "pkg"
    sub.mkdir(exist_ok=True)
    (tree / "alpha.kern").write_text(
        "module alpha\nfunc run_alpha() -> u64 { return 1u64 }\nfunc helper() -> u64 { return 2u64 }\n",
        encoding="utf-8",
    )
    (sub / "beta.kern").write_text(
        "module beta\nfunc parse_beta() -> u64 { return 3u64 }\n",
        encoding="utf-8",
    )
    (sub / "notes.txt").write_text("func not_a_kern_file()\n", encoding="utf-8")

    return {
        "log_lines": total_lines,
        "log_bytes": len(log_bytes),
        "expected_timeouts": expected_timeouts,
        "cases": [
            {"name": "literal", "args": ["-j1", "-n", "-F", "timeout", "log.txt"], "expect_rc": 0, "sort": False},
            {"name": "folded", "args": ["-j1", "-i", "-c", "TIMEOUT", "log.txt"], "expect_rc": 0, "sort": False},
            {"name": "regex", "args": ["-j1", "-c", "timeout record-[0-9]{5}", "log.txt"], "expect_rc": 0, "sort": False},
            {"name": "tree-ignore", "args": ["-j1", "-n", "func ", "."], "expect_rc": 0, "sort": True, "subdir": "tree"},
            {"name": "tree-glob", "args": ["-j1", "-n", "-g", "*.kern", "-g", "!ignored.kern", "func ", "."], "expect_rc": 0, "sort": True, "subdir": "tree"},
            {"name": "absent", "args": ["-j1", "-c", "definitely_absent_needle_xyz", "log.txt"], "expect_rc": 1, "sort": False},
        ],
    }


def verify_krg_binary(krg_bin: Path, corpus_dir: Path, fixture: Dict[str, Any]) -> Tuple[int, str]:
    env = dict(os.environ, LC_ALL="C", HOME=str(corpus_dir), XDG_CONFIG_HOME=str(corpus_dir))
    hasher = hashlib.sha256()
    t0 = time.perf_counter_ns()

    ver = run_capture([str(krg_bin), "--version"], cwd=corpus_dir, env=env, timeout=30)
    if ver.returncode != 0 or b"krg" not in ver.stdout:
        raise RuntimeError("krg --version failed (%d): %r" % (ver.returncode, ver.stdout + ver.stderr))

    expected_count = str(fixture["expected_timeouts"]).encode("ascii")
    for case in fixture["cases"]:
        case_cwd = corpus_dir / case["subdir"] if case.get("subdir") else corpus_dir
        proc = run_capture([str(krg_bin)] + case["args"], cwd=case_cwd, env=env, timeout=60)
        if proc.returncode != case["expect_rc"] or proc.stderr:
            raise RuntimeError(
                "krg case %s failed: rc=%d stderr=%r"
                % (case["name"], proc.returncode, proc.stderr[:300])
            )
        out = proc.stdout
        if case["sort"]:
            out = b"\n".join(sorted(out.splitlines()))
        if case["name"] in ("folded", "regex") and out.strip() != expected_count:
            raise RuntimeError(
                "krg case %s expected count %r, got %r" % (case["name"], expected_count, out.strip())
            )
        if case["name"] == "literal" and out.count(b"\n") != fixture["expected_timeouts"]:
            raise RuntimeError(
                "krg case literal expected %d lines, got %d"
                % (fixture["expected_timeouts"], out.count(b"\n"))
            )
        if case["name"] == "tree-ignore":
            if b"ignored.kern" in out or b"notes.txt" not in out or out.count(b"func ") != 4:
                raise RuntimeError("krg case tree-ignore unexpected output: %r" % (out,))
        if case["name"] == "tree-glob":
            if b"ignored.kern" in out or b"notes.txt" in out or out.count(b"func ") != 3:
                raise RuntimeError("krg case tree-glob unexpected output: %r" % (out,))
        if case["name"] == "absent" and out:
            raise RuntimeError("krg case absent produced unexpected stdout: %r" % (out,))
        hasher.update(case["name"].encode("ascii"))
        hasher.update(b":")
        hasher.update(str(proc.returncode).encode("ascii"))
        hasher.update(b":")
        hasher.update(out)
        hasher.update(b"\n")

    elapsed_ns = time.perf_counter_ns() - t0
    return elapsed_ns, hasher.hexdigest()


def run_krg_release(
    compiler: Path,
    kern_root_override: Optional[Path],
    clang_bin_dir: Optional[Path],
    scratch: Path,
    rounds: int,
    warmups: int,
    fresh_runtime_cache: bool,
) -> Dict[str, Any]:
    work = scratch / "krg-release"
    work.mkdir(parents=True, exist_ok=True)
    krg_src = shutil.copytree(ROOT / "tools" / "krg", work / "src")
    corpus_dir = work / "corpus"
    fixture = prepare_krg_fixture(corpus_dir)
    src_files, src_loc = count_kern_sources([krg_src], include_tests=False)

    shared_cache = work / "xdg-cache"
    shared_cache.mkdir(parents=True, exist_ok=True)

    warmup_rows: List[Dict[str, Any]] = []
    sample_rows: List[Dict[str, Any]] = []
    expected_digest: Optional[str] = None

    total_iters = warmups + rounds
    for idx in range(total_iters):
        is_warmup = idx < warmups
        tag = "warm-%d" % (idx + 1) if is_warmup else "run-%d" % (idx - warmups + 1)
        run_num = (idx + 1) if is_warmup else (idx - warmups + 1)
        if fresh_runtime_cache and not is_warmup:
            cache_dir = work / ("cache-%s" % tag)
            cache_dir.mkdir(parents=True, exist_ok=True)
        else:
            cache_dir = shared_cache
        env = make_kern_env(os.environ, cache_dir, kern_root_override, clang_bin_dir)
        out_dir = work / ("out-%s" % tag)
        out_dir.mkdir(parents=True, exist_ok=True)
        out_bin = out_dir / "krg"

        cmd = [str(compiler), "build", "--opt=release", "-o", str(out_bin)]
        t0 = time.perf_counter_ns()
        proc = run_capture(cmd, cwd=krg_src, env=env, timeout=300)
        elapsed_ns = time.perf_counter_ns() - t0
        if proc.returncode != 0:
            raise RuntimeError(
                "krg clean release build failed (%d): %s"
                % (proc.returncode, format_proc_error(proc))
            )
        rt_entries = inspect_kern_runtime_cache(cache_dir)
        bin_bytes = out_bin.stat().st_size
        bin_digest = sha256_file(out_bin)
        verify_ns, fixture_digest = verify_krg_binary(out_bin, corpus_dir, fixture)
        if expected_digest is None:
            expected_digest = fixture_digest
        elif fixture_digest != expected_digest:
            raise RuntimeError("krg fixture digest mismatch: %s != %s" % (fixture_digest, expected_digest))
        out_bin.unlink()

        row = {
            "mode": "release",
            "round": run_num,
            "elapsed_ns": elapsed_ns,
            "verify_ns": verify_ns,
            "bin_bytes": bin_bytes,
            "bin_sha256": bin_digest,
            "fixture_sha256": fixture_digest,
            "runtime_cache_entries": rt_entries,
            "verified": True,
        }
        if is_warmup:
            warmup_rows.append(row)
        else:
            sample_rows.append(row)

    rel_summary = summarize_ns([r["elapsed_ns"] for r in sample_rows])
    if sample_rows:
        rel_summary["bin_bytes_median"] = int(statistics.median([r["bin_bytes"] for r in sample_rows]))
        rel_summary["verify_median_ms"] = ns_to_ms(statistics.median([r["verify_ns"] for r in sample_rows]))
        rel_summary["runtime_cache_entries"] = [r["runtime_cache_entries"] for r in sample_rows]

    print(
        "[krg-release] median ms: release=%.2f (verify=%.2fms)"
        % (rel_summary["median_ms"], rel_summary.get("verify_median_ms", 0.0)),
        file=sys.stderr,
    )

    return {
        "status": "ok",
        "source_dir": "tools/krg",
        "source_files": src_files,
        "source_loc": src_loc,
        "fresh_runtime_cache": fresh_runtime_cache,
        "fixture": {
            "log_lines": fixture["log_lines"],
            "log_bytes": fixture["log_bytes"],
            "cases": [c["name"] for c in fixture["cases"]],
        },
        "expected_fixture_sha256": expected_digest,
        "warmups": warmup_rows,
        "samples": sample_rows,
        "summary": {"release": rel_summary},
    }


# ============================================================================
# WORKLOAD 3: krg-edit-test (affected fail/repair with newline shifts)
# ============================================================================

KRG_LITERAL_ANCHOR = (
    "    if b >= 65u8 && b <= 90u8 { return b | 32u8 }\n"
    "    return b"
)


def make_krg_fail_edit(original: str, round_index: int) -> str:
    """Create a body-local bug in krg.ascii_lower with a varying positive newline shift."""
    if original.count(KRG_LITERAL_ANCHOR) != 1:
        raise RuntimeError("Expected unique ascii_lower anchor in tools/krg/literal.kern")
    pad_lines = 2 + (round_index % 3)  # +2..+4 comment lines plus +2 expanded if lines => +4..+6 lines
    pad = "".join(
        "    // bench fail shift round %d line %d\n" % (round_index, k)
        for k in range(pad_lines)
    )
    replacement = (
        pad
        + "    if b >= 65u8 && b <= 90u8 {\n"
        + "        return b\n"
        + "    }\n"
        + "    return b"
    )
    return original.replace(KRG_LITERAL_ANCHOR, replacement, 1)


def make_krg_repair_edit(original: str, round_index: int) -> str:
    """Restore krg.ascii_lower correctness while shifting line counts differently."""
    if original.count(KRG_LITERAL_ANCHOR) != 1:
        raise RuntimeError("Expected unique ascii_lower anchor in tools/krg/literal.kern")
    pad_lines = 1 + ((round_index + 1) % 3)  # +1..+3 comment lines => strictly distinct from +4..+6 fail edit
    pad = "".join(
        "    // bench repair shift round %d line %d\n" % (round_index, k)
        for k in range(pad_lines)
    )
    replacement = pad + KRG_LITERAL_ANCHOR
    return original.replace(KRG_LITERAL_ANCHOR, replacement, 1)


def require_worker_emission(objects: Dict[str, Any], phase: str, project: str = "krg") -> None:
    # Runtime support is compiled separately and is excluded from units and hits.
    units, hits = objects.get("units"), objects.get("hits")
    emitted = objects.get("worker_units")
    if (type(units) is not int or type(hits) is not int or not 0 <= hits < units
            or type(emitted) is not int or emitted != units - hits):
        raise RuntimeError(
            f"{project} {phase} requires LLVM worker emission for every changed unit "
            f"(units={units}, hits={hits}, worker_units={emitted}). "
            "Check KERN_LLVM_WORKER and rebuild the helper for this compiler."
        )


def run_krg_edit_test(
    compiler: Path,
    kern_root_override: Optional[Path],
    clang_bin_dir: Optional[Path],
    scratch: Path,
    rounds: int,
    warmups: int,
    engine: str = "native",
    require_worker: bool = False,
) -> Dict[str, Any]:
    work = scratch / "krg-edit-test"
    work.mkdir(parents=True, exist_ok=True)
    krg_src = shutil.copytree(ROOT / "tools" / "krg", work / "src")
    cache_dir = work / "xdg-cache"
    cache_dir.mkdir(parents=True, exist_ok=True)
    env = make_kern_env(os.environ, cache_dir, kern_root_override, clang_bin_dir)

    literal_path = krg_src / "literal.kern"
    original = literal_path.read_text(encoding="utf-8")
    prev_lines = original.count("\n")

    proc = subprocess.Popen(
        [str(compiler), "dev", "--stdio", "--affected"] + (["--engine=jit"] if engine == "jit" else []),
        cwd=str(krg_src),
        env=env,
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )

    def send_test() -> Tuple[int, Dict[str, Any]]:
        assert proc.stdin is not None and proc.stdout is not None
        t0 = time.perf_counter_ns()
        proc.stdin.write("test\n")
        proc.stdin.flush()
        line = proc.stdout.readline()
        elapsed = time.perf_counter_ns() - t0
        if not line:
            err = proc.stderr.read() if proc.stderr is not None else ""
            raise RuntimeError("kern dev --stdio exited unexpectedly: %s" % err[:500])
        return elapsed, json.loads(line)

    warmup_rows: List[Dict[str, Any]] = []
    sample_rows: List[Dict[str, Any]] = []

    try:
        init_ns, init_reply = send_test()
        if not init_reply.get("ok") or init_reply.get("diagnostics"):
            raise RuntimeError("krg initial test failed: %r" % (init_reply,))
        init_res = init_reply["result"]
        init_tests = init_res["tests"]
        init_pass = int(init_tests["pass"])
        if init_pass <= 0 or int(init_tests.get("fail", 0)) != 0 or int(init_res.get("omitted", 0)) != 0:
            raise RuntimeError("Unexpected krg initial test counts: %r" % (init_res,))
        init_obj = init_res.get("objects") or {}
        if require_worker:
            require_worker_emission(init_obj, "initial")
        initial_record = {
            "elapsed_ns": init_ns,
            "ok": True,
            "pass": init_pass,
            "fail": 0,
            "omitted": 0,
            "units": int(init_obj.get("units", 0)),
            "object_hits": int(init_obj.get("hits", 0)),
            "support_units": int(init_obj.get("support_units", 0)),
            "support_hits": int(init_obj.get("support_hits", 0)),
            "planned_link": bool(init_obj.get("planned_link", False)),
            "line_count": prev_lines,
        }

        total_iters = warmups + rounds
        for idx in range(total_iters):
            is_warmup = idx < warmups
            run_num = (idx + 1) if is_warmup else (idx - warmups + 1)

            # 1. Fail edit with newline shift
            broken = make_krg_fail_edit(original, idx + 1)
            fail_lines = broken.count("\n")
            fail_delta = fail_lines - prev_lines
            if fail_delta == 0:
                raise RuntimeError("Expected nonzero newline shift on fail edit")
            literal_path.write_text(broken, encoding="utf-8")
            prev_lines = fail_lines

            fail_ns, fail_reply = send_test()
            fail_res = fail_reply["result"]
            if fail_reply.get("ok") or fail_reply.get("diagnostics"):
                raise RuntimeError("Expected clean compile + test failure, got: %r" % (fail_reply,))
            if fail_res.get("binary_reused"):
                raise RuntimeError("Fail edit unexpectedly reused binary: %r" % (fail_res,))
            f_tests = fail_res["tests"]
            f_pass = int(f_tests["pass"])
            f_fail = int(f_tests["fail"])
            f_omit = int(fail_res.get("omitted", 0))
            if f_fail < 1 or f_omit < 1 or (f_pass + f_fail + f_omit) != init_pass:
                raise RuntimeError("Unexpected affected fail counts: %r" % (fail_res,))
            if fail_res.get("function") != "krg.ascii_lower":
                raise RuntimeError("Expected single-function edit krg.ascii_lower, got: %r" % (fail_res,))
            failures = fail_res.get("failures") or []
            failing_names = [f["name"] for f in failures]
            if len(failing_names) != f_fail:
                raise RuntimeError("Failure detail count mismatch: %r" % (fail_res,))
            for failure in failures:
                runs = failure.get("runs") or []
                if not runs or not all(r.get("engine") == engine for r in runs):
                    raise RuntimeError("Expected %s engine failure record: %r" % (engine, failure))
            f_obj = fail_res.get("objects") or {}
            if require_worker:
                require_worker_emission(f_obj, "failure")
            fail_row = {
                "round": run_num,
                "phase": "fail",
                "elapsed_ns": fail_ns,
                "ok": False,
                "pass": f_pass,
                "fail": f_fail,
                "omitted": f_omit,
                "function": fail_res.get("function"),
                "line_count": fail_lines,
                "line_delta": fail_delta,
                "units": int(f_obj.get("units", 0)),
                "object_hits": int(f_obj.get("hits", 0)),
                "support_units": int(f_obj.get("support_units", 0)),
                "support_hits": int(f_obj.get("support_hits", 0)),
                "planned_link": bool(f_obj.get("planned_link", False)),
                "link_plan_reused": bool(f_obj.get("link_plan_reused", False)),
                "fast_link": bool(f_obj.get("fast_link", False)),
                "worker_units": int(f_obj.get("worker_units", 0)),
                "failing_tests": failing_names,
                "verified": True,
            }

            # 2. Repair edit with newline shift
            repaired = make_krg_repair_edit(original, idx + 1)
            rep_lines = repaired.count("\n")
            rep_delta = rep_lines - prev_lines
            if rep_delta == 0:
                raise RuntimeError("Expected nonzero newline shift on repair edit")
            literal_path.write_text(repaired, encoding="utf-8")
            prev_lines = rep_lines

            rep_ns, rep_reply = send_test()
            rep_res = rep_reply["result"]
            if not rep_reply.get("ok") or rep_reply.get("diagnostics"):
                raise RuntimeError("Expected passing repair test, got: %r" % (rep_reply,))
            if rep_res.get("binary_reused"):
                raise RuntimeError("Repair edit unexpectedly reused binary: %r" % (rep_res,))
            r_tests = rep_res["tests"]
            r_pass = int(r_tests["pass"])
            r_fail = int(r_tests["fail"])
            r_omit = int(rep_res.get("omitted", 0))
            if r_fail != 0 or r_pass < 1 or r_omit < 1 or (r_pass + r_omit) != init_pass:
                raise RuntimeError("Unexpected affected repair counts: %r" % (rep_res,))
            if rep_res.get("function") != "krg.ascii_lower":
                raise RuntimeError("Expected single-function repair krg.ascii_lower, got: %r" % (rep_res,))
            r_obj = rep_res.get("objects") or {}
            if require_worker:
                require_worker_emission(r_obj, "repair")
            rep_row = {
                "round": run_num,
                "phase": "repair",
                "elapsed_ns": rep_ns,
                "ok": True,
                "pass": r_pass,
                "fail": r_fail,
                "omitted": r_omit,
                "function": rep_res.get("function"),
                "line_count": rep_lines,
                "line_delta": rep_delta,
                "units": int(r_obj.get("units", 0)),
                "object_hits": int(r_obj.get("hits", 0)),
                "support_units": int(r_obj.get("support_units", 0)),
                "support_hits": int(r_obj.get("support_hits", 0)),
                "planned_link": bool(r_obj.get("planned_link", False)),
                "link_plan_reused": bool(r_obj.get("link_plan_reused", False)),
                "fast_link": bool(r_obj.get("fast_link", False)),
                "worker_units": int(r_obj.get("worker_units", 0)),
                "failing_tests": [],
                "verified": True,
            }

            if is_warmup:
                warmup_rows.extend([fail_row, rep_row])
            else:
                sample_rows.extend([fail_row, rep_row])
    finally:
        if proc.stdin is not None:
            try:
                proc.stdin.close()
            except OSError:
                pass
        rc = proc.wait(timeout=30)
        stderr_tail = proc.stderr.read() if proc.stderr is not None else ""
        if rc != 0:
            raise RuntimeError("kern dev --stdio exited with %d: %s" % (rc, stderr_tail[:500]))

    fail_rows = [r for r in sample_rows if r["phase"] == "fail"]
    rep_rows = [r for r in sample_rows if r["phase"] == "repair"]
    cycle_totals = [f["elapsed_ns"] + r["elapsed_ns"] for f, r in zip(fail_rows, rep_rows)]

    fail_summary = summarize_ns([r["elapsed_ns"] for r in fail_rows])
    if fail_rows:
        fail_summary["median_object_hits"] = statistics.median([r["object_hits"] for r in fail_rows])
        fail_summary["units"] = fail_rows[0]["units"]
        fail_summary["omitted"] = fail_rows[0]["omitted"]

    rep_summary = summarize_ns([r["elapsed_ns"] for r in rep_rows])
    if rep_rows:
        rep_summary["median_object_hits"] = statistics.median([r["object_hits"] for r in rep_rows])
        rep_summary["units"] = rep_rows[0]["units"]
        rep_summary["omitted"] = rep_rows[0]["omitted"]

    summary = {
        "initial_ms": ns_to_ms(initial_record["elapsed_ns"]),
        "fail": fail_summary,
        "repair": rep_summary,
        "cycle_total": summarize_ns(cycle_totals),
    }

    print(
        "[krg-edit-test] init=%.2fms | median fail=%.2fms repair=%.2fms (hits=%s/%s omitted=%s)"
        % (
            summary["initial_ms"],
            fail_summary["median_ms"],
            rep_summary["median_ms"],
            fail_summary.get("median_object_hits"),
            fail_summary.get("units"),
            fail_summary.get("omitted"),
        ),
        file=sys.stderr,
    )

    return {
        "status": "ok",
        "source_dir": "tools/krg",
        "engine": engine,
        "required_llvm_worker": require_worker,
        "edit_file": "literal.kern",
        "edit_function": "krg.ascii_lower",
        "initial": initial_record,
        "warmups": warmup_rows,
        "samples": sample_rows,
        "summary": summary,
    }


# ============================================================================
# WORKLOAD 4: go-kern (matched generated workload, isolated stdlib cache)
# ============================================================================


def make_go_env(base_env: Dict[str, str], go_cache: Path, go_root_scratch: Path) -> Dict[str, str]:
    go_env_file = go_root_scratch / "go.env"
    if not go_env_file.exists():
        go_env_file.write_text("", encoding="utf-8")
    env = dict(base_env)
    env["GOCACHE"] = str(go_cache)
    env["GOPATH"] = str(go_root_scratch / "gopath")
    env["GOMODCACHE"] = str(go_root_scratch / "gomodcache")
    env["GOFLAGS"] = ""
    env["GOENV"] = str(go_env_file)
    env["GOTOOLCHAIN"] = "local"
    return env


def run_go_kern(
    compiler: Path,
    go_bin: Path,
    kern_root_override: Optional[Path],
    clang_bin_dir: Optional[Path],
    scratch: Path,
    rounds: int,
    warmups: int,
    scale: int,
) -> Dict[str, Any]:
    work = scratch / "go-kern"
    work.mkdir(parents=True, exist_ok=True)

    spec = realworld_gen.spec_for_scale(scale)
    go_src_text = realworld_gen.gen_go(spec)
    kern_src_text = realworld_gen.gen_kern(spec)

    kern_src_path = work / "stress.kern"
    kern_src_path.write_text(kern_src_text, encoding="utf-8")
    go_src_bytes = go_src_text.encode("utf-8")

    locs = {
        "go": go_src_text.count("\n"),
        "kern": kern_src_text.count("\n"),
    }
    src_digests = {
        "go": sha256_bytes(go_src_bytes),
        "kern": sha256_bytes(kern_src_text.encode("utf-8")),
    }

    # 1. Pre-warm an isolated Go stdlib GOCACHE (fmt + os) for debug and release.
    go_cache = work / "gocache-std"
    go_cache.mkdir(parents=True, exist_ok=True)
    go_env = make_go_env(os.environ, go_cache, work)
    go_warm_dir = work / "go-warm"
    go_warm_dir.mkdir(parents=True, exist_ok=True)
    (go_warm_dir / "go.mod").write_text("module warm\n\ngo 1.18\n", encoding="utf-8")
    (go_warm_dir / "main.go").write_text(
        'package main\nimport (\n\t"fmt"\n\t"os"\n)\nfunc main() { fmt.Println(len(os.Args)) }\n',
        encoding="utf-8",
    )

    stdlib_warm_ns: Dict[str, int] = {}
    for mode, extra in (("debug", ["-gcflags=all=-N -l"]), ("release", [])):
        out = go_warm_dir / ("warm-" + mode)
        t0 = time.perf_counter_ns()
        proc = run_capture([str(go_bin), "build"] + extra + ["-o", str(out), "."], cwd=go_warm_dir, env=go_env, timeout=300)
        stdlib_warm_ns["go_" + mode] = time.perf_counter_ns() - t0
        if proc.returncode != 0:
            raise RuntimeError(
                "Failed to warm isolated Go stdlib cache (%s): %s"
                % (mode, proc.stderr.decode("utf-8", errors="replace")[:500])
            )
        out.unlink()

    # 2. Pre-warm an isolated Kern runtime cache (std/io) without caching user LLVM objects.
    kern_cache = work / "kern-xdg-cache"
    kern_cache.mkdir(parents=True, exist_ok=True)
    kern_env = make_kern_env(os.environ, kern_cache, kern_root_override, clang_bin_dir)
    kern_warm_src = work / "kern-warm.kern"
    kern_warm_src.write_text(
        'module main\nimport "std/io"\nfunc main() -> i32 { print_u64(u64(io.args().len())); println(); return 0i32 }\n',
        encoding="utf-8",
    )
    for mode in ("debug", "release"):
        out = work / ("kern-warm-" + mode)
        t0 = time.perf_counter_ns()
        proc = run_capture(
            [str(compiler), "build", "--opt=" + mode, "-o", str(out), str(kern_warm_src)],
            cwd=work,
            env=kern_env,
            timeout=300,
        )
        stdlib_warm_ns["kern_" + mode] = time.perf_counter_ns() - t0
        if proc.returncode != 0:
            raise RuntimeError(
                "Failed to warm isolated Kern runtime cache (%s): %s"
                % (mode, proc.stderr.decode("utf-8", errors="replace")[:500])
            )
        inspect_kern_runtime_cache(kern_cache)
        out.unlink()

    expected_checksum: Optional[str] = realworld_gen.SCALE_1_CHECKSUM if scale == 1 else None
    warmup_rows: List[Dict[str, Any]] = []
    sample_rows: List[Dict[str, Any]] = []

    def compile_and_check_go(mode: str, tag: str, run_num: int, order_index: int) -> Dict[str, Any]:
        # Unique module name per build guarantees 100% cold compilation of main.go
        # while reusing only the pre-warmed isolated stdlib GOCACHE.
        mod_dir = work / ("go-%s-%s" % (mode, tag))
        mod_dir.mkdir(parents=True, exist_ok=True)
        mod_name = "stress_%s_%s" % (mode, tag.replace("-", "_"))
        (mod_dir / "go.mod").write_text("module %s\n\ngo 1.18\n" % mod_name, encoding="utf-8")
        (mod_dir / "main.go").write_bytes(go_src_bytes)
        out_bin = mod_dir / "stress-go"
        extra = ["-gcflags=all=-N -l"] if mode == "debug" else []
        cmd = [str(go_bin), "build"] + extra + ["-o", str(out_bin), "."]
        t0 = time.perf_counter_ns()
        proc = run_capture(cmd, cwd=mod_dir, env=go_env, timeout=300)
        compile_ns = time.perf_counter_ns() - t0
        if proc.returncode != 0:
            raise RuntimeError(
                "Go %s build failed (%d): %s"
                % (mode, proc.returncode, proc.stderr.decode("utf-8", errors="replace")[:500])
            )
        bin_bytes = out_bin.stat().st_size
        et0 = time.perf_counter_ns()
        run_proc = run_capture([str(out_bin)], cwd=mod_dir, timeout=120)
        exec_ns = time.perf_counter_ns() - et0
        if run_proc.returncode != 0:
            raise RuntimeError(
                "Go %s binary failed (%d): %s"
                % (mode, run_proc.returncode, run_proc.stderr.decode("utf-8", errors="replace")[:300])
            )
        checksum = run_proc.stdout.decode("utf-8", errors="replace").strip()
        out_bin.unlink()
        return {
            "mode": mode,
            "lang": "go",
            "round": run_num,
            "order_index": order_index,
            "compile_ns": compile_ns,
            "exec_ns": exec_ns,
            "bin_bytes": bin_bytes,
            "checksum": checksum,
            "runtime_cache_entries": None,
            "verified": True,
        }

    def compile_and_check_kern(mode: str, tag: str, run_num: int, order_index: int) -> Dict[str, Any]:
        out_dir = work / ("kern-%s-%s" % (mode, tag))
        out_dir.mkdir(parents=True, exist_ok=True)
        out_bin = out_dir / "stress-kern"
        cmd = [str(compiler), "build", "--opt=" + mode, "-o", str(out_bin), str(kern_src_path)]
        t0 = time.perf_counter_ns()
        proc = run_capture(cmd, cwd=out_dir, env=kern_env, timeout=300)
        compile_ns = time.perf_counter_ns() - t0
        if proc.returncode != 0:
            raise RuntimeError(
                "Kern %s build failed (%d): %s"
                % (mode, proc.returncode, format_proc_error(proc))
            )
        rt_entries = inspect_kern_runtime_cache(kern_cache)
        bin_bytes = out_bin.stat().st_size
        et0 = time.perf_counter_ns()
        run_proc = run_capture([str(out_bin)], cwd=out_dir, timeout=120)
        exec_ns = time.perf_counter_ns() - et0
        if run_proc.returncode != 0:
            raise RuntimeError(
                "Kern %s binary failed (%d): %s"
                % (mode, run_proc.returncode, run_proc.stderr.decode("utf-8", errors="replace")[:300])
            )
        checksum = run_proc.stdout.decode("utf-8", errors="replace").strip()
        out_bin.unlink()
        return {
            "mode": mode,
            "lang": "kern",
            "round": run_num,
            "order_index": order_index,
            "compile_ns": compile_ns,
            "exec_ns": exec_ns,
            "bin_bytes": bin_bytes,
            "checksum": checksum,
            "runtime_cache_entries": rt_entries,
            "verified": True,
        }

    for mode in ("debug", "release"):
        total_iters = warmups + rounds
        for idx in range(total_iters):
            is_warmup = idx < warmups
            tag = "warm-%d" % (idx + 1) if is_warmup else "run-%d" % (idx - warmups + 1)
            run_num = (idx + 1) if is_warmup else (idx - warmups + 1)
            pair_order = ("go", "kern") if (idx % 2 == 0) else ("kern", "go")
            for order_index, lang in enumerate(pair_order):
                if lang == "go":
                    row = compile_and_check_go(mode, tag, run_num, order_index)
                else:
                    row = compile_and_check_kern(mode, tag, run_num, order_index)
                got = row["checksum"]
                if not got.startswith("checksum="):
                    raise RuntimeError("%s %s produced malformed checksum: %r" % (lang, mode, got))
                if expected_checksum is None:
                    expected_checksum = got
                elif got != expected_checksum:
                    raise RuntimeError(
                        "Checksum mismatch on %s %s (%s): got %r, expected %r"
                        % (lang, mode, tag, got, expected_checksum)
                    )
                if is_warmup:
                    warmup_rows.append(row)
                else:
                    sample_rows.append(row)

    summary: Dict[str, Any] = {}
    for mode in ("debug", "release"):
        mode_summary: Dict[str, Any] = {}
        for lang in ("go", "kern"):
            rows = [r for r in sample_rows if r["mode"] == mode and r["lang"] == lang]
            stats = summarize_ns([r["compile_ns"] for r in rows])
            if rows:
                med_s = statistics.median([r["compile_ns"] for r in rows]) / 1e9
                stats["exec_median_ms"] = ns_to_ms(statistics.median([r["exec_ns"] for r in rows]))
                stats["bin_bytes_median"] = int(statistics.median([r["bin_bytes"] for r in rows]))
                stats["loc_per_sec"] = round(locs[lang] / med_s, 1) if med_s > 0 else None
            mode_summary[lang] = stats
        go_med = mode_summary["go"].get("median_ms")
        kern_med = mode_summary["kern"].get("median_ms")
        mode_summary["kern_over_go"] = round(kern_med / go_med, 3) if (go_med and kern_med) else None
        summary[mode] = mode_summary

    print(
        "[go-kern scale=%d] debug median ms: go=%.2f kern=%.2f (%.2fx) | release median ms: go=%.2f kern=%.2f (%.2fx)"
        % (
            scale,
            summary["debug"]["go"]["median_ms"],
            summary["debug"]["kern"]["median_ms"],
            summary["debug"]["kern_over_go"] or 0.0,
            summary["release"]["go"]["median_ms"],
            summary["release"]["kern"]["median_ms"],
            summary["release"]["kern_over_go"] or 0.0,
        ),
        file=sys.stderr,
    )

    return {
        "status": "ok",
        "scale": scale,
        "spec": spec,
        "loc": locs,
        "source_sha256": src_digests,
        "expected_checksum": expected_checksum,
        "stdlib_cache_warm_ns": stdlib_warm_ns,
        "warmups": warmup_rows,
        "samples": sample_rows,
        "summary": summary,
    }


# ============================================================================
# REPORT SERIALIZATION, CSV EXPORT, AND REUSABLE SUMMARY RENDERING
# ============================================================================


def flatten_csv_rows(report: Dict[str, Any]) -> List[List[Any]]:
    rows: List[List[Any]] = []
    workloads = report.get("workloads") or {}

    if "selfhost" in workloads:
        for s in workloads["selfhost"].get("samples", []):
            rows.append([
                "selfhost",
                s.get("mode", ""),
                "kern",
                "",
                s.get("round", ""),
                s.get("elapsed_ns", ""),
                s.get("verify_ns", ""),
                s.get("bin_bytes", ""),
                "",
                "",
                "",
                "",
                s.get("runtime_cache_entries", ""),
                s.get("bin_sha256", ""),
                int(bool(s.get("verified", False))),
            ])

    if "krg-release" in workloads:
        for s in workloads["krg-release"].get("samples", []):
            rows.append([
                "krg-release",
                s.get("mode", "release"),
                "kern",
                "",
                s.get("round", ""),
                s.get("elapsed_ns", ""),
                s.get("verify_ns", ""),
                s.get("bin_bytes", ""),
                "",
                "",
                "",
                "",
                s.get("runtime_cache_entries", ""),
                s.get("fixture_sha256", ""),
                int(bool(s.get("verified", False))),
            ])

    if "krg-edit-test" in workloads:
        w = workloads["krg-edit-test"]
        mode = "dev-affected-jit" if w.get("engine") == "jit" else "dev-affected"
        init = w.get("initial")
        if init:
            rows.append([
                "krg-edit-test",
                mode,
                "kern",
                "initial",
                0,
                init.get("elapsed_ns", ""),
                "",
                "",
                init.get("omitted", ""),
                init.get("object_hits", ""),
                init.get("units", ""),
                0,
                "",
                "",
                1,
            ])
        for s in w.get("samples", []):
            rows.append([
                "krg-edit-test",
                mode,
                "kern",
                s.get("phase", ""),
                s.get("round", ""),
                s.get("elapsed_ns", ""),
                "",
                "",
                s.get("omitted", ""),
                s.get("object_hits", ""),
                s.get("units", ""),
                s.get("line_delta", ""),
                "",
                "",
                int(bool(s.get("verified", False))),
            ])

    if "go-kern" in workloads:
        for s in workloads["go-kern"].get("samples", []):
            rows.append([
                "go-kern",
                s.get("mode", ""),
                s.get("lang", ""),
                "",
                s.get("round", ""),
                s.get("compile_ns", ""),
                s.get("exec_ns", ""),
                s.get("bin_bytes", ""),
                "",
                "",
                "",
                "",
                "" if s.get("runtime_cache_entries") is None else s.get("runtime_cache_entries"),
                s.get("checksum", ""),
                int(bool(s.get("verified", False))),
            ])

    return rows


def extract_metric_map(report: Dict[str, Any]) -> List[Tuple[str, str]]:
    """Return ordered (metric_name, formatted_value) pairs for a report."""
    items: List[Tuple[str, str]] = []
    workloads = report.get("workloads") or {}

    if "selfhost" in workloads:
        s = workloads["selfhost"].get("summary", {})
        for mode in ("check", "debug", "release"):
            m = s.get(mode, {})
            if m.get("median_ms") is not None:
                items.append(("selfhost %s" % mode, "%.2f ms (min %.2f / max %.2f)" % (m["median_ms"], m["min_ms"], m["max_ms"])))

    if "krg-release" in workloads:
        m = workloads["krg-release"].get("summary", {}).get("release", {})
        if m.get("median_ms") is not None:
            items.append(("krg clean release", "%.2f ms (min %.2f / max %.2f)" % (m["median_ms"], m["min_ms"], m["max_ms"])))

    if "krg-edit-test" in workloads:
        s = workloads["krg-edit-test"].get("summary", {})
        prefix = "krg dev jit" if workloads["krg-edit-test"].get("engine") == "jit" else "krg dev"
        if s.get("initial_ms") is not None:
            items.append((prefix + " initial", "%.2f ms" % s["initial_ms"]))
        for phase in ("fail", "repair"):
            m = s.get(phase, {})
            if m.get("median_ms") is not None:
                items.append((
                    prefix + " %s (shifted)" % phase,
                    "%.2f ms (hits %s/%s, omit %s)" % (
                        m["median_ms"],
                        m.get("median_object_hits"),
                        m.get("units"),
                        m.get("omitted"),
                    ),
                ))

    if "go-kern" in workloads:
        w = workloads["go-kern"]
        s = w.get("summary", {})
        for mode in ("debug", "release"):
            mm = s.get(mode, {})
            go_m = mm.get("go", {})
            kn_m = mm.get("kern", {})
            if go_m.get("median_ms") is not None and kn_m.get("median_ms") is not None:
                ratio = mm.get("kern_over_go")
                items.append(("go-kern %s go" % mode, "%.2f ms (exec %.2f ms)" % (go_m["median_ms"], go_m.get("exec_median_ms", 0.0))))
                items.append((
                    "go-kern %s kern" % mode,
                    "%.2f ms (exec %.2f ms, %.2fx vs go)" % (kn_m["median_ms"], kn_m.get("exec_median_ms", 0.0), ratio or 0.0),
                ))
    return items


def render_markdown_summary(reports: Sequence[Dict[str, Any]]) -> str:
    lines: List[str] = []
    if len(reports) == 1:
        rep = reports[0]
        host = rep.get("host", {})
        tc = rep.get("toolchains", {})
        cfg = rep.get("config", {})
        title = rep.get("label") or ("%s/%s" % (host.get("system", "?"), host.get("machine", "?")))
        lines.append("# Kern Real-World Dev Benchmark (%s)" % title)
        lines.append("")
        lines.append("- **Host**: `%s %s (%s)` — %s (%s CPUs)" % (
            host.get("system"), host.get("release"), host.get("machine"),
            host.get("cpu"), host.get("cpu_count"),
        ))
        lines.append("- **Kern**: `%s` (`%s`)" % (
            tc.get("kern", {}).get("version"), tc.get("kern", {}).get("path"),
        ))
        if tc.get("clang", {}).get("version"):
            lines.append("- **Clang**: `%s`" % tc["clang"]["version"])
        if tc.get("go", {}).get("version"):
            lines.append("- **Go**: `%s`" % tc["go"]["version"])
        lines.append("- **Config**: rounds=%s, warmups=%s, scale=%s, workloads=%s" % (
            cfg.get("rounds"), cfg.get("warmups"), cfg.get("scale"), ",".join(cfg.get("workloads", [])),
        ))
        lines.append("")
        lines.append("| Metric | Result |")
        lines.append("|---|---|")
        for key, val in extract_metric_map(rep):
            lines.append("| %s | %s |" % (key, val))
        lines.append("")
        return "\n".join(lines)

    # Multi-report comparison table
    col_names: List[str] = []
    maps: List[Dict[str, str]] = []
    ordered_keys: List[str] = []
    for idx, rep in enumerate(reports):
        host = rep.get("host", {})
        name = rep.get("label") or ("%s-%s-%d" % (host.get("system", "host"), host.get("machine", "arch"), idx + 1))
        col_names.append(name)
        m: Dict[str, str] = {}
        for k, v in extract_metric_map(rep):
            m[k] = v
            if k not in ordered_keys:
                ordered_keys.append(k)
        maps.append(m)

    lines.append("# Kern Real-World Dev Benchmark Comparison")
    lines.append("")
    lines.append("| Metric | " + " | ".join(col_names) + " |")
    lines.append("|---|" + "|".join(["---"] * len(col_names)) + "|")
    for k in ordered_keys:
        vals = [m.get(k, "—") for m in maps]
        lines.append("| %s | %s |" % (k, " | ".join(vals)))
    lines.append("")
    return "\n".join(lines)


def write_text_file(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content, encoding="utf-8")


def write_csv_file(path: Path, report: Dict[str, Any]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("w", newline="", encoding="utf-8") as stream:
        writer = csv.writer(stream, lineterminator="\n")
        writer.writerow(CSV_COLUMNS)
        writer.writerows(flatten_csv_rows(report))


# ============================================================================
# CLI
# ============================================================================


def parse_workloads(raw: str) -> List[str]:
    text = raw.strip()
    if not text or text == "all":
        return list(ALL_WORKLOADS)
    selected: List[str] = []
    for part in text.split(","):
        name = part.strip()
        if not name:
            continue
        if name == "all":
            return list(ALL_WORKLOADS)
        if name not in ALL_WORKLOADS:
            raise SystemExit(
                "Unknown workload %r. Choose from: %s" % (name, ", ".join(ALL_WORKLOADS))
            )
        if name not in selected:
            selected.append(name)
    if not selected:
        raise SystemExit("No workloads selected")
    return selected


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description=__doc__,
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    parser.add_argument("--require-llvm-worker", action="store_true",
                        help="reject krg-edit-test samples with missing or partial LLVM worker emission")
    parser.add_argument("--test-engine", choices=("native", "jit"), default="native",
                        help="engine for krg-edit-test (jit requires KERN_DEV_JIT on Apple silicon)")
    parser.add_argument(
        "--workloads", "-w",
        default="all",
        help="comma-separated subset of: %s (default: all)" % ", ".join(ALL_WORKLOADS),
    )
    parser.add_argument(
        "--list",
        action="store_true",
        help="list available workloads and exit",
    )
    parser.add_argument(
        "--quick",
        action="store_true",
        help="fast smoke/iteration preset (defaults to --rounds 1 --warmups 1 unless overridden)",
    )
    parser.add_argument(
        "--rounds",
        type=int,
        default=None,
        help="measured rounds per workload (default: 5, or 1 with --quick)",
    )
    parser.add_argument(
        "--warmups",
        type=int,
        default=None,
        help="discarded warmup rounds per workload (default: 1)",
    )
    parser.add_argument(
        "--scale",
        type=int,
        default=1,
        help="complexity multiplier for go-kern generated workload (default: 1)",
    )
    parser.add_argument(
        "--compiler",
        type=str,
        default=str(ROOT / "dist" / "bootstrap" / "kern-self"),
        help="absolute or relative path to the Kern compiler (default: dist/bootstrap/kern-self)",
    )
    parser.add_argument(
        "--kern-root",
        type=str,
        default=None,
        help="explicit KERN_ROOT directory for relocated compilers",
    )
    parser.add_argument(
        "--go",
        dest="go_bin",
        type=str,
        default=None,
        help="absolute or relative path to the Go compiler (default: go on PATH)",
    )
    parser.add_argument(
        "--clang",
        dest="clang_bin",
        type=str,
        default=None,
        help="absolute or relative path to Clang (default: clang on PATH)",
    )
    parser.add_argument(
        "--fresh-runtime-cache",
        action="store_true",
        help="use an empty XDG_CACHE_HOME on every measured selfhost/krg-release build",
    )
    parser.add_argument(
        "--scratch",
        type=str,
        default=None,
        help="base directory for temporary scratch workspaces (default: system temp)",
    )
    parser.add_argument(
        "--keep-scratch",
        action="store_true",
        help="do not delete the scratch workspace after completion",
    )
    parser.add_argument(
        "--label",
        type=str,
        default="",
        help="optional host/run label stored in the raw JSON report",
    )
    parser.add_argument(
        "--json",
        dest="json_out",
        type=str,
        default=None,
        help="write full reusable raw JSON report to PATH (use '-' for stdout)",
    )
    parser.add_argument(
        "--csv",
        dest="csv_out",
        type=str,
        default=None,
        help="write flat per-sample CSV rows to PATH",
    )
    parser.add_argument(
        "--markdown",
        dest="md_out",
        type=str,
        default=None,
        help="write Markdown summary table to PATH",
    )
    parser.add_argument(
        "--summary",
        nargs="+",
        metavar="REPORT_JSON",
        help="summarize or compare one or more saved raw JSON reports without running benchmarks",
    )
    return parser


def main(argv: Optional[Sequence[str]] = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)

    if args.list:
        for name in ALL_WORKLOADS:
            print(name)
        return 0

    if args.summary:
        reports = [json.loads(Path(p).read_text(encoding="utf-8")) for p in args.summary]
        md = render_markdown_summary(reports)
        if args.md_out:
            write_text_file(Path(args.md_out), md)
        else:
            print(md)
        return 0

    workloads = parse_workloads(args.workloads)
    if args.require_llvm_worker and "krg-edit-test" not in workloads:
        parser.error("--require-llvm-worker needs the krg-edit-test workload")
    rounds = args.rounds if args.rounds is not None else (1 if args.quick else 5)
    warmups = args.warmups if args.warmups is not None else 1
    if rounds < 1:
        parser.error("--rounds must be >= 1")
    if warmups < 0:
        parser.error("--warmups must be >= 0")
    if args.scale < 1:
        parser.error("--scale must be >= 1")

    compiler = resolve_executable(args.compiler, "kern")
    assert compiler is not None
    go_bin = resolve_executable(args.go_bin, "go") if ("go-kern" in workloads or args.go_bin) else None
    if "go-kern" in workloads and go_bin is None:
        raise SystemExit("Workload 'go-kern' requires Go; pass --go /abs/path/to/go or omit go-kern.")

    explicit_clang = resolve_executable(args.clang_bin, "clang") if args.clang_bin else None

    # Resolve KERN_ROOT policy:
    # 1. Explicit --kern-root wins.
    # 2. Existing KERN_ROOT env var is respected.
    # 3. If compiler lives inside a valid checkout/kit, leave KERN_ROOT unset so it
    #    uses its own std/, runtime/, and installed kern-runtime-release.obj.
    # 4. Otherwise (standalone relocated binary), fall back to this repo root.
    detected_home = detect_compiler_home(compiler)
    if args.kern_root:
        kern_root_override: Optional[Path] = Path(args.kern_root).expanduser().resolve()
        effective_home = kern_root_override
    elif os.environ.get("KERN_ROOT"):
        kern_root_override = Path(os.environ["KERN_ROOT"]).expanduser().resolve()
        effective_home = kern_root_override
    elif detected_home is not None:
        kern_root_override = None
        effective_home = detected_home
    else:
        kern_root_override = ROOT
        effective_home = ROOT

    scratch_base = Path(args.scratch).expanduser().resolve() if args.scratch else None
    if scratch_base is not None:
        scratch_base.mkdir(parents=True, exist_ok=True)
    scratch_path = Path(tempfile.mkdtemp(prefix="kern-realworld-", dir=str(scratch_base) if scratch_base else None)).resolve()

    try:
        clang_resolved, clang_bin_dir = prepare_clang_bin_dir(explicit_clang, scratch_path)
        if clang_resolved is None:
            raise SystemExit("Clang not found on PATH; pass --clang /abs/path/to/clang.")

        kern_ver = checked_output_text([str(compiler), "--version"])
        clang_ver_lines = checked_output_text([str(clang_resolved), "--version"]).splitlines()
        clang_ver = clang_ver_lines[0] if clang_ver_lines else ""
        go_ver = checked_output_text([str(go_bin), "version"]) if go_bin is not None else ""

        installed_rt = (effective_home / "dist" / "bootstrap" / "kern-runtime-release.obj").is_file()

        report: Dict[str, Any] = {
            "schema_version": SCHEMA_VERSION,
            "suite": "kern-dev-realworld",
            "timestamp_utc": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
            "label": args.label,
            "repo": collect_repo_info(),
            "host": collect_host_info(),
            "toolchains": {
                "kern": {
                    "path": str(compiler),
                    "sha256": sha256_file(compiler),
                    "version": kern_ver,
                    "kern_root": str(effective_home),
                    "installed_runtime_present": installed_rt,
                },
                "clang": {
                    "path": str(clang_resolved),
                    "version": clang_ver,
                },
                "go": {
                    "path": str(go_bin) if go_bin is not None else None,
                    "version": go_ver or None,
                },
            },
            "config": {
                "workloads": workloads,
                "rounds": rounds,
                "warmups": warmups,
                "quick": bool(args.quick),
                "scale": args.scale,
                "fresh_runtime_cache": bool(args.fresh_runtime_cache),
            },
            "workloads": {},
        }

        if "selfhost" in workloads:
            report["workloads"]["selfhost"] = run_selfhost(
                compiler, kern_root_override, clang_bin_dir, scratch_path,
                rounds, warmups, args.fresh_runtime_cache,
            )

        if "krg-release" in workloads:
            report["workloads"]["krg-release"] = run_krg_release(
                compiler, kern_root_override, clang_bin_dir, scratch_path,
                rounds, warmups, args.fresh_runtime_cache,
            )

        if "krg-edit-test" in workloads:
            report["workloads"]["krg-edit-test"] = run_krg_edit_test(
                compiler, kern_root_override, clang_bin_dir, scratch_path,
                rounds, warmups, args.test_engine, args.require_llvm_worker,
            )

        if "go-kern" in workloads:
            assert go_bin is not None
            report["workloads"]["go-kern"] = run_go_kern(
                compiler, go_bin, kern_root_override, clang_bin_dir, scratch_path,
                rounds, warmups, args.scale,
            )

        json_text = json.dumps(report, indent=2, sort_keys=False) + "\n"
        if args.json_out == "-":
            sys.stdout.write(json_text)
        elif args.json_out:
            write_text_file(Path(args.json_out), json_text)

        if args.csv_out:
            write_csv_file(Path(args.csv_out), report)

        md = render_markdown_summary([report])
        if args.md_out:
            write_text_file(Path(args.md_out), md)

        if args.json_out != "-":
            print()
            print(md)
    finally:
        if args.keep_scratch:
            print("Kept scratch directory: %s" % scratch_path, file=sys.stderr)
        else:
            shutil.rmtree(scratch_path, ignore_errors=True)

    return 0


if __name__ == "__main__":
    sys.exit(main())
