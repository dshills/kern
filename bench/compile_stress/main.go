// Command compile_stress generates an equivalent, intentionally
// compile-heavy program in C, C++, Rust, Go, and Kern, compiles each in
// debug and release modes (cold cache), verifies every binary produces the
// exact same runtime checksum, and reports compile time, peak compiler RSS,
// binary size, and compilation throughput.
//
// Usage:
//
//	go run ./bench/compile_stress [-scale 1] [-runs 3] [-langs c,cpp,rust,go,kern] [-out bench/COMPILE_SPEED.md]
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

type cfgSpec struct {
	nRec int // distinct Metric record types -> nRec*nRec generic pair instantiations
	nVM  int // 16-register, 32-branch state-machine functions
	nEv  int // 24-variant tagged-union evaluator functions
	nDag int // dense call-DAG functions
}

func specForScale(scale int) cfgSpec {
	if scale < 1 {
		scale = 1
	}
	nRec := 16
	if scale >= 2 {
		nRec = 20
	}
	if scale >= 3 {
		nRec = 24
	}
	return cfgSpec{
		nRec: nRec,
		nVM:  40 * scale,
		nEv:  24 * scale,
		nDag: 120 * scale,
	}
}

type measurement struct {
	lang     string
	mode     string // "debug", "release", "check"
	loc      int
	times    []time.Duration
	median   time.Duration
	min      time.Duration
	max      time.Duration
	peakRSS  int64 // bytes
	binBytes int64
	runTime  time.Duration
	checksum string
	err      string
}

