package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// aliasingExperiment builds the kern vector program from its emitted LLVM
// text twice, once as emitted and once with `noalias` and `readonly`
// stripped, and reports both throughputs.
func aliasingExperiment(root, buildDir, kernBin string, runs int, rows []*row) string {
	var b strings.Builder
	b.WriteString("## [unproven] aliasing experiment (vector)\n\n")
	src := filepath.Join(root, "bench", "kern", "vector", "vector.kern")
	if kernBin == "" || !exists(src) {
		b.WriteString("Skipped: bench/kern/vector/vector.kern or the kern driver is unavailable.\n\n")
		return b.String()
	}
	dir := filepath.Join(buildDir, "vector")
	ll := filepath.Join(dir, "kern-release.ll")
	if msg, err := runCmd(root, kernBin, "build", "--opt=release", "--emit-llvm="+ll, "-o", filepath.Join(dir, "kern-emit"), src); err != nil {
		fmt.Fprintf(&b, "Skipped: kern build --emit-llvm failed: %v: %s\n\n", err, firstLine(msg))
		return b.String()
	}
	text, err := os.ReadFile(ll)
	if err != nil {
		fmt.Fprintf(&b, "Skipped: %v\n\n", err)
		return b.String()
	}
	attrRE := regexp.MustCompile(`\b(noalias|readonly)\b`)
	removed := len(attrRE.FindAll(text, -1))
	stripped := filepath.Join(dir, "kern-release-noattr.ll")
	if err := os.WriteFile(stripped, attrRE.ReplaceAll(text, nil), 0o644); err != nil {
		fmt.Fprintf(&b, "Skipped: %v\n\n", err)
		return b.String()
	}
	rt := filepath.Join(root, "runtime", "hosted", "src", "kern_rt.c")
	variants := []struct{ name, ll, bin string }{
		{"with attributes (as emitted)", ll, filepath.Join(dir, "kern-attr")},
		{"attributes stripped", stripped, filepath.Join(dir, "kern-noattr")},
	}
	fmt.Fprintf(&b, "Both binaries are produced by `clang -O2` from the LLVM text that `kern build --opt=release --emit-llvm` wrote, linked with runtime/hosted/src/kern_rt.c; the second has every `noalias` and `readonly` token removed (%d tokens).\n\n", removed)
	b.WriteString("| variant | throughput (Mops/s) | p50 ns | p99 ns |\n|---|---|---|---|\n")
	for _, v := range variants {
		if msg, err := runCmd(root, "clang", "-O2", "-Wno-override-module", "-ffp-model=strict", "-DKERN_RELEASE", "-o", v.bin, v.ll, rt, "-lpthread"); err != nil {
			fmt.Fprintf(&b, "| %s | build failed: %s | | |\n", v.name, firstLine(msg))
			continue
		}
		var rs []runResult
		for i := 0; i < runs; i++ {
			res, err := runOnce(root, v.bin, nil)
			if err != nil {
				fmt.Fprintf(&b, "| %s | run failed: %v | | |\n", v.name, err)
				rs = nil
				break
			}
			rs = append(rs, res)
		}
		if len(rs) == 0 {
			continue
		}
		tp, tpCI := meanCI(mapRuns(rs, func(r runResult) float64 { return float64(r.ops) / float64(r.ns) * 1e3 }))
		p50, p50CI := meanCI(mapRuns(rs, func(r runResult) float64 { return float64(r.p50) }))
		p99, p99CI := meanCI(mapRuns(rs, func(r runResult) float64 { return float64(r.p99) }))
		fmt.Fprintf(&b, "| %s | %.1f ± %.1f | %.0f ± %.0f | %.0f ± %.0f |\n", v.name, tp, tpCI, p50, p50CI, p99, p99CI)
	}
	for _, r := range rows {
		if r.workload == "vector" && r.lang == "rust" && r.cfg == "release" && len(r.runs) > 0 {
			tp, ci := meanCI(mapRuns(r.runs, func(x runResult) float64 { return float64(x.ops) / float64(x.ns) * 1e3 }))
			fmt.Fprintf(&b, "| Rust `&mut`/`&` version (context) | %.1f ± %.1f | | |\n", tp, ci)
		}
	}
	b.WriteString("\nThe result is marked [unproven]: it measures whether LLVM uses the aliasing attributes on this workload and nothing more.\n\n")
	return b.String()
}

