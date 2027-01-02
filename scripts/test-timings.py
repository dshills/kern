#!/usr/bin/env python3
"""Summarize and rank Go test and package elapsed times from `go test -json`."""

from __future__ import annotations

import argparse
from dataclasses import dataclass, field
import json
import math
import sys
from typing import Iterable, TextIO

TERMINAL_ACTIONS = frozenset({"pass", "fail", "skip"})
STATUS_PRIORITY = {"skip": 0, "pass": 1, "fail": 2}


@dataclass
class PackageTiming:
    package: str
    elapsed: float = 0.0
    status: str = ""
    runs: int = 0
    cached: bool = False


@dataclass
class TestTiming:
    package: str
    test: str
    elapsed: float = 0.0
    status: str = ""
    runs: int = 0


@dataclass
class Report:
    packages: dict[str, PackageTiming] = field(default_factory=dict)
    tests: dict[tuple[str, str], TestTiming] = field(default_factory=dict)
    failed_subtests: list[tuple[str, str]] = field(default_factory=list)
    build_failures: list[str] = field(default_factory=list)
    incomplete_packages: list[str] = field(default_factory=list)
    incomplete_tests: list[tuple[str, str]] = field(default_factory=list)
    parse_errors: list[str] = field(default_factory=list)

    @property
    def has_failure(self) -> bool:
        if not self.packages and not self.tests:
            return True
        if any(p.status == "fail" for p in self.packages.values()):
            return True
        if any(t.status == "fail" for t in self.tests.values()):
            return True
        return bool(
            self.failed_subtests
            or self.build_failures
            or self.incomplete_packages
            or self.incomplete_tests
            or self.parse_errors
        )

    def ranked_packages(self, limit: int | None = None) -> list[PackageTiming]:
        items = sorted(self.packages.values(), key=lambda p: (-p.elapsed, p.package))
        return items[:limit] if limit and limit > 0 else items

    def ranked_tests(self, limit: int | None = None) -> list[TestTiming]:
        items = sorted(self.tests.values(), key=lambda t: (-t.elapsed, t.package, t.test))
        return items[:limit] if limit and limit > 0 else items


def _merge_status(current: str, new: str) -> str:
    if not current:
        return new
    return new if STATUS_PRIORITY[new] > STATUS_PRIORITY[current] else current


def _parse_elapsed(event: dict[str, object], line_no: int) -> tuple[float, str | None]:
    raw = event.get("Elapsed")
    if raw is None:
        return 0.0, None
    if isinstance(raw, bool) or not isinstance(raw, (int, float)):
        return 0.0, f"line {line_no}: invalid Elapsed value {raw!r}"
    value = float(raw)
    if math.isnan(value) or math.isinf(value) or value < 0.0:
        return 0.0, f"line {line_no}: invalid Elapsed value {raw!r}"
    return 0.0 if value == 0.0 else value, None


def parse_events(lines: Iterable[str]) -> Report:
    report = Report()
    started_packages: dict[str, int] = {}
    running_tests: dict[tuple[str, str], int] = {}
    cached_packages: set[str] = set()
    # Go announces a cache hit only after replaying the individual test events.
    pending: dict[str, list[tuple[TestTiming, float]]] = {}
    seen_build_failures: set[str] = set()
    seen_failed_subtests: set[tuple[str, str]] = set()

    for line_no, raw_line in enumerate(lines, start=1):
        line = raw_line.strip()
        if not line:
            continue

        try:
            event = json.loads(line)
        except json.JSONDecodeError as exc:
            report.parse_errors.append(f"line {line_no}: invalid JSON ({exc.msg})")
            continue

        if not isinstance(event, dict) or not isinstance(event.get("Action"), str):
            report.parse_errors.append(f"line {line_no}: expected JSON object with string Action")
            continue

        action = event["Action"]
        raw_pkg = event.get("Package") or event.get("ImportPath") or ""
        raw_test = event.get("Test") or ""
        if not isinstance(raw_pkg, str) or not isinstance(raw_test, str):
            report.parse_errors.append(f"line {line_no}: Package/Test must be strings")
            continue

        pkg = raw_pkg or "<unknown>"
        test = raw_test

        if action == "start" and not test:
            started_packages[pkg] = started_packages.get(pkg, 0) + 1
            continue

        if action == "run" and test:
            key = (pkg, test)
            running_tests[key] = running_tests.get(key, 0) + 1
            continue

        if action == "output" and not test:
            output = event.get("Output")
            if isinstance(output, str) and output.rstrip() == f"ok  \t{pkg}\t(cached)":
                cached_packages.add(pkg)
            continue

        failed_build = event.get("FailedBuild")
        if isinstance(failed_build, str) and failed_build and failed_build not in seen_build_failures:
            seen_build_failures.add(failed_build)
            report.build_failures.append(failed_build)

        if action == "build-fail":
            if pkg not in seen_build_failures:
                seen_build_failures.add(pkg)
                report.build_failures.append(pkg)
            if started_packages.get(pkg, 0) > 0:
                started_packages[pkg] -= 1
            continue

        if action not in TERMINAL_ACTIONS:
            continue

        elapsed, err = _parse_elapsed(event, line_no)
        if err:
            report.parse_errors.append(err)
            continue

        if test:
            key = (pkg, test)
            if running_tests.get(key, 0) > 0:
                running_tests[key] -= 1
            # Subtest timings are already included in their parent top-level test.
            if "/" in test:
                if action == "fail" and key not in seen_failed_subtests:
                    seen_failed_subtests.add(key)
                    report.failed_subtests.append(key)
                continue

            entry = report.tests.get(key)
            if entry is None:
                entry = TestTiming(package=pkg, test=test)
                report.tests[key] = entry
            pending.setdefault(pkg, []).append((entry, elapsed))
            entry.runs += 1
            entry.status = _merge_status(entry.status, action)
        else:
            if started_packages.get(pkg, 0) > 0:
                started_packages[pkg] -= 1
            entry = report.packages.get(pkg)
            if entry is None:
                entry = PackageTiming(package=pkg)
                report.packages[pkg] = entry
            entry.elapsed += elapsed
            entry.runs += 1
            entry.status = _merge_status(entry.status, action)
            cached = pkg in cached_packages and action == "pass"
            cached_packages.discard(pkg)
            entry.cached |= cached
            for test_entry, duration in pending.pop(pkg, []):
                if not cached:
                    test_entry.elapsed += duration

    for unfinished in pending.values():
        for test_entry, duration in unfinished:
            test_entry.elapsed += duration

    report.incomplete_packages = sorted(p for p, count in started_packages.items() if count > 0)
    report.incomplete_tests = sorted(k for k, count in running_tests.items() if count > 0)
    return report


