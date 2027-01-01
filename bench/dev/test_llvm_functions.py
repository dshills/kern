"""Run with python3 -m unittest discover -s bench/dev -p test_llvm_functions.py."""

import contextlib
import csv
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch

import llvm_functions as lf
import llvm_units


# Function 7 has frame slot zero. The duplicate row stands for the entry thunk.
ROOT = rb'''@file.3 = hidden constant [11 x i8] c"m\5Cain.kern\00"
@lines.3 = private constant [3 x i32] [i32 0, i32 7, i32 13]
@kern.name.7 = private constant [5 x i8] c"f\C3\A9r\00"
@kern.locations = private constant [2 x { i64, i64, ptr, ptr }] [{ i64, i64, ptr, ptr } { i64 7, i64 12, ptr @file.3, ptr @kern.name.7 }, { i64, i64, ptr, ptr } { i64 7, i64 12, ptr @file.3, ptr @kern.name.7 }]
define hidden i64 @f.7() {
define hidden i64 @f.8() {
'''
COPY = b"define available_externally hidden i64 @f.7() {\n"


def event(name, start, duration, detail="f.7", thread=1):
    return dict(ph="X", tid=thread, name=name, ts=start, dur=duration, args={"detail": detail})


class TestFunctions(unittest.TestCase):
    def test_phi_budget_only_reaches_program_objects(self):
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            wrapper = root / "clang"
            wrapper.write_text(llvm_units.WRAPPER)
            wrapper.chmod(0o700)
            probe = root / "print args"
            probe.write_text("#!/bin/sh\nprintf '%s\\n' \"$@\"\n")
            probe.chmod(0o700)
            unit = root / "program.ll1.o.ll"
            unit.write_bytes(ROOT)
            for budget in ("", "32"):
                trace = root / ("trace " + budget)
                trace.mkdir()
                env = dict(os.environ, UNIT_CLANG=str(probe), UNIT_DIR=str(trace),
                           UNIT_DETAIL="1", UNIT_PHI_BUDGET=budget)
                def flags(source):
                    return subprocess.check_output([wrapper, "-c", source], env=env, text=True).splitlines()

                self.assertEqual(flags("runtime.c"), ["-c", "runtime.c"])
                self.assertEqual(flags("program.ll1.o"), ["-c", "program.ll1.o"])
                extra = ["-mllvm", "-slp-phi-vectorization-budget=32"] if budget else []
                self.assertEqual(flags(unit), [f"-ftime-trace={trace / unit.name}.json",
                                               "-ftime-trace-granularity=0", *extra, "-c", str(unit)])

    def test_unit_counts_ignore_emitter_literals(self):
        with tempfile.TemporaryDirectory() as work:
            unit = Path(work) / "program.ll0.o.ll"
            unit.write_bytes(ROOT + COPY + b'@str.1 = private constant [14 x i8] c"define hidden "\n'
                             b'@str.2 = private constant [35 x i8] c"define available_externally hidden "\n')
            Path(str(unit) + ".json").write_text(
                '{"traceEvents":[{"name":"Total ExecuteCompiler","dur":200}]}')
            row = llvm_units.trace_row(unit)
            self.assertEqual(row[2:5], (2, 1, 200))
            self.assertEqual(len(row), 11)

    def test_private_body_and_generated_helpers(self):
        ir = ROOT.replace(b"define hidden i64 @f.7", b"define internal i64 @f.7")
        ir += b"define internal void @drop.7() {\n"
        ir += b"define hidden void @kern.trap.rel() {\n"
        with tempfile.TemporaryDirectory() as work:
            unit = Path(work) / "program.ll0.o.ll"
            unit.write_bytes(ir)
            events = [event("Total ExecuteCompiler", 0, 200),
                      event("OptFunction", 0, 70), event("OptFunction", 80, 10, "f.8"),
                      event("OptFunction", 100, 90, "drop.7")]
            Path(str(unit) + ".json").write_text(json.dumps({"traceEvents": events}))
            profile = lf.Functions()
            row = llvm_units.trace_row(unit, profile)
            self.assertEqual(row[2:5], (2, 0, 200))
            self.assertEqual(row[-4:], (80, 0, "f.7", 70))
            self.assertEqual([r["symbol"] for r in profile.rows()], ["f.7", "f.8"])

    def test_project_and_file_build_commands(self):
        with tempfile.TemporaryDirectory() as work:
            project = Path(work)
            for source in (project, project / "main.kern"):
                directory = project / ("project" if source == project else "file")
                args = SimpleNamespace(source=source, opt="release", expect="ok")
                def emit_units(command, **kwargs):
                    for i in range(2):
                        path = directory / f"program.ll{i}.o.ll"
                        path.write_bytes(ROOT)
                        Path(str(path) + ".json").write_text(json.dumps({
                            "traceEvents": [event("Total ExecuteCompiler", 0, 200)]}))

                with patch("subprocess.run", side_effect=emit_units) as build, \
                        patch("subprocess.check_output", return_value=b"ok") as run:
                    rows = llvm_units.profile(args, directory, {}, "kern", None)
                self.assertEqual([row[0] for row in rows], [0, 1])
                command = ["kern", "build", "--opt=release", "-o", directory / "product"]
                if source != project:
                    command.append(source)
                self.assertEqual(build.call_args.args[0], command)
                cwd = project if source == project else None
                self.assertEqual(build.call_args.kwargs["cwd"], cwd)
                run.assert_called_once_with([directory / "product"], cwd=cwd)

    def test_partitioned_trace(self):
        profile = lf.Functions()
        copy = profile.add_unit(3, COPY, [event("PassManager<Function>", 0, 20)])
        root = profile.add_unit(0, ROOT, [
            event("InstCombinePass", 7, 10),
            event("PassManager<Function>", 0, 30),
            event("PassManager<Function>", 5, 20),
            event("InlinerPass", 30, 8, "(f.7)"),
            event("InlinerPass", 38, 100, "(f.7, f.8)"),
            event("Total OptFunction", 0, 1000),
            event("OptFunction", 40, 10, "f.8"),
            event("RunPass", 52, 6, "X86 DAG->DAG Instruction Selection"),
            event("RunPass", 55, 3, "Greedy Register Allocator", thread=2),
            event("RunPass", 59, 8, "Greedy Register Allocator"),
            event("OptFunction", 50, 10),
            event("OptFunction", 70, 12),
            event("RunPass", 71, 10, "Greedy Register Allocator"),
        ])
        self.assertEqual(copy, (0, 20, "f.7", 20))
        self.assertEqual(root, (70, 0, "f.7", 60))
        a, b = list(profile.rows())
        self.assertEqual((a["function"], a["file"], a["line"]), ("fér", r"m\ain.kern", 2))
        self.assertEqual((a["unit"], a["imports"]), (0, 1))
        self.assertEqual((a["work_us"], a["owner_us"], a["import_us"]), (80, 60, 20))
        self.assertEqual((a["opt_us"], a["codegen_us"], a["instcombine_us"]), (58, 22, 10))
        self.assertEqual((a["isel_us"], a["regalloc_us"]), (6, 10))
        self.assertEqual((b["symbol"], b["function"], b["imports"]), ("f.8", "", 0))

    def test_overlap_and_threads(self):
        self.assertEqual(lf.duration([(2, 0, 5), (1, 3, 8), (1, 0, 6), (1, 2, 3)]), 13)

    def test_median_after_aggregation(self):
        samples = []
        for own, imported in [(5, 20), (40, 10), (30, 5)]:
            profile = lf.Functions()
            profile.add_unit(0, ROOT, [event("OptFunction", 0, own)])
            profile.add_unit(1, COPY, [event("InstCombinePass", 0, imported)])
            samples.append(list(profile.rows()))
        output = io.StringIO()
        writer = csv.writer(output)
        with contextlib.redirect_stderr(io.StringIO()):
            lf.report(writer, "selfhost", samples)
        output.seek(0)
        first, second = csv.DictReader(output, fieldnames=["driver", *lf.FIELDS])
        self.assertEqual((first["work_us"], first["owner_us"], first["import_us"]), ("35", "30", "10"))
        self.assertEqual(second["work_us"], "0")
        samples[0][0]["unit"] = 4
        with self.assertRaisesRegex(ValueError, "layout changed"):
            lf.report(writer, "selfhost", samples)

    def test_missing_details(self):
        profile = lf.Functions()
        profile.add_unit(0, ROOT, [event("Total OptFunction", 0, 100)])
        with self.assertRaisesRegex(ValueError, "no per-function trace"):
            list(profile.rows())
        with self.assertRaisesRegex(ValueError, "locations"):
            lf.locations(COPY)