func main() {
	scale := flag.Int("scale", 1, "program complexity multiplier (1=default ~9k LOC + 256 generic pairs, 2=heavy, 3=extreme)")
	runs := flag.Int("runs", 3, "cold-cache compile runs per language/mode")
	langsFlag := flag.String("langs", "c,cpp,rust,go,kern,blood,rattle", "comma-separated languages to benchmark")
	outPath := flag.String("out", "", "optional path to write markdown report")
	keepDir := flag.String("keep", "", "optional directory to keep generated source files")
	flag.Parse()

	if *runs < 1 {
		fmt.Fprintln(os.Stderr, "-runs must be >= 1")
		os.Exit(1)
	}
	root, err := findRepoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "find repo root: %v\n", err)
		os.Exit(1)
	}

	want := map[string]bool{}
	for _, l := range strings.Split(*langsFlag, ",") {
		l = strings.TrimSpace(l)
		if l != "" {
			want[l] = true
		}
	}

	workDir := *keepDir
	if workDir == "" {
		d, err := os.MkdirTemp("", "kern-compile-stress-")
		if err != nil {
			fmt.Fprintf(os.Stderr, "mktemp: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = os.RemoveAll(d) }()
		workDir = d
	} else {
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "mkdir %s: %v\n", workDir, err)
			os.Exit(1)
		}
	}

	spec := specForScale(*scale)
	fmt.Printf("Generating compile-stress benchmark (scale=%d: %d generic pairs, %d 32-branch CFG blocks, %d 24-variant union evaluators, %d call-DAG functions)...\n",
		*scale, spec.nRec*spec.nRec, spec.nVM, spec.nEv, spec.nDag)

	sources := map[string]string{}
	locs := map[string]int{}
	writeSrc := func(lang, rel, content string) {
		p := filepath.Join(workDir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			panic(err)
		}
		sources[lang] = p
		locs[lang] = strings.Count(content, "\n")
	}

	if want["c"] {
		writeSrc("c", "c/stress.c", genC(spec))
	}
	if want["cpp"] {
		writeSrc("cpp", "cpp/stress.cpp", genCPP(spec))
	}
	if want["rust"] {
		writeSrc("rust", "rust/stress.rs", genRust(spec))
	}
	if want["go"] {
		writeSrc("go", "go/stress.go", genGo(spec))
	}
	if want["kern"] {
		writeSrc("kern", "kern/stress.kern", genKern(spec))
	}
	if want["blood"] {
		writeSrc("blood", "blood/main.blood", genBlood(spec))
		_ = os.WriteFile(filepath.Join(workDir, "blood", "package.blood"), []byte("Package {\n    name: \"stress\"\n    version: \"0.1.0\"\n    entry: \"stress.main\"\n}\n"), 0o644)
	}
	if want["rattle"] {
		writeSrc("rattle", "rattle/src/main.rt", genRattle(spec))
	}

	bloodBin := findBloodBin()
	rattleBin, rattleArgs, rattleSkip := findRattleToolchain()

	// Build kern compiler driver once (outside timed compilation).
	kernBin := ""
	if want["kern"] {
		kernBin = filepath.Join(workDir, "kern-cli")
		cmd := exec.Command("go", "build", "-o", kernBin, "./cmd/kern")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "failed to build kern CLI: %v\n%s\n", err, out)
			os.Exit(1)
		}
	}

	// Pre-warm a dedicated Go stdlib GOCACHE (fmt + os) so Go doesn't recompile
	// its standard library on every run, matching C/C++/Rust/Kern fairly while
	// still compiling 100% of stress.go cold on every run via a unique module.
	goCacheBase := ""
	if want["go"] {
		goCacheBase = filepath.Join(workDir, "gocache-std")
		warmDir := filepath.Join(workDir, "go-warm")
		_ = os.MkdirAll(warmDir, 0o755)
		_ = os.WriteFile(filepath.Join(warmDir, "go.mod"), []byte("module warm\ngo 1.21\n"), 0o644)
		_ = os.WriteFile(filepath.Join(warmDir, "main.go"), []byte("package main\nimport (\"fmt\"; \"os\")\nfunc main() { fmt.Println(len(os.Args)) }\n"), 0o644)
		for _, extra := range [][]string{{}, {"-gcflags=all=-N -l"}} {
			args := append([]string{"build"}, extra...)
			args = append(args, "-o", filepath.Join(warmDir, "w"), ".")
			cmd := exec.Command("go", args...)
			cmd.Dir = warmDir
			cmd.Env = append(os.Environ(), "GOCACHE="+goCacheBase)
			if out, err := cmd.CombinedOutput(); err != nil {
				fmt.Fprintf(os.Stderr, "failed to warm go stdlib cache: %v\n%s\n", err, out)
				os.Exit(1)
			}
		}
	}

	versions := gatherVersions(root, kernBin, bloodBin, rattleBin)
	var results []measurement

	benchOne := func(lang, mode string, makeCmd func(iter int, outBin string) (*exec.Cmd, string)) {
		m := measurement{lang: lang, mode: mode, loc: locs[lang]}
		fmt.Printf("  %-5s %-8s (%5d LOC) ", lang, mode, m.loc)
		var lastBin string
		for i := 0; i < *runs; i++ {
			outBin := filepath.Join(workDir, fmt.Sprintf("bin_%s_%s_%d", lang, mode, i))
			cmd, workSub := makeCmd(i, outBin)
			start := time.Now()
			out, err := cmd.CombinedOutput()
			elapsed := time.Since(start)
			if err != nil {
				m.err = fmt.Sprintf("%v: %s", err, strings.TrimSpace(string(out)))
				fmt.Printf("FAILED\n    %s\n", m.err)
				results = append(results, m)
				return
			}
			rss := childRSS(cmd)
			if rss > m.peakRSS {
				m.peakRSS = rss
			}
			m.times = append(m.times, elapsed)
			if mode != "check" {
				lastBin = outBin
			}
			_ = workSub
		}
		sorted := append([]time.Duration(nil), m.times...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		m.min = sorted[0]
		m.max = sorted[len(sorted)-1]
		m.median = sorted[len(sorted)/2]

		if lastBin != "" {
			if st, err := os.Stat(lastBin); err == nil {
				m.binBytes = st.Size()
			}
			runStart := time.Now()
			out, err := exec.Command(lastBin).CombinedOutput()
			m.runTime = time.Since(runStart)
			if err != nil {
				m.err = fmt.Sprintf("exec failed: %v: %s", err, strings.TrimSpace(string(out)))
				fmt.Printf("EXEC FAILED: %s\n", m.err)
				results = append(results, m)
				return
			}
			m.checksum = strings.TrimSpace(string(out))
		}
		fmt.Printf("median=%8s  (min=%s max=%s)  rss=%5.1f MiB  bin=%6.1f KiB  %s\n",
			fmtDur(m.median), fmtDur(m.min), fmtDur(m.max),
			float64(m.peakRSS)/(1024*1024), float64(m.binBytes)/1024, m.checksum)
		results = append(results, m)
	}

	if want["c"] {
		src := sources["c"]
		benchOne("c", "debug", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command("clang", "-O0", "-o", outBin, src), ""
		})
		benchOne("c", "release", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command("clang", "-O2", "-o", outBin, src), ""
		})
	}
	if want["cpp"] {
		src := sources["cpp"]
		benchOne("cpp", "debug", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command("clang++", "-std=c++20", "-O0", "-o", outBin, src), ""
		})
		benchOne("cpp", "release", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command("clang++", "-std=c++20", "-O2", "-o", outBin, src), ""
		})
	}
	if want["rust"] {
		src := sources["rust"]
		locs["rust (1-cgu)"] = locs["rust"]
		benchOne("rust", "debug", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command("rustc", "--edition=2021", "-C", "opt-level=0", "-o", outBin, src), ""
		})
		benchOne("rust", "release", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command("rustc", "--edition=2021", "-C", "opt-level=2", "-o", outBin, src), ""
		})
		benchOne("rust (1-cgu)", "release", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command("rustc", "--edition=2021", "-C", "opt-level=2", "-C", "codegen-units=1", "-o", outBin, src), ""
		})
	}
	if want["go"] {
		srcBytes, _ := os.ReadFile(sources["go"])
		makeGo := func(mode string, extra ...string) func(int, string) (*exec.Cmd, string) {
			return func(iter int, outBin string) (*exec.Cmd, string) {
				// Unique module name per iteration prevents Go's GOCACHE from
				// reusing the compiled stress package while keeping stdlib warm.
				sub := filepath.Join(workDir, fmt.Sprintf("gorun_%s_%d", mode, iter))
				_ = os.MkdirAll(sub, 0o755)
				_ = os.WriteFile(filepath.Join(sub, "go.mod"), []byte(fmt.Sprintf("module stress_%s_%d\ngo 1.21\n", mode, iter)), 0o644)
				_ = os.WriteFile(filepath.Join(sub, "main.go"), srcBytes, 0o644)
				args := append([]string{"build"}, extra...)
				args = append(args, "-o", outBin, ".")
				cmd := exec.Command("go", args...)
				cmd.Dir = sub
				cmd.Env = append(os.Environ(), "GOCACHE="+goCacheBase)
				return cmd, sub
			}
		}
		benchOne("go", "debug", makeGo("debug", "-gcflags=all=-N -l"))
		benchOne("go", "release", makeGo("release"))
	}
	if want["kern"] {
		src := sources["kern"]
		benchOne("kern", "check", func(_ int, _ string) (*exec.Cmd, string) {
			return exec.Command(kernBin, "check", src), ""
		})
		benchOne("kern", "debug", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command(kernBin, "build", "--opt=debug", "-o", outBin, src), ""
		})
		benchOne("kern", "release", func(_ int, outBin string) (*exec.Cmd, string) {
			return exec.Command(kernBin, "build", "--opt=release", "-o", outBin, src), ""
		})
	}
	if want["blood"] {
		if bloodBin == "" {
			fmt.Printf("  %-5s skipped (blood compiler not found in PATH or $HOME/.blood/bin)\n", "blood")
		} else {
			bloodSrc, _ := os.ReadFile(sources["blood"])
			bloodPkg, _ := os.ReadFile(filepath.Join(workDir, "blood", "package.blood"))
			makeBlood := func(mode string, verbArgs ...string) func(int, string) (*exec.Cmd, string) {
				return func(iter int, outBin string) (*exec.Cmd, string) {
					// Fresh package directory and --db per iteration with
					// BLOOD_OBJ_CACHE=0 guarantees a cold-cache compile.
					sub := filepath.Join(workDir, fmt.Sprintf("bloodrun_%s_%d", mode, iter))
					dbDir := filepath.Join(sub, ".blood-db")
					_ = os.MkdirAll(sub, 0o755)
					_ = os.WriteFile(filepath.Join(sub, "package.blood"), bloodPkg, 0o644)
					_ = os.WriteFile(filepath.Join(sub, "main.blood"), bloodSrc, 0o644)
					args := []string{"--db", dbDir}
					args = append(args, verbArgs...)
					if mode != "check" {
						args = append(args, "-o", outBin)
					}
					cmd := exec.Command(bloodBin, args...)
					cmd.Dir = sub
					cmd.Env = append(os.Environ(), "BLOOD_OBJ_CACHE=0")
					return cmd, sub
				}
			}
			benchOne("blood", "check", makeBlood("check", "check"))
			benchOne("blood", "debug", makeBlood("debug", "build", "--dev"))
			benchOne("blood", "release", makeBlood("release", "build", "--release", "--opt", "2"))
		}
	}
	if want["rattle"] {
		if rattleBin == "" {
			fmt.Printf("  %-5s skipped (%s)\n", "rattle", rattleSkip)
		} else {
			src := sources["rattle"]
			benchOne("rattle", "release", func(_ int, outBin string) (*exec.Cmd, string) {
				args := []string{"build", "--unproved", "--crate-name", "stress", "--output", outBin}
				args = append(args, rattleArgs...)
				args = append(args, "stress="+src+",core,std")
				return exec.Command(rattleBin, args...), ""
			})
		}
	}

	var kernPhases []kernPhaseProfile
	if want["kern"] {
		if srcBytes, err := os.ReadFile(sources["kern"]); err == nil {
			for _, lvl := range []string{"debug", "release"} {
				p := profileKernPhases(sources["kern"], srcBytes, lvl, filepath.Join(workDir, "phase_"+lvl))
				kernPhases = append(kernPhases, p)
			}
		}
	}

	// Verify every executed binary produced the exact same checksum!
	expectedChecksum := ""
	mismatch := false
	for _, r := range results {
		if r.err != "" || r.checksum == "" {
			continue
		}
		if expectedChecksum == "" {
			expectedChecksum = r.checksum
		} else if r.checksum != expectedChecksum {
			fmt.Fprintf(os.Stderr, "CHECKSUM MISMATCH: %s/%s got %q, want %q\n", r.lang, r.mode, r.checksum, expectedChecksum)
			mismatch = true
		}
	}

	report := renderReport(spec, *scale, *runs, versions, results, kernPhases, expectedChecksum, mismatch)
	fmt.Println()
	fmt.Print(report)

	if *outPath != "" {
		fullOut := *outPath
		if !filepath.IsAbs(fullOut) {
			fullOut = filepath.Join(root, fullOut)
		}
		if err := os.WriteFile(fullOut, []byte(report), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write report: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("\nWrote report to %s\n", fullOut)
	}
	if mismatch {
		os.Exit(1)
	}
}