// peerComparisons uses the unrounded times from the same rounds. Keep the
// C/Rust targets independent of which optional toolchains were installed.
func peerComparisons(rows []*row, rounds int) string {
	var kern *row
	for _, r := range rows {
		if r.lang == "kern" && r.cfg == "release" && r.isMain() {
			kern = r
			break
		}
	}
	if kern == nil || len(kern.runs) == 0 {
		return ""
	}
	first := kern.runs[0]
	valid := func(r *row) bool {
		for _, x := range r.runs {
			if x.ops == 0 || x.ops != first.ops || x.checksum != first.checksum || x.ns == 0 {
				return false
			}
		}
		return true
	}
	var b strings.Builder
	for _, ref := range rows {
		if (ref.lang != "blood" && ref.lang != "rattle") || ref.cfg != "release" || !ref.isMain() || len(ref.runs) == 0 {
			continue
		}
		// A fast but incomplete or different computation isn't comparable.
		if !valid(kern) || !valid(ref) {
			fmt.Fprintf(&b, "Throughput kern/%s unavailable (invalid time, operation count or checksum mismatch).\n\n", ref.lang)
			continue
		}
		ratios := pairedRatios(kern, ref, throughput)
		mean, lo, hi, ok := geoMeanCI(ratios)
		if !ok || len(ratios) != rounds {
			fmt.Fprintf(&b, "Throughput kern/%s unavailable (%d of %d paired rounds).\n\n", ref.lang, len(ratios), rounds)
			continue
		}
		fmt.Fprintf(&b, "Throughput kern/%s %.3f× (95%% CI %.3f–%.3f, %d paired rounds).\n\n", ref.lang, mean, lo, hi, len(ratios))
	}
	return b.String()
}