def _status_counts(entries: Iterable[PackageTiming | TestTiming]) -> tuple[int, int, int, int]:
    total = passed = failed = skipped = 0
    for entry in entries:
        total += 1
        if entry.status == "pass":
            passed += 1
        elif entry.status == "fail":
            failed += 1
        elif entry.status == "skip":
            skipped += 1
    return total, passed, failed, skipped


def format_report(report: Report, top: int = 20) -> str:
    limit = top if top > 0 else None
    pkg_total, pkg_pass, pkg_fail, pkg_skip = _status_counts(report.packages.values())
    test_total, test_pass, test_fail, test_skip = _status_counts(report.tests.values())
    pkg_elapsed = sum(p.elapsed for p in report.packages.values())
    test_elapsed = sum(t.elapsed for t in report.tests.values())

    lines: list[str] = [
        "Summary:",
        (
            f"  Packages: {pkg_total} total ({pkg_pass} pass, {pkg_fail} fail, {pkg_skip} skip), "
            f"sum elapsed {pkg_elapsed:.3f}s"
        ),
        (
            f"  Top-level tests: {test_total} total ({test_pass} pass, {test_fail} fail, "
            f"{test_skip} skip), sum elapsed {test_elapsed:.3f}s"
        ),
    ]

    ranked_pkgs = report.ranked_packages(limit)
    if ranked_pkgs:
        lines.append("")
        lines.append(f"Slowest packages (showing {len(ranked_pkgs)} of {pkg_total}):")
        for p in ranked_pkgs:
            suffix = ""
            if p.cached:
                suffix += " [cached]"
            if p.runs > 1:
                suffix += f" (x{p.runs})"
            lines.append(f"  {p.elapsed:7.3f}s  {p.status:<4}  {p.package}{suffix}")

    ranked_tests = report.ranked_tests(limit)
    if ranked_tests:
        lines.append("")
        lines.append(f"Slowest top-level tests (showing {len(ranked_tests)} of {test_total}):")
        pkg_width = max(len(t.package) for t in ranked_tests)
        for t in ranked_tests:
            suffix = f" (x{t.runs})" if t.runs > 1 else ""
            lines.append(f"  {t.elapsed:7.3f}s  {t.status:<4}  {t.package:<{pkg_width}}  {t.test}{suffix}")

    failure_lines: list[str] = []
    if not report.packages and not report.tests and not report.build_failures and not report.parse_errors:
        failure_lines.append("  no completed go test -json events found")
    for pkg in report.build_failures:
        failure_lines.append(f"  build fail: {pkg}")
    for p in sorted(
        (p for p in report.packages.values() if p.status == "fail"),
        key=lambda item: (-item.elapsed, item.package),
    ):
        failure_lines.append(f"  package fail: {p.package} ({p.elapsed:.3f}s)")
    for t in sorted(
        (t for t in report.tests.values() if t.status == "fail"),
        key=lambda item: (-item.elapsed, item.package, item.test),
    ):
        failure_lines.append(f"  test fail: {t.package} {t.test} ({t.elapsed:.3f}s)")
    for pkg, subtest in sorted(report.failed_subtests):
        failure_lines.append(f"  subtest fail: {pkg} {subtest}")
    for pkg in report.incomplete_packages:
        failure_lines.append(f"  incomplete package: {pkg}")
    for pkg, test in report.incomplete_tests:
        failure_lines.append(f"  incomplete test: {pkg} {test}")
    for err in report.parse_errors:
        failure_lines.append(f"  parse error: {err}")

    if failure_lines:
        lines.append("")
        lines.append("Failures:")
        lines.extend(failure_lines)

    return "\n".join(lines) + "\n"


def _build_arg_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Rank top-level Go test and package elapsed times from `go test -json`."
    )
    parser.add_argument(
        "input",
        nargs="?",
        default="-",
        help="Path to `go test -json` output file, or '-' for stdin (default).",
    )
    parser.add_argument(
        "--top",
        type=int,
        default=20,
        help="Maximum entries to display per table (0 shows all; default: 20).",
    )
    return parser


def main(
    argv: list[str] | None = None,
    stdin: TextIO | None = None,
    stdout: TextIO | None = None,
) -> int:
    args = _build_arg_parser().parse_args(argv)
    if args.top < 0:
        raise SystemExit("--top must be >= 0")

    out = stdout if stdout is not None else sys.stdout
    if args.input == "-":
        stream = stdin if stdin is not None else sys.stdin
        report = parse_events(stream)
    else:
        with open(args.input, encoding="utf-8") as fh:
            report = parse_events(fh)

    out.write(format_report(report, top=args.top))
    return 1 if report.has_failure else 0


if __name__ == "__main__":
    raise SystemExit(main())
