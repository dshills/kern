"""Unit tests for bench/dev/realworld.py and bench/dev/realworld_gen.py.

Verifies Python 3.9 syntax compatibility, generator determinism, krg edit
newline-shift invariants, CSV flattening, and multi-report summary reuse.
"""

import ast
import json
from pathlib import Path
import sys
import tempfile
import unittest

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

import realworld  # noqa: E402
import realworld_gen  # noqa: E402
import structural_edits  # noqa: E402

ROOT = SCRIPT_DIR.parents[1]


class TestWorkerEmission(unittest.TestCase):
    def test_structural_suite_selection(self):
        flags = structural_edits.selection_flags
        self.assertEqual(flags("selfhost", "full"), [])
        self.assertEqual(flags("selfhost", "affected"), ["--affected", "--explain"])
        self.assertEqual(flags("krg", "focused"), flags("krg", "affected"))
        self.assertIn("--run=^front.test_bad_lexeme$", flags("selfhost", "focused"))

    def test_executable_reuse_does_not_mask_selection(self):
        before = dict(result=dict(objects=dict(hits=31, units=32), omitted=1))
        after = dict(result=dict(binary_reused=True, omitted=1))
        compare = structural_edits.comparable
        self.assertEqual(compare(before), compare(after))
        self.assertTrue(after["result"]["binary_reused"])
        after["result"]["omitted"] = 2
        self.assertNotEqual(compare(before), compare(after))
        summary = structural_edits.cache_summary
        self.assertEqual(summary(["binary", "binary"]), "binary 2/2")
        self.assertEqual(summary([(31, 32), "binary"]), "31/32 binary 1/2")
        self.assertEqual(summary([None]), "n/a")

    def test_structural_edit_workers(self):
        check = structural_edits.verify_workers
        reply = dict(diagnostics=[], result={})
        with self.assertRaises(RuntimeError):
            check(reply, True, True)
        check(dict(diagnostics=["error"], result={}), True, True)
        check(dict(diagnostics=[], result=dict(binary_reused=True)), True, True)
        objects = dict(units=32, hits=30, worker_units=0, fast_link=True)
        reply["result"]["objects"] = objects
        with self.assertRaisesRegex(RuntimeError, "LLVM worker"):
            check(reply, True, True)
        objects.update(worker_units=2, fast_link=False)
        with self.assertRaisesRegex(RuntimeError, "link worker"):
            check(reply, True, True)
        check(reply, True, False)
        objects.update(fast_link=True)
        check(reply, True, True)

    def test_changed_program_units_only(self):
        realworld.require_worker_emission(
            dict(units=32, hits=31, worker_units=1, support_units=2, support_hits=0), "repair"
        )

    def test_rejects_missing_partial_and_vacuous_emission(self):
        for objects in ({}, dict(units=32, hits=31), dict(units=32, hits=31, worker_units=0),
                        dict(units=32, hits=30, worker_units=1), dict(units=32, hits=32, worker_units=0)):
            with self.subTest(objects=objects), self.assertRaisesRegex(RuntimeError, "krg failure"):
                realworld.require_worker_emission(objects, "failure")


class TestPython39Compatibility(unittest.TestCase):
    def test_no_post_39_syntax_or_stdlib(self):
        for filename in ("realworld.py", "realworld_gen.py", "test_realworld.py"):
            path = SCRIPT_DIR / filename
            source = path.read_text(encoding="utf-8")
            tree = ast.parse(source, filename=str(path))
            for node in ast.walk(tree):
                self.assertNotEqual(type(node).__name__, "Match", "match/case requires Python 3.10+")
                if isinstance(node, ast.Import):
                    for alias in node.names:
                        self.assertNotEqual(alias.name, "tomllib")
                if isinstance(node, ast.ImportFrom):
                    self.assertNotEqual(node.module, "tomllib")
                    for alias in node.names:
                        self.assertNotEqual(alias.name, "pairwise")
                        self.assertNotEqual(alias.name, "UTC")
                if isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and node.func.id == "zip":
                    for kw in node.keywords:
                        self.assertNotEqual(kw.arg, "strict", "zip(strict=...) requires Python 3.10+")


class TestGenerator(unittest.TestCase):
    def test_scale_1_determinism_and_loc(self):
        spec = realworld_gen.spec_for_scale(1)
        self.assertEqual(spec, {"n_rec": 16, "n_vm": 40, "n_ev": 24, "n_dag": 120})
        go_a = realworld_gen.gen_go(spec)
        go_b = realworld_gen.gen_go(spec)
        kern_a = realworld_gen.gen_kern(spec)
        kern_b = realworld_gen.gen_kern(spec)
        self.assertEqual(go_a, go_b)
        self.assertEqual(kern_a, kern_b)
        self.assertEqual(go_a.count("\n"), 12792)
        self.assertEqual(kern_a.count("\n"), 20304)
        self.assertIn("package main", go_a)
        self.assertIn("module main", kern_a)

    def test_scale_2_dimensions(self):
        spec = realworld_gen.spec_for_scale(2)
        self.assertEqual(spec, {"n_rec": 20, "n_vm": 80, "n_ev": 48, "n_dag": 240})