type kernPhaseProfile struct {
	mode                                           string
	resolve, check, lower, opt, emitLLVM, clangObj time.Duration
	irBytes                                        int
}

func profileKernPhases(name string, srcBytes []byte, optLevel, outBin string) kernPhaseProfile {
	p := kernPhaseProfile{mode: optLevel}
	srcs := []*source.File{{Name: name, Bytes: srcBytes}}

	t0 := time.Now()
	prog := resolve.ResolveFor(srcs, optLevel == "release")
	p.resolve = time.Since(t0)

	t1 := time.Now()
	_ = check.Check(prog)
	p.check = time.Since(t1)

	t2 := time.Now()
	mod, _ := lower.Lower(prog)
	p.lower = time.Since(t2)

	t3 := time.Now()
	_ = opt.Run(mod, opt.ExecOptionsFor(optLevel))
	p.opt = time.Since(t3)

	t4 := time.Now()
	lo := llvm.Options{Triple: native.HostTriple(), Release: optLevel == "release"}
	units, _ := llvm.EmitUnits(mod, lo, llvm.RecommendedCGUs(mod, optLevel == "release"))
	p.emitLLVM = time.Since(t4)
	for _, u := range units {
		p.irBytes += len(u)
	}

	t5 := time.Now()
	_ = native.BuildModule(mod, srcs, outBin, native.Options{Opt: optLevel})
	// native.BuildModule re-emits LLVM IR + invokes clang + links; subtract emitLLVM.
	totalNative := time.Since(t5)
	if totalNative > p.emitLLVM {
		p.clangObj = totalNative - p.emitLLVM
	}
	return p
}

