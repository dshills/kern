#!/usr/bin/env python3
"""Automated CLI test suite and differential fuzzer for examples/kload.

Builds kload.kern in both debug and release modes using the local Kern compiler
and runs functional, boundary, error-handling, overflow, fuzz, and scale tests
against both binaries.
"""

from __future__ import annotations

import argparse
import os
import random
import shutil
import subprocess
import sys
import tempfile
import time
from collections import defaultdict
from pathlib import Path

I64_MAX = (1 << 63) - 1  # 9223372036854775807
MAX_TIME = 1_000_000_000
MAX_UNITS = 1_000_000

SCRIPT_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPT_DIR.parent.parent
KLOAD_SRC = SCRIPT_DIR / "kload.kern"


def reference_oracle(
    reservations: list[tuple[str, int, int, int]],
    queries: list[tuple[str, int, int]],
) -> list[tuple[int, int, int]] | None:
    """Independent exact Python reference solver (arbitrary-precision ints).

    Returns list of (peak, first, area) or None if any query area > I64_MAX.
    """
    by_name: dict[str, list[tuple[int, int]]] = defaultdict(list)
    for name, s, e, u in reservations:
        by_name[name].append((s, u))
        by_name[name].append((e, -u))

    profiles: dict[str, list[tuple[int, int, int]]] = {}
    for name, evs in by_name.items():
        evs.sort()
        segs: list[tuple[int, int, int]] = []
        cur = 0
        i = 0
        n = len(evs)
        while i < n:
            t = evs[i][0]
            while i < n and evs[i][0] == t:
                cur += evs[i][1]
                i += 1
            if i < n:
                nxt = evs[i][0]
                if cur > 0 and nxt > t:
                    segs.append((t, nxt, cur))
        profiles[name] = segs

    answers: list[tuple[int, int, int]] = []
    for name, qs, qe in queries:
        segs = profiles.get(name)
        if not segs:
            answers.append((0, qs, 0))
            continue
        peak = 0
        first = qs
        area = 0
        for s, e, u in segs:
            if e <= qs:
                continue
            if s >= qe:
                break
            lo = qs if qs > s else s
            hi = qe if qe < e else e
            if u > peak:
                peak = u
                first = lo
            area += u * (hi - lo)
        if area > I64_MAX:
            return None
        answers.append((peak, first, area))
    return answers


def format_workload(
    reservations: list[tuple[str, int, int, int]],
    queries: list[tuple[str, int, int]],
    sep: str = "\n",
    trailing_newline: bool = True,
) -> bytes:
    lines = [f"R {n} {s} {e} {u}" for n, s, e, u in reservations]
    lines.extend(f"Q {n} {s} {e}" for n, s, e in queries)
    text = sep.join(lines)
    if trailing_newline and lines:
        text += sep
    return text.encode("ascii")


def format_expected(answers: list[tuple[int, int, int]]) -> bytes:
    return "".join(f"{p} {f} {a}\n" for p, f, a in answers).encode("ascii")


def run_cli(
    binary: Path, payload: bytes, args: list[str] | None = None
) -> subprocess.CompletedProcess[bytes]:
    cmd = [str(binary)]
    if args:
        cmd.extend(args)
    return subprocess.run(cmd, input=payload, capture_output=True, check=False)


def assert_ok(binary: Path, label: str, payload: bytes, expected_stdout: bytes) -> float:
    t0 = time.perf_counter()
    proc = run_cli(binary, payload)
    dt = time.perf_counter() - t0
    if proc.returncode != 0:
        raise AssertionError(
            f"[{binary.name}] {label}: expected exit 0, got {proc.returncode}\n"
            f"stderr={proc.stderr!r}\nstdout={proc.stdout[:200]!r}"
        )
    if proc.stdout != expected_stdout:
        raise AssertionError(
            f"[{binary.name}] {label}: stdout mismatch\n"
            f"expected={expected_stdout[:400]!r}\n"
            f"actual  ={proc.stdout[:400]!r}"
        )
    return dt


