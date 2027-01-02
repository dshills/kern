#!/usr/bin/env python3
"""Unit tests for scripts/test-timings.py using synthetic `go test -json` data."""

from __future__ import annotations

import importlib.util
import io
import json
from pathlib import Path
import subprocess
import sys
import unittest

SCRIPT_PATH = Path(__file__).resolve().parent / "test-timings.py"


def _load_module():
    spec = importlib.util.spec_from_file_location("test_timings", SCRIPT_PATH)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


mod = _load_module()


def _jsonl(*events: dict[str, object]) -> list[str]:
    return [json.dumps(event) + "\n" for event in events]


class TestTimings(unittest.TestCase):
    def test_ranking_and_no_subtest_double_counting(self) -> None:
        lines = _jsonl(
            {"Action": "start", "Package": "example.com/p1"},
            {"Action": "run", "Package": "example.com/p1", "Test": "TestParent"},
            {"Action": "run", "Package": "example.com/p1", "Test": "TestParent/subA"},
            {"Action": "pass", "Package": "example.com/p1", "Test": "TestParent/subA", "Elapsed": 0.40},
            {"Action": "run", "Package": "example.com/p1", "Test": "TestParent/subB"},
            {"Action": "run", "Package": "example.com/p1", "Test": "TestParent/subB/deep"},
            {"Action": "pass", "Package": "example.com/p1", "Test": "TestParent/subB/deep", "Elapsed": 0.50},
            {"Action": "pass", "Package": "example.com/p1", "Test": "TestParent/subB", "Elapsed": 0.55},
            {"Action": "pass", "Package": "example.com/p1", "Test": "TestParent", "Elapsed": 1.00},
            {"Action": "run", "Package": "example.com/p1", "Test": "TestFast"},
            {"Action": "pass", "Package": "example.com/p1", "Test": "TestFast", "Elapsed": 0.15},
            {"Action": "pass", "Package": "example.com/p1", "Elapsed": 1.25},
            {"Action": "start", "Package": "example.com/p2"},
            {"Action": "run", "Package": "example.com/p2", "Test": "TestMedium"},
            {"Action": "pass", "Package": "example.com/p2", "Test": "TestMedium", "Elapsed": 0.60},
            {"Action": "pass", "Package": "example.com/p2", "Elapsed": 0.70},
        )

        report = mod.parse_events(lines)
        self.assertFalse(report.has_failure)

        # Subtests must not appear in top-level tests or inflate elapsed sum.
        self.assertEqual(len(report.tests), 3)
        self.assertEqual(
            [(t.test, round(t.elapsed, 3)) for t in report.ranked_tests()],
            [("TestParent", 1.0), ("TestMedium", 0.6), ("TestFast", 0.15)],
        )
        self.assertEqual(
            [(p.package, round(p.elapsed, 3)) for p in report.ranked_packages()],
            [("example.com/p1", 1.25), ("example.com/p2", 0.7)],
        )

        rendered = mod.format_report(report, top=2)
        self.assertIn("Packages: 2 total (2 pass, 0 fail, 0 skip), sum elapsed 1.950s", rendered)
        self.assertIn("Top-level tests: 3 total (3 pass, 0 fail, 0 skip), sum elapsed 1.750s", rendered)
        self.assertIn("Slowest top-level tests (showing 2 of 3):", rendered)
        self.assertNotIn("TestParent/subA", rendered)
        self.assertNotIn("TestFast", rendered)

    def test_cached_replay_does_not_inflate_timings(self):
        report = mod.parse_events(_jsonl(
            {"Action": "pass", "Package": "p", "Test": "TestA", "Elapsed": 35},
            {"Action": "output", "Package": "p", "Output": "ok  \tp\t(cached)\n"},
            {"Action": "pass", "Package": "p", "Elapsed": 0.005},
            {"Action": "pass", "Package": "p", "Test": "TestA", "Elapsed": 2},
            {"Action": "output", "Package": "p", "Output": "some data (cached)\n"},
            {"Action": "pass", "Package": "p", "Elapsed": 2.1},
        ))
        self.assertTrue(report.packages["p"].cached)
        self.assertEqual(report.tests["p", "TestA"].elapsed, 2)
        self.assertEqual(report.tests["p", "TestA"].runs, 2)

    def test_failed_build_is_reported_once(self):
        report = mod.parse_events(_jsonl(
            {"Action": "build-fail", "ImportPath": "dep"},
            {"Action": "fail", "Package": "p", "FailedBuild": "dep"},
            {"Action": "fail", "Package": "q", "FailedBuild": "missing"},
        ))
        self.assertEqual(report.build_failures, ["dep", "missing"])
        self.assertTrue(report.has_failure)

    def test_skipped_and_cached_exit_zero(self) -> None:
        lines = _jsonl(
            {"Action": "start", "Package": "example.com/empty"},
            {"Action": "output", "Package": "example.com/empty", "Output": "?   \texample.com/empty\t[no test files]\n"},
            {"Action": "skip", "Package": "example.com/empty", "Elapsed": 0},
            {"Action": "start", "Package": "example.com/cached"},
            {"Action": "output", "Package": "example.com/cached", "Output": "ok  \texample.com/cached\t(cached)\n"},
            {"Action": "pass", "Package": "example.com/cached"},
            {"Action": "start", "Package": "example.com/mixed"},
            {"Action": "run", "Package": "example.com/mixed", "Test": "TestSkipped"},
            {"Action": "skip", "Package": "example.com/mixed", "Test": "TestSkipped", "Elapsed": 0.02},
            {"Action": "pass", "Package": "example.com/mixed", "Elapsed": 0.05},
        )

        stdout = io.StringIO()
        code = mod.main([], stdin=io.StringIO("".join(lines)), stdout=stdout)
        self.assertEqual(code, 0)
        out = stdout.getvalue()
        self.assertIn("Packages: 3 total (2 pass, 0 fail, 1 skip)", out)
        self.assertIn("Top-level tests: 1 total (0 pass, 0 fail, 1 skip)", out)
        self.assertIn("example.com/cached [cached]", out)
        self.assertNotIn("Failures:", out)

    def test_fast_failure_reported_and_exits_nonzero(self) -> None:
        lines = _jsonl(
            {"Action": "start", "Package": "example.com/p"},
            {"Action": "run", "Package": "example.com/p", "Test": "TestSlowPass"},
            {"Action": "pass", "Package": "example.com/p", "Test": "TestSlowPass", "Elapsed": 2.0},
            {"Action": "run", "Package": "example.com/p", "Test": "TestFastFail"},
            {"Action": "fail", "Package": "example.com/p", "Test": "TestFastFail", "Elapsed": 0.01},
            {"Action": "fail", "Package": "example.com/p", "Elapsed": 2.05},
        )

        stdout = io.StringIO()
        code = mod.main(["--top", "1"], stdin=io.StringIO("".join(lines)), stdout=stdout)
        self.assertEqual(code, 1)
        out = stdout.getvalue()
        self.assertIn("TestSlowPass", out)
        self.assertIn("Failures:", out)
        self.assertIn("package fail: example.com/p (2.050s)", out)
        self.assertIn("test fail: example.com/p TestFastFail (0.010s)", out)

    def test_subtest_only_failure_prevents_false_success(self) -> None:
        lines = _jsonl(
            {"Action": "pass", "Package": "example.com/p", "Test": "TestOk", "Elapsed": 0.1},
            {"Action": "fail", "Package": "example.com/p", "Test": "TestParent/badSub", "Elapsed": 0.05},
        )
        report = mod.parse_events(lines)
        self.assertTrue(report.has_failure)
        self.assertEqual(report.failed_subtests, [("example.com/p", "TestParent/badSub")])
        self.assertEqual(len(report.tests), 1)

    def test_build_fail_not_double_counted_and_fails(self) -> None:
        lines = _jsonl(
            {"Action": "build-output", "ImportPath": "example.com/broken", "Output": "syntax error\n"},
            {"Action": "build-fail", "ImportPath": "example.com/broken"},
            {"Action": "fail", "Package": "example.com/broken", "Elapsed": 0, "FailedBuild": "example.com/broken"},
        )
        report = mod.parse_events(lines)
        self.assertTrue(report.has_failure)
        self.assertEqual(len(report.packages), 1)
        self.assertEqual(report.build_failures, ["example.com/broken"])
        rendered = mod.format_report(report)
        self.assertIn("Packages: 1 total (0 pass, 1 fail, 0 skip)", rendered)
        self.assertIn("build fail: example.com/broken", rendered)

    def test_incomplete_truncated_stream_fails(self) -> None:
        lines = _jsonl(
            {"Action": "start", "Package": "example.com/hung"},
            {"Action": "run", "Package": "example.com/hung", "Test": "TestTimeout"},
        )
        report = mod.parse_events(lines)
        self.assertTrue(report.has_failure)
        self.assertEqual(report.incomplete_packages, ["example.com/hung"])
        self.assertEqual(report.incomplete_tests, [("example.com/hung", "TestTimeout")])

    def test_empty_and_malformed_inputs_prevent_false_success(self) -> None:
        self.assertTrue(mod.parse_events([]).has_failure)
        self.assertTrue(mod.parse_events(["   \n", "\n"]).has_failure)

        malformed = [
            '{"Action":"pass","Package":"example.com/p","Elapsed":0.1}\n',
            "# example.com/other: compile error leaked on stdout\n",
        ]
        report = mod.parse_events(malformed)
        self.assertTrue(report.has_failure)
        self.assertEqual(len(report.parse_errors), 1)

    def test_repeated_runs_aggregate_and_preserve_failure(self) -> None:
        lines = _jsonl(
            {"Action": "start", "Package": "example.com/p"},
            {"Action": "run", "Package": "example.com/p", "Test": "TestFlaky"},
            {"Action": "fail", "Package": "example.com/p", "Test": "TestFlaky", "Elapsed": 0.2},
            {"Action": "run", "Package": "example.com/p", "Test": "TestFlaky"},
            {"Action": "pass", "Package": "example.com/p", "Test": "TestFlaky", "Elapsed": 0.3},
            {"Action": "fail", "Package": "example.com/p", "Elapsed": 0.6},
        )
        report = mod.parse_events(lines)
        self.assertTrue(report.has_failure)
        entry = report.tests[("example.com/p", "TestFlaky")]
        self.assertEqual(entry.status, "fail")
        self.assertEqual(entry.runs, 2)
        self.assertAlmostEqual(entry.elapsed, 0.5)

    def test_cli_stdin_exit_codes(self) -> None:
        passing = "".join(
            _jsonl(
                {"Action": "start", "Package": "example.com/p"},
                {"Action": "run", "Package": "example.com/p", "Test": "TestA"},
                {"Action": "pass", "Package": "example.com/p", "Test": "TestA", "Elapsed": 0.12},
                {"Action": "pass", "Package": "example.com/p", "Elapsed": 0.20},
            )
        )
        ok_proc = subprocess.run(
            [sys.executable, str(SCRIPT_PATH)],
            input=passing,
            text=True,
            capture_output=True,
            check=False,
        )
        self.assertEqual(ok_proc.returncode, 0, ok_proc.stderr)
        self.assertIn("TestA", ok_proc.stdout)

        empty_proc = subprocess.run(
            [sys.executable, str(SCRIPT_PATH)],
            input="",
            text=True,
            capture_output=True,
            check=False,
        )
        self.assertEqual(empty_proc.returncode, 1)
        self.assertIn("no completed go test -json events found", empty_proc.stdout)


if __name__ == "__main__":
    unittest.main()