class TestKrgEditTransforms(unittest.TestCase):
    def test_newline_shifts_strictly_change_every_step(self):
        literal = (ROOT / "tools" / "krg" / "literal.kern").read_text(encoding="utf-8")
        prev_lines = literal.count("\n")
        for r in range(1, 10):
            broken = realworld.make_krg_fail_edit(literal, r)
            fail_lines = broken.count("\n")
            self.assertNotEqual(fail_lines, prev_lines, "fail round %d did not shift lines" % r)
            self.assertIn("return b\n", broken)
            prev_lines = fail_lines

            repaired = realworld.make_krg_repair_edit(literal, r)
            rep_lines = repaired.count("\n")
            self.assertNotEqual(rep_lines, prev_lines, "repair round %d did not shift lines" % r)
            self.assertIn("return b | 32u8", repaired)
            prev_lines = rep_lines


class TestReportReuse(unittest.TestCase):
    def test_jit_results_are_distinct_from_legacy_native_reports(self):
        edit = {"initial": {"elapsed_ns": 100}, "samples": [{"phase": "fail"}],
                "summary": {"initial_ms": 1.0}}
        report = {"workloads": {"krg-edit-test": edit}}
        for engine, label, mode in (("native", "krg dev initial", "dev-affected"),
                                    ("jit", "krg dev jit initial", "dev-affected-jit")):
            if engine == "jit":
                edit["engine"] = engine
            self.assertEqual([row[1] for row in realworld.flatten_csv_rows(report)], [mode, mode])
            self.assertEqual(realworld.extract_metric_map(report)[0][0], label)


    def test_flatten_csv_and_multi_report_summary(self):
        sample_report = {
            "schema_version": 1,
            "label": "host-a",
            "host": {"system": "Linux", "release": "6.8", "machine": "x86_64", "cpu": "TestCPU", "cpu_count": 8},
            "toolchains": {
                "kern": {"path": "/abs/kern-self", "version": "kern devel"},
                "clang": {"path": "/usr/bin/clang", "version": "clang 18"},
                "go": {"path": "/usr/local/go/bin/go", "version": "go1.23"},
            },
            "config": {"workloads": ["selfhost", "go-kern"], "rounds": 1, "warmups": 1, "scale": 1},
            "workloads": {
                "selfhost": {
                    "samples": [
                        {"mode": "check", "round": 1, "elapsed_ns": 80_000_000, "verified": True},
                        {"mode": "debug", "round": 1, "elapsed_ns": 500_000_000, "verify_ns": 10_000_000, "bin_bytes": 5_000_000, "bin_sha256": "abc", "runtime_cache_entries": 1, "verified": True},
                        {"mode": "release", "round": 1, "elapsed_ns": 1_400_000_000, "verify_ns": 9_000_000, "bin_bytes": 2_500_000, "bin_sha256": "def", "runtime_cache_entries": 0, "verified": True},
                    ],
                    "summary": {
                        "check": {"count": 1, "min_ms": 80.0, "median_ms": 80.0, "max_ms": 80.0},
                        "debug": {"count": 1, "min_ms": 500.0, "median_ms": 500.0, "max_ms": 500.0},
                        "release": {"count": 1, "min_ms": 1400.0, "median_ms": 1400.0, "max_ms": 1400.0},
                    },
                },
                "go-kern": {
                    "samples": [
                        {"mode": "release", "lang": "go", "round": 1, "compile_ns": 900_000_000, "exec_ns": 100_000_000, "bin_bytes": 4_000_000, "checksum": realworld_gen.SCALE_1_CHECKSUM, "runtime_cache_entries": None, "verified": True},
                        {"mode": "release", "lang": "kern", "round": 1, "compile_ns": 1_100_000_000, "exec_ns": 70_000_000, "bin_bytes": 600_000, "checksum": realworld_gen.SCALE_1_CHECKSUM, "runtime_cache_entries": 0, "verified": True},
                    ],
                    "summary": {
                        "debug": {"go": {}, "kern": {}},
                        "release": {
                            "go": {"count": 1, "min_ms": 900.0, "median_ms": 900.0, "max_ms": 900.0, "exec_median_ms": 100.0},
                            "kern": {"count": 1, "min_ms": 1100.0, "median_ms": 1100.0, "max_ms": 1100.0, "exec_median_ms": 70.0},
                            "kern_over_go": 1.222,
                        },
                    },
                },
            },
        }
        rows = realworld.flatten_csv_rows(sample_report)
        self.assertEqual(len(rows), 5)
        for row in rows:
            self.assertEqual(len(row), len(realworld.CSV_COLUMNS))

        second = json.loads(json.dumps(sample_report))
        second["label"] = "host-b"
        md = realworld.render_markdown_summary([sample_report, second])
        self.assertIn("| Metric | host-a | host-b |", md)
        self.assertIn("selfhost release", md)
        self.assertIn("go-kern release kern", md)

        with tempfile.TemporaryDirectory() as tmp:
            p1 = Path(tmp) / "a.json"
            p2 = Path(tmp) / "b.json"
            p1.write_text(json.dumps(sample_report), encoding="utf-8")
            p2.write_text(json.dumps(second), encoding="utf-8")
            out_md = Path(tmp) / "cmp.md"
            rc = realworld.main(["--summary", str(p1), str(p2), "--markdown", str(out_md)])
            self.assertEqual(rc, 0)
            self.assertIn("host-a", out_md.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