def assert_fail(
    binary: Path, label: str, payload: bytes, args: list[str] | None = None
) -> None:
    proc = run_cli(binary, payload, args=args)
    if proc.returncode == 0:
        raise AssertionError(
            f"[{binary.name}] {label}: expected nonzero exit, got 0\n"
            f"stdout={proc.stdout[:200]!r}"
        )
    if proc.stdout != b"":
        raise AssertionError(
            f"[{binary.name}] {label}: expected empty stdout on error, got {proc.stdout[:200]!r}"
        )


def build_exact_i64_max_workload(extra_unit_time: int = 0) -> list[tuple[str, int, int, int]]:
    # 9223 * 1_000_000 * 1_000_000_000 + 372_036 * 1_000_000_000 + 854_775_807 = I64_MAX
    res: list[tuple[str, int, int, int]] = [
        ("big", 0, MAX_TIME, MAX_UNITS) for _ in range(9223)
    ]
    res.append(("big", 0, MAX_TIME, 372_036))
    res.append(("big", 0, 854_775_807 + extra_unit_time, 1))
    return res


def run_suite_for_binary(binary: Path, mode_name: str) -> None:
    with open(os.devnull, "rb") as sink:
        result = subprocess.run([str(binary)], input=b"Q cpu 0 1\n", stdout=sink,
                                stderr=subprocess.PIPE, timeout=10)
    if result.returncode != 1 or b"standard output" not in result.stderr:
        raise AssertionError(f"failed stdout write went undetected: {result}")
    passed = 1

    # 1. Core functional tests
    functional_cases: list[tuple[str, bytes, bytes]] = [
        (
            "single_reservation_and_subqueries",
            b"R cpu 10 20 5\n"
            b"Q cpu 0 10\n"
            b"Q cpu 0 15\n"
            b"Q cpu 10 20\n"
            b"Q cpu 12 18\n"
            b"Q cpu 15 25\n"
            b"Q cpu 20 30\n"
            b"Q cpu 0 30\n",
            b"0 0 0\n"
            b"5 10 25\n"
            b"5 10 50\n"
            b"5 12 30\n"
            b"5 15 25\n"
            b"0 20 0\n"
            b"5 10 50\n",
        ),
        (
            "overlapping_arbitrary_order_and_duplicates",
            b"R gpu 20 30 4\n"
            b"R gpu 10 25 3\n"
            b"R gpu 10 25 3\n"
            b"R gpu 15 20 10\n"
            b"Q gpu 0 40\n"
            b"Q gpu 10 15\n"
            b"Q gpu 15 20\n"
            b"Q gpu 20 25\n"
            b"Q gpu 25 30\n"
            b"Q gpu 18 28\n",
            # [10,15):6, [15,20):16, [20,25):10, [25,30):4
            # area(0..40) = 30 + 80 + 50 + 20 = 180
            # area(18..28) = 16*2 + 10*5 + 4*3 = 32 + 50 + 12 = 94
            b"16 15 180\n"
            b"6 10 30\n"
            b"16 15 80\n"
            b"10 20 50\n"
            b"4 25 20\n"
            b"16 18 94\n",
        ),
        (
            "touching_intervals_no_phantom_spike_and_equal_merge",
            b"R net 0 10 7\n"
            b"R net 10 20 7\n"
            b"R net 20 30 12\n"
            b"R net 30 40 7\n"
            b"Q net 0 20\n"
            b"Q net 5 15\n"
            b"Q net 0 40\n"
            b"Q net 10 20\n"
            b"Q net 19 21\n",
            b"7 0 140\n"
            b"7 5 70\n"
            b"12 20 330\n"
            b"7 10 70\n"
            b"12 20 19\n",
        ),
        (
            "earliest_peak_ties_and_gaps",
            b"R disk 10 15 8\n"
            b"R disk 25 30 8\n"
            b"R disk 40 45 8\n"
            b"Q disk 0 50\n"
            b"Q disk 12 50\n"
            b"Q disk 15 25\n"
            b"Q disk 15 50\n"
            b"Q disk 30 40\n"
            b"Q disk 30 50\n",
            b"8 10 120\n"
            b"8 12 104\n"
            b"0 15 0\n"
            b"8 25 80\n"
            b"0 30 0\n"
            b"8 40 40\n",
        ),
        (
            "zero_reservations_and_unknown_resources",
            b"Q unknown_1 0 1\n"
            b"Q unknown_2 999999999 1000000000\n",
            b"0 0 0\n"
            b"0 999999999 0\n",
        ),
        (
            "case_sensitivity_and_identifier_edge_chars",
            b"R _ 0 10 1\n"
            b"R 0 0 10 2\n"
            b"R a 0 10 3\n"
            b"R A 0 10 4\n"
            b"R A_b_0123456789_xyz_9876543210_12 0 10 5\n"
            b"Q _ 0 10\n"
            b"Q 0 0 10\n"
            b"Q a 0 10\n"
            b"Q A 0 10\n"
            b"Q A_b_0123456789_xyz_9876543210_12 0 10\n"
            b"Q a_b_0123456789_xyz_9876543210_12 0 10\n",
            b"1 0 10\n"
            b"2 0 20\n"
            b"3 0 30\n"
            b"4 0 40\n"
            b"5 0 50\n"
            b"0 0 0\n",
        ),
        (
            "whitespace_crlf_mixed_blank_lines_no_final_newline",
            b"\n\r\n   \t  \r\n"
            b"  \t R\t  res1   0\x0b10\x0c7  \r\n"
            b"\n"
            b"R res1 5 15 3\n"
            b"   \n"
            b"  Q\tres1   0   20  ",
            b"10 5 100\n",
        ),
        (
            "time_and_unit_extremes",
            b"R maxr 0 1000000000 1000000\n"
            b"R minr 999999999 1000000000 1\n"
            b"Q maxr 0 1000000000\n"
            b"Q minr 0 1000000000\n"
            b"Q minr 999999999 1000000000\n",
            b"1000000 0 1000000000000000\n"
            b"1 999999999 1\n"
            b"1 999999999 1\n",
        ),
    ]

    for label, payload, expected in functional_cases:
        assert_ok(binary, label, payload, expected)
        passed += 1

    # 2. Invalid syntax / range / order / no-query / CLI args tests (MUST exit nonzero, zero stdout)
    invalid_cases: list[tuple[str, bytes]] = [
        ("empty_stdin", b""),
        ("only_lf", b"\n\n"),
        ("only_crlf_and_spaces", b"   \t \r\n\r\n  "),
        ("only_reservations_no_queries", b"R a 0 10 5\nR b 1 2 1\n"),
        ("r_after_q_immediate", b"Q a 0 10\nR a 0 10 1\n"),
        ("r_after_q_with_blank_lines", b"R a 0 10 1\n\nQ a 0 10\n\nR b 0 10 1\n"),
        ("lowercase_r", b"r a 0 10 1\nQ a 0 10\n"),
        ("lowercase_q", b"q a 0 10\n"),
        ("unknown_tag", b"X a 0 10 1\nQ a 0 10\n"),
        ("comment_line_not_allowed", b"# comment\nQ a 0 10\n"),
        ("r_too_few_fields", b"R a 0 10\nQ a 0 10\n"),
        ("r_too_many_fields", b"R a 0 10 1 2\nQ a 0 10\n"),
        ("q_too_few_fields", b"Q a 0\n"),
        ("q_too_many_fields", b"Q a 0 10 1\n"),
        ("name_len_33", b"Q " + b"a" * 33 + b" 0 10\n"),
        ("name_hyphen", b"Q cpu-0 0 10\n"),
        ("name_dot", b"Q cpu.0 0 10\n"),
        ("name_slash", b"Q cpu/0 0 10\n"),
        ("name_non_ascii", "Q café 0 10\n".encode("utf-8")),
        ("non_ascii_nbsp_separator", b"Q\xc2\xa0cpu 0 10\n"),
        ("nul_byte_in_input", b"Q a\x00b 0 10\n"),
        ("lone_cr_between_lines", b"R a 0 10 1\rQ a 0 10\n"),
        ("lone_cr_at_eof", b"Q a 0 10\r"),
        ("double_cr_before_lf", b"Q a 0 10\r\r\n"),
        ("r_start_eq_end", b"R a 10 10 1\nQ a 0 20\n"),
        ("r_start_gt_end", b"R a 11 10 1\nQ a 0 20\n"),
        ("q_start_eq_end", b"Q a 0 0\n"),
        ("q_start_gt_end", b"Q a 10 9\n"),
        ("time_above_max_r", b"R a 0 1000000001 1\nQ a 0 10\n"),
        ("time_above_max_q", b"Q a 0 1000000001\n"),
        ("time_huge_digits", b"Q a 0 999999999999999999999999999999\n"),
        ("time_negative", b"Q a -1 10\n"),
        ("time_plus_sign", b"Q a +0 10\n"),
        ("time_float", b"Q a 0 10.0\n"),
        ("time_hex", b"Q a 0 0x10\n"),
        ("units_zero", b"R a 0 10 0\nQ a 0 10\n"),
        ("units_above_max", b"R a 0 10 1000001\nQ a 0 10\n"),
        ("units_negative", b"R a 0 10 -5\nQ a 0 10\n"),
        ("units_plus", b"R a 0 10 +5\nQ a 0 10\n"),
        ("valid_query_then_invalid_query", b"Q a 0 10\nQ a 10 10\n"),
    ]

    for label, payload in invalid_cases:
        assert_fail(binary, label, payload)
        passed += 1

    # Unexpected CLI arg should fail with empty stdout
    assert_fail(binary, "unexpected_cli_arg", b"Q a 0 10\n", args=["--bogus"])
    passed += 1

    # 3. 64-bit signed area boundary & overflow tests
    # 3a. Exact i64::MAX across 2 segments ([0, 854775807) and [854775807, 1000000000))
    exact_max_res = build_exact_i64_max_workload(extra_unit_time=0)
    exact_max_queries = [
        ("big", 0, MAX_TIME),
        ("big", 0, 854_775_807),
        ("big", 854_775_807, MAX_TIME),
    ]
    exact_max_ans = reference_oracle(exact_max_res, exact_max_queries)
    assert exact_max_ans is not None and exact_max_ans[0][2] == I64_MAX
    assert_ok(
        binary,
        "exact_i64_max_area",
        format_workload(exact_max_res, exact_max_queries),
        format_expected(exact_max_ans),
    )
    passed += 1

    # 3b. Single-segment exact i64::MAX? Add multiple segments across full range
    # to specifically stress prefix_area (l < r with mid_area > 0) hitting exact I64_MAX.
    multi_seg_res: list[tuple[str, int, int, int]] = [
        ("ms", 0, MAX_TIME, MAX_UNITS) for _ in range(9223)
    ]
    multi_seg_res.append(("ms", 100, 999_999_900, 372_036))  # missing 200 * 372_036 = 74_407_200
    multi_seg_res.append(("ms", 0, 100, 372_036))
    multi_seg_res.append(("ms", 999_999_900, MAX_TIME, 372_036))
    # Split 854_775_807 across 3 disjoint intervals so segment tree + prefix_area mid > 0 are hit
    multi_seg_res.append(("ms", 1000, 200_001_000, 1))
    multi_seg_res.append(("ms", 300_000_000, 600_000_000, 1))
    multi_seg_res.append(("ms", 645_224_193, MAX_TIME, 1))  # 354_775_807
    # Total extra: 200_000_000 + 300_000_000 + 354_775_807 = 854_775_807 -> EXACT I64_MAX!
    multi_seg_q = [("ms", 0, MAX_TIME), ("ms", 500, 999_999_500)]
    multi_seg_ans = reference_oracle(multi_seg_res, multi_seg_q)
    assert multi_seg_ans is not None and multi_seg_ans[0][2] == I64_MAX
    assert_ok(
        binary,
        "multi_segment_exact_i64_max_area",
        format_workload(multi_seg_res, multi_seg_q),
        format_expected(multi_seg_ans),
    )
    passed += 1

    # 3c. i64::MAX + 1 overflows -> nonzero exit & ZERO stdout (even when earlier query fits!)
    overflow_res = build_exact_i64_max_workload(extra_unit_time=1)
    assert_fail(
        binary,
        "i64_max_plus_1_overflow_no_partial_stdout",
        format_workload(
            overflow_res,
            [
                ("big", 0, 100),        # valid query first
                ("big", 0, MAX_TIME),   # overflows by 1!
            ],
        ),
    )
    passed += 1

    # 3d. Total timeline area > i64::MAX (10^19), but queried windows fit within i64::MAX -> MUST SUCCEED!
    huge_timeline_res = [("huge", 0, MAX_TIME, MAX_UNITS) for _ in range(10_000)]
    huge_timeline_q = [
        ("huge", 0, 500_000_000),
        ("huge", 500_000_000, MAX_TIME),
        ("huge", 100_000_000, 900_000_000),
    ]
    huge_timeline_ans = reference_oracle(huge_timeline_res, huge_timeline_q)
    assert huge_timeline_ans is not None
    assert_ok(
        binary,
        "subwindow_fits_even_when_full_timeline_exceeds_i64_max",
        format_workload(huge_timeline_res, huge_timeline_q),
        format_expected(huge_timeline_ans),
    )
    passed += 1

    # 4. Deterministic differential fuzzing against independent Python oracle
    rng = random.Random(20261231)
    for trial in range(50):
        # Mix small dense domains (lots of ties/touching endpoints) and huge sparse domains
        domain = rng.choice([5, 12, 50, 500, 100_000, MAX_TIME])
        n_names = rng.choice([1, 2, 5, 20])
        names = [f"r_{i}" for i in range(n_names)]
        n_res = rng.randint(0, 120)
        n_q = rng.randint(1, 60)

        res_list: list[tuple[str, int, int, int]] = []
        for _ in range(n_res):
            name = rng.choice(names)
            a = rng.randint(0, domain - 1)
            b = rng.randint(a + 1, domain)
            u = rng.choice([1, 2, 5, rng.randint(1, 1000), MAX_UNITS])
            res_list.append((name, a, b, u))
            # Occasionally insert exact duplicate
            if rng.random() < 0.15:
                res_list.append((name, a, b, u))

        q_list: list[tuple[str, int, int]] = []
        for _ in range(n_q):
            name = rng.choice(names + ["absent_res"])
            a = rng.randint(0, domain - 1)
            b = rng.randint(a + 1, domain)
            q_list.append((name, a, b))

        expected_ans = reference_oracle(res_list, q_list)
        assert expected_ans is not None
        sep = "\r\n" if trial % 3 == 0 else "\n"
        trailing = trial % 2 == 0
        payload = format_workload(res_list, q_list, sep=sep, trailing_newline=trailing)
        assert_ok(binary, f"fuzz_trial_{trial}", payload, format_expected(expected_ans))
        passed += 1

    # 5. Scale tests (10,000+ reservations, 100+ queries, 1,000+ names)
    # 5a. 10,000 reservations, 100 queries, 1,000 distinct names
    rng_scale = random.Random(42)
    scale_names = [f"svc_{i:04d}" for i in range(1000)]
    scale_res: list[tuple[str, int, int, int]] = []
    for i in range(10_000):
        name = scale_names[i % 1000] if i < 1000 else rng_scale.choice(scale_names)
        s = rng_scale.randint(0, MAX_TIME - 1000)
        e = rng_scale.randint(s + 1, min(MAX_TIME, s + 50_000_000))
        u = rng_scale.randint(1, MAX_UNITS)
        scale_res.append((name, s, e, u))
    rng_scale.shuffle(scale_res)
    scale_q: list[tuple[str, int, int]] = []
    for i in range(100):
        name = scale_names[i * 10] if i < 95 else f"missing_{i}"
        s = rng_scale.randint(0, MAX_TIME - 1)
        e = rng_scale.randint(s + 1, MAX_TIME)
        scale_q.append((name, s, e))
    scale_ans = reference_oracle(scale_res, scale_q)
    assert scale_ans is not None
    dt_scale = assert_ok(
        binary,
        "scale_10000r_100q_1000names",
        format_workload(scale_res, scale_q),
        format_expected(scale_ans),
    )
    passed += 1

    # 5b. Hot-resource worst case: 10,000 reservations on ONE name, 200 queries
    hot_res: list[tuple[str, int, int, int]] = []
    for _ in range(10_000):
        s = rng_scale.randint(0, MAX_TIME - 1)
        e = rng_scale.randint(s + 1, MAX_TIME)
        u = rng_scale.randint(1, 100_000)
        hot_res.append(("hot_cpu", s, e, u))
    hot_q: list[tuple[str, int, int]] = []
    for _ in range(200):
        s = rng_scale.randint(0, MAX_TIME - 1)
        e = rng_scale.randint(s + 1, MAX_TIME)
        hot_q.append(("hot_cpu", s, e))
    hot_ans = reference_oracle(hot_res, hot_q)
    assert hot_ans is not None
    dt_hot = assert_ok(
        binary,
        "scale_10000r_200q_single_hot_name",
        format_workload(hot_res, hot_q),
        format_expected(hot_ans),
    )
    passed += 1

    # 5c. Extended scale: 20,000 reservations, 250 queries, 1,200 names
    ext_names = [f"node_{i:04d}" for i in range(1200)]
    ext_res: list[tuple[str, int, int, int]] = []
    for i in range(20_000):
        name = ext_names[i % 1200] if i < 1200 else rng_scale.choice(ext_names)
        s = rng_scale.randint(0, MAX_TIME - 1)
        e = rng_scale.randint(s + 1, MAX_TIME)
        u = rng_scale.randint(1, 50_000)
        ext_res.append((name, s, e, u))
    ext_q: list[tuple[str, int, int]] = []
    for i in range(250):
        name = ext_names[(i * 7) % 1200]
        s = rng_scale.randint(0, MAX_TIME - 1)
        e = rng_scale.randint(s + 1, MAX_TIME)
        ext_q.append((name, s, e))
    ext_ans = reference_oracle(ext_res, ext_q)
    assert ext_ans is not None
    dt_ext = assert_ok(
        binary,
        "scale_20000r_250q_1200names",
        format_workload(ext_res, ext_q),
        format_expected(ext_ans),
    )
    passed += 1

    print(
        f"PASS [{mode_name}] {passed} test groups passed "
        f"(10k/100q/1k-names: {dt_scale*1000:.1f}ms, "
        f"10k/200q/1-hot: {dt_hot*1000:.1f}ms, "
        f"20k/250q/1.2k-names: {dt_ext*1000:.1f}ms)"
    )


