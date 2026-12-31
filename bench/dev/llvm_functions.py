"""Attribute Clang trace intervals to Kern functions in one split build."""

from bisect import bisect_right
from collections import Counter, defaultdict
import os
import re
import statistics
import sys


# Only charge singleton inliner groups. A mutually recursive group has no
# unique owner. Module passes and generated LLVM helpers stay in unit totals.
PASSES = {
    "PassManager<Function>": "manager_us",
    "InlinerPass": "inliner_us",
    "InstCombinePass": "instcombine_us",
    "SLPVectorizerPass": "slp_us",
    "LoopVectorizePass": "loop_vectorize_us",
    "OptFunction": "codegen_us",
}
IDENTITY = ["symbol", "function", "file", "line", "unit", "imports"]
METRICS = ["work_us", "owner_us", "import_us", "opt_us", "codegen_us", "inliner_us",
           "instcombine_us", "slp_us", "loop_vectorize_us", "isel_us", "regalloc_us"]
FIELDS = IDENTITY + METRICS
UNIT_FIELDS = ["owner_work_us", "import_work_us", "largest_symbol", "largest_us"]


def locations(ir):
    """Resolve @f.N via @kern.name.N, not its dense runtime frame index."""
    names, files, lines = {}, {}, {}
    for kind, key, value in re.findall(
            rb'^@(file|kern\.name)\.(\d+) = [^\n]*? c"([^"]*)\\00"$', ir, re.M):
        raw = re.sub(rb"\\([0-9a-fA-F]{2})", lambda m: bytes([int(m[1], 16)]), value)
        text = raw.decode("utf-8")
        if kind == b"file":
            files[key] = os.path.relpath(text) if os.path.isabs(text) else text
        else:
            names[key] = text
    for key, table in re.findall(rb"^@lines\.(\d+) = (.*)$", ir, re.M):
        lines[key] = [int(x) for x in re.findall(rb"i32 (\d+)", table)]
    result = {}
    for start, file, key in re.findall(
            rb"\{ i64 (\d+), i64 \d+, ptr @file\.(\d+), ptr @kern\.name\.(\d+) \}", ir):
        result["f." + key.decode()] = (names[key], files[file], bisect_right(lines[file], int(start)))
    if not result:
        raise ValueError("missing Kern function locations in unit zero")
    return result


def duration(spans):
    """Union nested and overlapping intervals separately on each thread."""
    total = 0
    thread, end = None, 0
    for tid, start, stop in sorted(spans):
        if tid != thread:
            thread, end = tid, start
        total += max(0, stop - max(start, end))
        end = max(end, stop)
    return total


def timings(events):
    spans = defaultdict(lambda: defaultdict(list))
    codegen = defaultdict(list)
    machine = []
    for event in events:
        name = event["name"]
        if name == "RunPass" and event["ph"] == "X":
            detail = event.get("args", {}).get("detail", "")
            if detail.endswith("Instruction Selection"):
                machine.append((event, "isel_us"))
            elif detail == "Greedy Register Allocator":
                machine.append((event, "regalloc_us"))
            continue
        if name not in PASSES or event["ph"] != "X":
            continue
        symbol = event.get("args", {}).get("detail", "")
        if name == "InlinerPass" and symbol.startswith("(") and symbol.endswith(")"):
            symbol = symbol[1:-1]
        if not re.fullmatch(r"f\.\d+", symbol):
            continue
        start = event["ts"]
        stop = start + event["dur"]
        spans[symbol][PASSES[name]].append((event["tid"], start, stop))
        if name == "OptFunction":
            codegen[event["tid"]].append((start, stop, symbol))
    # RunPass names the machine pass, not the function. Match by containment
    # on the same thread. Trace events need not be sorted by start time.
    for frames in codegen.values():
        frames.sort()
    for event, key in machine:
        tid, start = event["tid"], event["ts"]
        frames = codegen[tid]
        i = bisect_right(frames, (start, float("inf"))) - 1
        stop = start + event["dur"]
        if i >= 0 and stop <= frames[i][1]:
            spans[frames[i][2]][key].append((tid, start, stop))
    for symbol, groups in spans.items():
        costs = Counter({key: duration(group) for key, group in groups.items()})
        # Function managers can nest, and their passes are breakdowns, not
        # additional work. OptFunction wraps machine code generation.
        opt = [s for key in PASSES.values() if key != "codegen_us" for s in groups[key]]
        costs["opt_us"] = duration(opt)
        costs["work_us"] = duration(opt + groups["codegen_us"])
        yield symbol, costs