// writeReport renders the Markdown report.
func writeReport(root string, tc toolchain, workloads []string, rows []*row, runs int, experiment, loads string) string {
	var b strings.Builder
	b.WriteString("# Benchmark report\n\n")
	b.WriteString("Generated by `go run ./bench/harness` (bench/PROTOCOL.md). Do not edit by hand.\n\n")
	b.WriteString("## Host and toolchain\n\n")
	fmt.Fprintf(&b, "- date: %s\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(&b, "- hardware: %s\n", hardwareDetails())
	fmt.Fprintf(&b, "- host: %s\n", hostDescription())
	fmt.Fprintf(&b, "- clang: %s\n- clang++: %s\n- rustc: %s\n- cargo: %s\n- go: %s\n- blood: %s\n- rattle: %s\n", tc.clang, tc.clangxx, tc.rustc, tc.cargo, tc.goVer, tc.blood, tc.rattle)
	fmt.Fprintf(&b, "- rows measured in %d interleaved rounds: each round runs every row once, a workload's rows in an order rotated by one each round, so the rows of a workload run seconds apart in every round; per-row intervals are 95%% confidence (Student's t, n-1 degrees of freedom) over the rounds\n", runs)
	b.WriteString("- targets compare kern with its reference row round by round: the geometric mean of the paired ratios and its 95% interval; a target is met when the whole interval is on the right side of it, missed when the whole interval is on the wrong side, undecided otherwise (bench/PROTOCOL.md)\n")
	if loads != "" {
		fmt.Fprintf(&b, "- %s\n", loads)
	}
	if tc.kernDriver != "" {
		fmt.Fprintf(&b, "- Kern compiler supplied with `-kern-bin`: %s. Compile times cover `kern build` alone.\n", tc.kernDriver)
	} else {
		b.WriteString("- the kern driver is built once with `go build ./cmd/kern`; kern compile times are for `kern build` alone\n")
	}
	b.WriteString("- the reserved extension column is always \"no\" in Phase 2; only the user-level row (§2.3(a)) exists per workload in this phase\n")
	b.WriteString("- threads: the workload's thread count (workers + the main thread where it feeds work); failure path: the failures= count printed by the KERN_BENCH_FAIL=1 run, n/a when the workload has no failure path or the program prints no failures field\n")
	if la := loadAverage(); la != "" {
		fmt.Fprintf(&b, "- load average at start (1, 5, 15 min): %s; multi-threaded rows are sensitive to other load on the host\n", la)
	}
	for _, w := range tc.warnings {
		fmt.Fprintf(&b, "- warning: %s\n", w)
	}
	b.WriteString("\n")
	b.WriteString(suiteThroughput(rows, runs))

	for _, w := range workloads {
		fmt.Fprintf(&b, "## %s\n\n", w)
		var wrows []*row
		for _, r := range rows {
			if r.workload == w {
				wrows = append(wrows, r)
			}
		}
		b.WriteString(checksumLine(wrows))
		b.WriteString(failureLine(w, wrows))
		b.WriteString(targetLine(wrows))
		b.WriteString(peerComparisons(wrows, runs))
		for _, r := range wrows {
			for _, x := range r.runs {
				if x.wall > slowRun {
					fmt.Fprintf(&b, "Note: %s/%s took %.1f s in one run, above the ~5 s guideline; the ops count was left as specified.\n\n", r.lang, r.cfg, x.wall.Seconds())
					break
				}
			}
		}
		for _, cfg := range []string{"release", "debug"} {
			var crows []*row
			for _, r := range wrows {
				if r.cfg == cfg {
					crows = append(crows, r)
				}
			}
			if len(crows) == 0 {
				continue
			}
			fmt.Fprintf(&b, "### %s\n\n", cfg)
			b.WriteString("| language | threads | throughput (Mops/s) | p50 ns | p99 ns | peak RSS (MiB) | text bytes | compile time | unsafe lines | allocs | copies | ownership places | reserved ext | failure path | checksum |\n")
			b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
			var notes []string
			threads := threadsOf(w)
			for _, r := range crows {
				switch {
				case r.skip != "":
					fmt.Fprintf(&b, "| %s | %s | skipped | | | | | | | | | | | | |\n", r.label(), threads)
					notes = append(notes, fmt.Sprintf("%s: skipped (%s)", r.label(), r.skip))
				case r.buildErr != "":
					fmt.Fprintf(&b, "| %s | %s | build failed | | | | | | | | | | | | |\n", r.label(), threads)
					notes = append(notes, fmt.Sprintf("%s: build failed: %s", r.label(), firstLine(r.buildErr)))
				case len(r.runs) == 0:
					fmt.Fprintf(&b, "| %s | %s | run failed | | | | | %s | %d | %s | %s | %s | no | %s | |\n", r.label(), threads, r.compile.Round(time.Millisecond), r.unsafeLines, r.allocs, r.copies, r.places, failureCell(r))
					notes = append(notes, fmt.Sprintf("%s: every run failed: %s", r.label(), firstLine(strings.Join(r.errs, "; "))))
				default:
					tp, tpCI := meanCI(mapRuns(r.runs, func(x runResult) float64 { return float64(x.ops) / float64(x.ns) * 1e3 }))
					p50, p50CI := meanCI(mapRuns(r.runs, func(x runResult) float64 { return float64(x.p50) }))
					p99, p99CI := meanCI(mapRuns(r.runs, func(x runResult) float64 { return float64(x.p99) }))
					rss, rssCI := meanCI(mapRuns(r.runs, func(x runResult) float64 { return x.rss / (1 << 20) }))
					text := strconv.FormatInt(r.text, 10)
					if r.textNote != "" {
						text += " (" + r.textNote + ")"
					}
					fmt.Fprintf(&b, "| %s | %s | %.1f ± %.1f | %.0f ± %.0f | %.0f ± %.0f | %.1f ± %.1f | %s | %s | %d | %s | %s | %s | no | %s | %d |\n",
						r.label(), threads, tp, tpCI, p50, p50CI, p99, p99CI, rss, rssCI, text, r.compile.Round(time.Millisecond), r.unsafeLines, r.allocs, r.copies, r.places, failureCell(r), r.runs[0].checksum)
					if len(r.errs) > 0 {
						notes = append(notes, fmt.Sprintf("%s: %d of %d runs failed: %s", r.label(), len(r.errs), runs, firstLine(r.errs[0])))
					}
				}
				if r.failErr != "" {
					notes = append(notes, fmt.Sprintf("%s: failure-path run failed: %s", r.label(), firstLine(r.failErr)))
				}
			}
			b.WriteString("\n")
			for _, n := range notes {
				fmt.Fprintf(&b, "- %s\n", n)
			}
			if len(notes) > 0 {
				b.WriteString("\n")
			}
		}
	}
	if experiment != "" {
		b.WriteString(experiment)
	}
	_ = root
	return b.String()
}

// hardwareDetails reports the CPU, memory and core count of the host
// (PLAN.md 4.4 reproducible reporting).
func hardwareDetails() string {
	var parts []string
	if runtime.GOOS == "darwin" {
		for _, k := range []string{"machdep.cpu.brand_string", "hw.memsize", "hw.ncpu", "hw.perflevel0.physicalcpu", "hw.perflevel1.physicalcpu"} {
			if out, err := exec.Command("sysctl", "-n", k).Output(); err == nil {
				parts = append(parts, k+"="+strings.TrimSpace(string(out)))
			}
		}
	} else if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "model name") {
				parts = append(parts, strings.TrimSpace(strings.SplitN(line, ":", 2)[1]))
				break
			}
		}
		if m, err := os.ReadFile("/proc/meminfo"); err == nil {
			parts = append(parts, firstLine(string(m)))
		}
	}
	if len(parts) == 0 {
		return "unknown"
	}
	return strings.Join(parts, "; ")
}