def resolve_kern_compiler(explicit: str | None, tmpdir: Path) -> Path:
    if explicit:
        p = Path(explicit)
        if not p.is_file():
            raise SystemExit(f"kern compiler not found: {p}")
        return p
    env_kern = os.environ.get("KERN")
    if env_kern and Path(env_kern).is_file():
        return Path(env_kern)
    found = shutil.which("kern")
    if found:
        return Path(found)
    # Fallback: build from local repo
    built = tmpdir / "kern"
    print(f"Building kern compiler to {built} ...", flush=True)
    subprocess.run(
        ["go", "build", "-o", str(built), "./cmd/kern"],
        cwd=REPO_ROOT,
        check=True,
    )
    return built


def main() -> int:
    parser = argparse.ArgumentParser(description="Build and test kload (debug & release).")
    parser.add_argument("--kern", help="Path to kern compiler binary")
    args = parser.parse_args()

    with tempfile.TemporaryDirectory(prefix="kload-test-") as tmp:
        tmpdir = Path(tmp)
        kern = resolve_kern_compiler(args.kern, tmpdir)

        debug_bin = tmpdir / "kload-debug"
        release_bin = tmpdir / "kload-release"

        for opt, out_bin in [("debug", debug_bin), ("release", release_bin)]:
            proc = subprocess.run(
                [str(kern), "build", f"--opt={opt}", "-o", str(out_bin), str(KLOAD_SRC)],
                cwd=REPO_ROOT,
                capture_output=True,
                text=True,
                check=False,
            )
            if proc.returncode != 0:
                print(f"Failed to build kload ({opt}):\n{proc.stdout}\n{proc.stderr}", file=sys.stderr)
                return 1

        # Run Kern unit test suite (interpreter + native debug & release)
        unit = subprocess.run(
            [str(kern), "test", "--human"],
            cwd=SCRIPT_DIR,
            capture_output=True,
            text=True,
            check=False,
        )
        if unit.returncode != 0:
            print(f"kern test failed:\n{unit.stdout}\n{unit.stderr}", file=sys.stderr)
            return 1
        print(f"PASS [kern test] {unit.stdout.strip().splitlines()[-1]}")

        run_suite_for_binary(debug_bin, "debug")
        run_suite_for_binary(release_bin, "release")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