# Split builds may give unit-local Kern functions internal linkage. Generated
# LLVM glue also uses internal linkage, so require a numbered Kern symbol.
DEFINITION = re.compile(
    rb"^define (?:(available_externally )?hidden|internal) [^\n@]*@(f\.\d+)\(", re.M)


class Functions:
    def __init__(self):
        self.locations = {}
        self.owners = {}
        self.costs = defaultdict(Counter)

    def add_unit(self, unit, ir, events):
        if unit == 0:
            self.locations = locations(ir)
        definitions = {}
        for imported, key in DEFINITION.findall(ir):
            symbol = key.decode()
            definitions[symbol] = bool(imported)
            if imported:
                self.costs[symbol]["imports"] += 1
            else:
                if symbol in self.owners:
                    raise ValueError(f"multiple definitions of {symbol}")
                self.owners[symbol] = unit
        totals = Counter()
        largest, largest_us = "", 0
        for symbol, costs in timings(events):
            if symbol not in definitions:
                continue
            role = "import_us" if definitions[symbol] else "owner_us"
            totals[role] += costs["work_us"]
            if costs["work_us"] > largest_us:
                largest, largest_us = symbol, costs["work_us"]
            self.costs[symbol][role] += costs["work_us"]
            self.costs[symbol].update(costs)
        return totals["owner_us"], totals["import_us"], largest, largest_us

    def rows(self):
        if not self.owners or not any(c["work_us"] for c in self.costs.values()):
            raise ValueError("no per-function trace data, check Clang time trace support")
        if self.costs.keys() - self.owners.keys():
            raise ValueError("imported function missing its defining unit")
        for symbol in sorted(self.owners, key=lambda s: int(s[2:])):
            # Compiler-generated bodies can have no source declaration.
            name, path, line = self.locations.get(symbol, ("", "", ""))
            yield dict(self.costs[symbol], symbol=symbol, function=name, file=path,
                       line=line, unit=self.owners[symbol], imports=self.costs[symbol]["imports"])


def report(writer, driver, samples):
    """Rank by median total work, including every imported copy each round."""
    by_symbol = defaultdict(list)
    for sample in samples:
        for row in sample:
            by_symbol[row["symbol"]].append(row)
    ranked = []
    for symbol, rows in by_symbol.items():
        if len(rows) != len(samples):
            raise ValueError(f"function set changed between builds at {symbol}")
        row = {key: rows[0][key] for key in IDENTITY}
        if any(any(r[k] != v for k, v in row.items()) for r in rows[1:]):
            raise ValueError(f"function layout changed between builds at {symbol}")
        for key in METRICS:
            row[key] = statistics.median(r.get(key, 0) for r in rows)
        ranked.append(row)
    print(driver, "median function work in ms (including imports)", file=sys.stderr)
    for i, row in enumerate(sorted(ranked, key=lambda r: -r["work_us"])):
        writer.writerow([driver, *(row[key] for key in FIELDS)])
        if i < 10:
            where = f'{row["file"]}:{row["line"]}' if row["file"] else ""
            print(f'{row["work_us"]/1000:7.2f}  {row["function"] or row["symbol"]}  '
                  f'{where}  unit {row["unit"]}', file=sys.stderr)