func renderReport(spec cfgSpec, scale, runs int, versions map[string]string, results []measurement, kernPhases []kernPhaseProfile, checksum string, mismatch bool) string {
	var b strings.Builder
	b.WriteString("# Compile-Speed Stress Benchmark\n\n")
	fmt.Fprintf(&b, "- **Host**: `%s/%s` (%d CPUs)\n", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
	fmt.Fprintf(&b, "- **Workload (`scale=%d`)**: %d generic/specialized type pairs (`%d×%d`), %d 16-register 32-branch CFG blocks, %d 24-variant tagged-union evaluators, %d dense call-DAG functions\n",
		scale, spec.nRec*spec.nRec, spec.nRec, spec.nRec, spec.nVM, spec.nEv, spec.nDag)
	fmt.Fprintf(&b, "- **Runs**: %d cold-cache compiles per row (median reported)\n", runs)
	if checksum != "" && !mismatch {
		fmt.Fprintf(&b, "- **Verified Checksum**: `%s` (identical across all languages & build modes)\n", checksum)
	}
	b.WriteString("- **Toolchains**: ")
	var tv []string
	for _, k := range []string{"c", "cpp", "rust", "go", "kern", "blood", "rattle"} {
		if v := versions[k]; v != "" {
			tv = append(tv, k+"="+v)
		}
	}
	b.WriteString(strings.Join(tv, ", ") + "\n\n")

	for _, mode := range []string{"debug", "release"} {
		var rows []measurement
		for _, r := range results {
			if r.mode == mode {
				rows = append(rows, r)
			}
		}
		if len(rows) == 0 {
			continue
		}
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].err != "" {
				return false
			}
			if rows[j].err != "" {
				return true
			}
			return rows[i].median < rows[j].median
		})
		fastest := rows[0].median
		title := strings.ToUpper(mode[:1]) + mode[1:]
		fmt.Fprintf(&b, "## %s Build Speed\n\n", title)
		b.WriteString("| Rank | Language | LOC | Median Compile | Min / Max | Ratio vs Fastest | LOC/sec | Peak Compiler RSS | Binary Size | Exec Time |\n")
		b.WriteString("|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		for idx, r := range rows {
			if r.err != "" {
				fmt.Fprintf(&b, "| - | **%s** | %d | ERROR | - | - | - | - | - | - |\n", r.lang, r.loc)
				continue
			}
			ratio := float64(r.median) / float64(fastest)
			locPerSec := float64(r.loc) / r.median.Seconds()
			fmt.Fprintf(&b, "| %d | **%s** | %d | **%s** | %s / %s | %.2fx | %.0f | %.1f MiB | %.1f KiB | %s |\n",
				idx+1, r.lang, r.loc, fmtDur(r.median), fmtDur(r.min), fmtDur(r.max),
				ratio, locPerSec, float64(r.peakRSS)/(1024*1024), float64(r.binBytes)/1024, fmtDur(r.runTime))
		}
		b.WriteString("\n")
	}

	// Front-end check-only rows (kern check, blood check).
	var checkRows []measurement
	for _, r := range results {
		if r.mode == "check" && r.err == "" {
			checkRows = append(checkRows, r)
		}
	}
	if len(checkRows) > 0 {
		sort.Slice(checkRows, func(i, j int) bool { return checkRows[i].median < checkRows[j].median })
		b.WriteString("## Front-End Check Only (`check`: lex + parse + type/ownership check)\n\n")
		b.WriteString("| Language | LOC | Median Check | Min / Max | LOC/sec | Peak Compiler RSS |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|\n")
		for _, r := range checkRows {
			locPerSec := float64(r.loc) / r.median.Seconds()
			fmt.Fprintf(&b, "| **%s** | %d | **%s** | %s / %s | %.0f | %.1f MiB |\n",
				r.lang, r.loc, fmtDur(r.median), fmtDur(r.min), fmtDur(r.max), locPerSec, float64(r.peakRSS)/(1024*1024))
		}
		b.WriteString("\n")
	}
	if len(kernPhases) > 0 {
		b.WriteString("## Kern Internal Phase Breakdown\n\n")
		b.WriteString("| Mode | Lex+Parse+Resolve | Ownership Check | Lower (Mono+IR) | Kern IR Opt | Emit LLVM IR | LLVM IR Size | Clang Codegen+Link |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, p := range kernPhases {
			fmt.Fprintf(&b, "| **%s** | %s | %s | %s | %s | %s | %.1f MiB | %s |\n",
				p.mode, fmtDur(p.resolve), fmtDur(p.check), fmtDur(p.lower), fmtDur(p.opt),
				fmtDur(p.emitLLVM), float64(p.irBytes)/(1024*1024), fmtDur(p.clangObj))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func fmtDur(d time.Duration) string {
	if d >= time.Second {
		return fmt.Sprintf("%.3fs", d.Seconds())
	}
	if d >= time.Millisecond {
		return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond))
	}
	return fmt.Sprintf("%.0fus", float64(d)/float64(time.Microsecond))
}