// separations renders the §9 separations: backend immaturity (the aliasing
// experiment), intrinsic overhead (runtime checks elided, a measurement-only
// build), handle indirection (identity tags: debug versus release rows) and
// library unsafe code (the hosted runtime's C lines against the kern
// programs' unsafe lines).
func separations(root, buildDir, kernBin string, runs int, rows []*row) string {
	var b strings.Builder
	b.WriteString("## §9 separations\n\n")
	b.WriteString("- **Backend immaturity**: the `[unproven]` aliasing experiment above isolates what LLVM gains from the §5.4 attributes. The containers are kern code that LLVM inlines (docs/reports/containers-in-kern.md); the remaining gap to C and Rust on container workloads is the checks (next row), the benchmark plumbing's calls that LLVM leaves out of line, and the hashing and tree code itself.\n")
	// intrinsic overhead: checks elided
	type pair struct{ normal, elided float64 }
	results := map[string]pair{}
	for _, w := range []string{"vector", "hash_table", "packet_parser", "ring_buffer"} {
		src := filepath.Join(root, "bench", "kern", w, w+".kern")
		if kernBin == "" || !exists(src) {
			continue
		}
		dir := filepath.Join(buildDir, w)
		_ = os.MkdirAll(dir, 0o755)
		bins := map[string]string{"normal": filepath.Join(dir, "kern-sep-normal"), "elided": filepath.Join(dir, "kern-sep-elided")}
		if _, err := runCmd(root, kernBin, "build", "--opt=release", "-o", bins["normal"], src); err != nil {
			continue
		}
		if _, err := runCmd(root, kernBin, "build", "--opt=release", "--unsafe-elide-checks", "-o", bins["elided"], src); err != nil {
			continue
		}
		tp := map[string]float64{}
		ok := true
		for k, bin := range bins {
			var rs []runResult
			for i := 0; i < runs; i++ {
				res, err := runOnce(root, bin, nil)
				if err != nil {
					ok = false
					break
				}
				rs = append(rs, res)
			}
			if !ok || len(rs) == 0 {
				ok = false
				break
			}
			tp[k], _ = meanCI(mapRuns(rs, func(r runResult) float64 { return float64(r.ops) / float64(r.ns) * 1e3 }))
		}
		if ok {
			results[w] = pair{tp["normal"], tp["elided"]}
		}
	}
	b.WriteString("- **Intrinsic overhead** (runtime checks: bounds, overflow, conversion; `kern build --unsafe-elide-checks` is a measurement-only build, never a configuration of the language):\n\n")
	b.WriteString("| workload | checks on (Mops/s) | checks elided | cost of checks |\n|---|---|---|---|\n")
	for _, w := range []string{"vector", "hash_table", "packet_parser", "ring_buffer"} {
		p, ok := results[w]
		if !ok {
			fmt.Fprintf(&b, "| %s | n/a | n/a | n/a |\n", w)
			continue
		}
		fmt.Fprintf(&b, "| %s | %.1f | %.1f | %.0f%% |\n", w, p.normal, p.elided, (p.elided/p.normal-1)*100)
	}
	b.WriteString("\n- **Handle indirection** (identity tags on pool and arena handles, `--opt debug` against `--opt release`; tag cost is the relative execution-time overhead of the debug row):\n\n| workload | release (Mops/s) | debug | tag cost |\n|---|---|---|---|\n")
	byKey := map[string]*row{}
	for _, r := range rows {
		if r.lang == "kern" && r.isMain() && len(r.runs) > 0 {
			byKey[r.workload+"/"+r.cfg] = r
		}
	}
	for _, w := range []string{"btree", "arena_ast", "buffer_pool", "intrusive_run_queue"} {
		rel, dbg := byKey[w+"/release"], byKey[w+"/debug"]
		if rel == nil || dbg == nil {
			continue
		}
		a, _ := meanCI(mapRuns(rel.runs, func(r runResult) float64 { return float64(r.ops) / float64(r.ns) * 1e3 }))
		d, _ := meanCI(mapRuns(dbg.runs, func(r runResult) float64 { return float64(r.ops) / float64(r.ns) * 1e3 }))
		fmt.Fprintf(&b, "| %s | %.1f | %.1f | %.0f%% |\n", w, a, d, (a/d-1)*100)
	}
	// library unsafe code (§2.3(b)): the containers are kern code in the
	// prelude whose raw operations sit in contracted unsafe blocks; the
	// runtime-provided objects (Shared, Mutex, threads, the system
	// allocator, traps and output) remain C, outside the language's checks
	rtLines := 0
	if bts, err := os.ReadFile(filepath.Join(root, "runtime", "hosted", "src", "kern_rt.c")); err == nil {
		rtLines = strings.Count(string(bts), "\n")
	}
	preludeUnsafe := unsafeLines([]string{filepath.Join(root, "std", "core.kern")})
	kernUnsafe := unsafeLines(globFiles(filepath.Join(root, "bench", "kern"), "*/*.kern"))
	fmt.Fprintf(&b, "\n- **Library unsafe code**: the containers (Box, Vec, Pool, Arena) are kern code in std/core.kern with %d lines containing `unsafe` (§2.3(b), each block under a contract, listed in docs/unsafe-audit.md); the hosted runtime is %d lines of C for the runtime-provided objects, traps, output and threads (all of it outside the language's checks); the thirteen kern workloads contain %d lines inside `unsafe` blocks (§2.3(a)).\n", preludeUnsafe, rtLines, kernUnsafe)
	b.WriteString("- **Profiles**: every row is `--env hosted`; the freestanding profile of the page-frame allocator, ring buffer and intrusive run queue needs QEMU and is not measured here (docs/reports/phase-3.md).\n\n")
	return b.String()
}