func childRSS(cmd *exec.Cmd) int64 {
	if cmd.ProcessState == nil {
		return 0
	}
	ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
	if !ok || ru == nil {
		return 0
	}
	if runtime.GOOS == "darwin" {
		return ru.Maxrss
	}
	return ru.Maxrss * 1024
}

func findBloodBin() string {
	if p := os.Getenv("BLOOD_BIN"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("blood"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".blood", "bin", "blood")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// findRattleToolchain resolves the Rattle compiler binary and standard library
// `.rti` flags. Upstream anthropics/rattle targets x86_64 Linux only.
func findRattleToolchain() (bin string, libArgs []string, skipReason string) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		if os.Getenv("RATTLE_BIN") == "" {
			return "", nil, fmt.Sprintf("upstream anthropics/rattle targets linux/amd64 only (host is %s/%s; set RATTLE_BIN + RATTLE_ROOT to override)", runtime.GOOS, runtime.GOARCH)
		}
	}
	if p := os.Getenv("RATTLE_BIN"); p != "" {
		if _, err := os.Stat(p); err == nil {
			bin = p
		}
	}
	if bin == "" {
		if p, err := exec.LookPath("rattle"); err == nil {
			bin = p
		}
	}
	if bin == "" {
		return "", nil, "rattle compiler not found in PATH or RATTLE_BIN"
	}
	rattleRoot := os.Getenv("RATTLE_ROOT")
	if rattleRoot == "" {
		rattleRoot = filepath.Dir(filepath.Dir(bin))
	}
	crates := []string{"core", "os", "access", "heap", "global", "alloc", "std"}
	libArgs = append(libArgs, "--library-crates", strings.Join(crates, ","))
	for _, c := range crates {
		rti := filepath.Join(rattleRoot, "bazel-bin", "library", c, c+".rti")
		if _, err := os.Stat(rti); err != nil {
			return "", nil, fmt.Sprintf("missing %s (set RATTLE_ROOT to built anthropics/rattle checkout)", rti)
		}
		libArgs = append(libArgs, c+"="+rti)
	}
	return bin, libArgs, ""
}

func gatherVersions(root, kernBin, bloodBin, rattleBin string) map[string]string {
	out := map[string]string{}
	firstLine := func(name string, args ...string) string {
		b, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			return ""
		}
		line, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
		return line
	}
	out["c"] = firstLine("clang", "--version")
	out["cpp"] = firstLine("clang++", "--version")
	out["rust"] = firstLine("rustc", "--version")
	out["go"] = firstLine("go", "version")
	if kernBin != "" {
		cmd := exec.Command("git", "rev-parse", "--short", "HEAD")
		cmd.Dir = root
		if b, err := cmd.Output(); err == nil {
			out["kern"] = "HEAD@" + strings.TrimSpace(string(b))
		}
	}
	if bloodBin != "" {
		out["blood"] = firstLine(bloodBin, "--version")
	}
	if rattleBin != "" {
		v := firstLine(rattleBin, "--version")
		if v == "" {
			v = "rattle"
		}
		out["rattle"] = v
	}
	return out
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found")
		}
		dir = parent
	}
}
