// Package native builds kern programs to native executables: the semantic IR
// is emitted as textual LLVM IR and compiled with clang together with the
// hosted runtime (PLAN.md 2.1, 2.2).
package native

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/runtime/freestanding"
	"github.com/dshills/kern/runtime/hosted"
)

// ObjectStats counts application code generation units for one cached build.
// A restored object still participates in the final link.
type ObjectStats struct {
	Units       int  `json:"units"`
	LLVMHits    int  `json:"llvm_hits,omitempty"`
	Hits        int  `json:"hits"`
	PlannedLink bool `json:"planned_link,omitempty"`
}

// Options selects the build configuration (PLAN.md §0).
type Options struct {
	Opt      string // debug | release
	Triple   string // LLVM target triple; "" is the host
	EmitLLVM string // when set, the LLVM IR text is also written here
	// ObjectCache opts into hosted object reuse under a trusted directory.
	ObjectCache string
	// DevUnits enables stable partitioning and LLVM reuse for debug edits.
	DevUnits *llvm.DevUnits
	// ObjectStats, when supplied, receives reuse counts for this build.
	ObjectStats *ObjectStats
	// Tokens optionally reuses lexical work from project discovery.
	Tokens parser.TokenCache
	// ExtraSources are C files compiled and linked with the program (FFI
	// fixtures' counterparts).
	ExtraSources []string
	// TestHooks links the test-only runtime symbols (`testing.*`); without
	// it a program referencing them fails to link (PLAN.md 2.3).
	TestHooks bool
	// Freestanding builds for a bare-metal target with the freestanding
	// runtime (PLAN.md 3.1): no OS, no allocator, prologue stack checks.
	Freestanding bool
	// TSan instruments the program and runtime with ThreadSanitizer
	// (concurrency fixtures, PLAN.md 3.3).
	TSan bool
	// Sanitize instruments the program and the runtime with
	// AddressSanitizer and UndefinedBehaviorSanitizer, for the sanitized
	// fixture runs (specs/runtime RA5); a report ends the program.
	Sanitize bool
	// StackBytes is the stack size of spawned threads and of main, 0 for
	// the runtime's default (specs/runtime RC2).
	StackBytes uint64
	// Backtrace makes the default trap handler write a backtrace unless
	// KERN_BACKTRACE=0 (specs/runtime RE2).
	Backtrace bool
	// ElideChecks is the measurement-only option that drops runtime checks
	// (PLAN.md 4.4); it is not a build configuration of the language.
	ElideChecks bool
	// Debug emits DWARF line information for the debugger (`kern debug`).
	Debug bool
	// NoStackCheck is the unsafe build option that drops the freestanding
	// prologue check (stack overflow becomes a trusted-boundary obligation).
	NoStackCheck bool
	// Board, LinkerScript and HeapBytes configure a freestanding image
	// (specs/runtime RJ1): a C file that defines the four functions of
	// kern_board.h, in place of the target's default board; a linker
	// script in place of the default one; and the size of the system
	// allocator's arena, a positive multiple of 16 (0 is the default,
	// 1,048,576).
	Board        string
	LinkerScript string
	HeapBytes    uint64
	// Startup is a file of start-up code that replaces the
	// architecture's own in a freestanding image (specs/runtime RL5). A
	// freestanding image's StackBytes is the size of its one stack.
	Startup string
}

// HeapBytesValid reports whether n is a size the freestanding arena can
// have: a positive multiple of 16, at most 1,073,741,824.
func HeapBytesValid(n uint64) bool { return n >= 16 && n%16 == 0 && n <= 1<<30 }

// sanitizeFlags build with AddressSanitizer and UndefinedBehaviorSanitizer;
// an undefined-behaviour report is fatal, as an address report is.
var sanitizeFlags = []string{"-fsanitize=address,undefined", "-fno-sanitize-recover=undefined", "-g"}

// FreestandingTriple is the default bare-metal target (QEMU virt).
const FreestandingTriple = "aarch64-unknown-none-elf"

// FreestandingTripleX8664 is the x86-64 bare-metal target (QEMU q35).
const FreestandingTripleX8664 = "x86_64-unknown-none-elf"

// Linkable reports whether freestanding images can be linked here (lld).
func Linkable() bool {
	_, err := exec.LookPath("ld.lld")
	return err == nil
}

// QEMUFor is the QEMU system emulator and machine arguments for a
// freestanding triple: the virt machine for AArch64, q35 with the
// isa-debug-exit device for x86-64 (PLAN.md 3.1). The second result is nil
// for any other triple.
func QEMUFor(triple string) (string, []string) {
	switch {
	case strings.HasPrefix(triple, "aarch64"):
		return "qemu-system-aarch64", []string{"-M", "virt", "-cpu", "cortex-a72", "-serial", "stdio", "-display", "none", "-no-reboot"}
	case strings.HasPrefix(triple, "x86_64"):
		return "qemu-system-x86_64", []string{"-M", "q35", "-serial", "stdio", "-display", "none", "-no-reboot", "-device", "isa-debug-exit,iobase=0xf4,iosize=0x04"}
	}
	return "", nil
}

// QEMUAvailable reports whether the system emulator for the triple is
// installed.
func QEMUAvailable(triple string) bool {
	emu, _ := QEMUFor(triple)
	if emu == "" {
		return false
	}
	_, err := exec.LookPath(emu)
	return err == nil
}

// HostTriple is the LLVM target triple of the build host.
func HostTriple() string {
	arch := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH]
	if arch == "" {
		arch = runtime.GOARCH
	}
	switch runtime.GOOS {
	case "darwin":
		return arch + "-apple-macosx"
	default:
		return arch + "-unknown-linux-gnu"
	}
}

// ErrNoClang reports that no clang is on the PATH.
var ErrNoClang = errors.New("clang not found")

// Available reports whether a native build can run on this machine.
func Available() bool {
	_, err := exec.LookPath("clang")
	return err == nil
}

// Build compiles srcs to the executable at out. Diagnostics are the user's
// errors; the error is a toolchain or backend failure.
func Build(srcs []*source.File, out string, opts Options) ([]diag.Diagnostic, error) {
	_, mod, ds, err := prepare(srcs, opts, false, check.Entry)
	if err != nil || len(ds) > 0 {
		return ds, err
	}
	return nil, BuildModule(mod, srcs, out, opts)
}

// Prepare runs the front end and execution passes used by Build. A debug
// session can retain the checked declarations and reuse validated bodies
// on the next edit before calling BuildModule.
func Prepare(srcs []*source.File, opts Options) (*resolve.Program, *ir.Module, []diag.Diagnostic, error) {
	return prepare(srcs, opts, opts.Opt == "debug", check.Entry)
}

func prepare(srcs []*source.File, opts Options, incremental bool, entry func(*resolve.Program) []diag.Diagnostic) (*resolve.Program, *ir.Module, []diag.Diagnostic, error) {
	prog := resolve.ResolveWithTokens(srcs, opts.Opt == "release", opts.Tokens)
	mod, ds := frontend.Lower(prog, entry, lower.Options{Incremental: incremental})
	if len(ds) > 0 {
		return nil, nil, ds, nil
	}
	if err := opt.Run(mod, opt.ExecOptionsFor(opts.Opt)); err != nil {
		return nil, nil, nil, fmt.Errorf("ir: %v", err)
	}
	return prog, mod, nil, nil
}

// BuildModule compiles and links an already lowered and optimized module
// (Build's back half): `kern test` lowers with its test functions as roots
// and builds the result (specs/test-command/SPEC.md). srcs supply the
// debug-info sources. A module with test functions builds their selecting
// entry in place of main's, hosted only.
func BuildModule(mod *ir.Module, srcs []*source.File, out string, opts Options) error {
	if opts.ObjectStats != nil {
		*opts.ObjectStats = ObjectStats{}
	}
	if mod.Entry == "" && len(mod.Tests) == 0 {
		return errors.New("no main function")
	}
	if len(mod.Tests) > 0 && opts.Freestanding {
		return errors.New("test executables are hosted only")
	}
	triple := opts.Triple
	if triple == "" {
		triple = HostTriple()
		if opts.Freestanding {
			triple = FreestandingTriple
		}
	}
	lo := llvm.Options{Triple: triple, Freestanding: opts.Freestanding, StackCheck: opts.Freestanding && !opts.NoStackCheck, TSan: opts.TSan, ASan: opts.Sanitize && !opts.Freestanding, StackBytes: opts.StackBytes, Backtrace: opts.Backtrace, KeepFrames: opts.Backtrace && opts.Opt != "release", ElideChecks: opts.ElideChecks, Release: opts.Opt == "release"}
	if opts.Debug {
		lo.Sources = map[string][]byte{}
		for _, f := range srcs {
			lo.Sources[f.Name] = f.Bytes
		}
		lo.Sources["std/core.kern"] = resolve.Prelude(opts.Opt == "release")
	}
	if opts.Freestanding {
		text, errs := llvm.EmitWith(mod, lo)
		if len(errs) > 0 {
			return fmt.Errorf("backend: %v", errs[0])
		}
		if opts.EmitLLVM != "" {
			if err := os.WriteFile(opts.EmitLLVM, []byte(text), 0o644); err != nil {
				return err
			}
		}
		return buildFreestanding(text, out, triple, opts)
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		return ErrNoClang
	}
	dir, err := os.MkdirTemp("", "kern-build-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	// Debug compiles user IR at -O0 for fast build turnaround while keeping
	// the cached C runtime compiled at -O1 (-O2 in release) so runtime helpers
	// remain fast and runtime cache keys are unchanged.
	progLevel := programLevel(opts.Opt)
	rtLevel := "-O1"
	if opts.Opt == "release" {
		rtLevel = "-O2"
	}
	// the runtime's own flags, everything its object depends on; frame
	// pointers in it too: the fault handler walks the chain through it
	// (specs/native-trap-loc); -ffile-compilation-dir=. keeps the object
	// and fingerprint independent of the caller's working directory
	rtFlags := []string{rtLevel, "-ffp-model=strict", "-fno-omit-frame-pointer", "-ffile-compilation-dir=."}
	// The runtime is one object, and a program uses a part of it. The
	// linker drops what the program does not reach, and with it the
	// system functions only that part imports: the dynamic loader binds
	// every import at launch, and the imports of sockets, files and
	// signals cost an empty program some 2.4 million instructions on
	// macOS (docs/reports/runtime-summary.md). Mach-O is stripped by
	// symbol; ELF needs a section per function. A sanitized build is
	// left whole.
	strip := !opts.TSan && !opts.Sanitize
	apple := strings.Contains(triple, "apple") || strings.Contains(triple, "darwin")
	if strip && !apple {
		rtFlags = append(rtFlags, "-ffunction-sections", "-fdata-sections")
	}
	if opts.Opt == "release" {
		rtFlags = append(rtFlags, "-DKERN_RELEASE") // identity tags off (PLAN.md 2.2)
	}
	if opts.TestHooks {
		rtFlags = append(rtFlags, "-DKERN_TEST_HOOKS")
	}
	if opts.TSan {
		rtFlags = append(rtFlags, "-fsanitize=thread", "-g")
	}
	if opts.Sanitize {
		rtFlags = append(rtFlags, sanitizeFlags...)
	}
	if opts.Debug {
		rtFlags = append(rtFlags, "-g", "-O0")
	}
	if triple != HostTriple() {
		rtFlags = append(rtFlags, "-target", triple)
	}
	// Resolve/compile the cached runtime object concurrently with LLVM IR
	// emission and CGU codegen so the clang -E -v cache check adds zero
	// critical-path latency.
	rtCh := make(chan string, 1)
	go func() {
		rtCh <- runtimeObject(clang, rtFlags)
	}()

	var linkInputs []string
	nCGU := 1
	if opts.EmitLLVM == "" {
		nCGU = llvm.RecommendedCGUs(mod, opts.Opt == "release")
	}
	if opts.DevUnits != nil && opts.Opt == "debug" && opts.cacheObjects() {
		nCGU = llvm.DevCGUs(mod)
	} else {
		opts.DevUnits = nil
	}
	linkArgs := func(inputs []string) []string {
		return hostedLinkArgs(progLevel, triple, out, inputs, strip, apple, opts)
	}
	var plan *linkPlan
	if nCGU > 1 || opts.cacheObjects() {
		var prep sync.WaitGroup
		if opts.DevUnits != nil && triple == HostTriple() && os.Getenv("KERN_NO_RUNTIME_CACHE") == "" {
			prep.Go(func() {
				plan = planDevLink(clang, hostedLinker(triple, opts, nCGU), dir, out, linkArgs)
			})
		}
		objs, err := emitAndCompileUnitsParallel(clang, dir, mod, lo, nCGU, progLevel, triple, strip, apple, opts)
		prep.Wait()
		if err != nil {
			<-rtCh
			return err
		}
		linkInputs = objs
	} else {
		text, errs := llvm.EmitWith(mod, lo)
		if len(errs) > 0 {
			<-rtCh
			return fmt.Errorf("backend: %v", errs[0])
		}
		if opts.EmitLLVM != "" {
			if err := os.WriteFile(opts.EmitLLVM, []byte(text), 0o644); err != nil {
				<-rtCh
				return err
			}
		}
		ll := filepath.Join(dir, "prog.ll")
		if err := os.WriteFile(ll, []byte(text), 0o644); err != nil {
			<-rtCh
			return err
		}
		linkInputs = []string{ll}
	}

	rt := <-rtCh
	if rt == "" {
		plan = nil // Clang must compile the runtime source as part of the link.
		rt = filepath.Join(dir, "kern_rt.c")
		if err := os.WriteFile(rt, []byte(hosted.Source), 0o644); err != nil {
			return err
		}
	}
	inputs := append(linkInputs, rt)
	if plan != nil && plan.run(inputs) {
		if opts.ObjectStats != nil {
			opts.ObjectStats.PlannedLink = true
		}
		return nil
	}
	args := linkArgs(inputs)
	// Try a fast linker for multi-object links and dev debug builds,
	// falling back to Clang's default if it cannot handle the job.
	if linker := hostedLinker(triple, opts, len(linkInputs)); linker != "" {
		if exec.Command(clang, append(args, "--ld-path="+linker)...).Run() == nil {
			return nil
		}
	}
	cmd := exec.Command(clang, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := stderr.String()
		if len(msg) > 4096 {
			msg = msg[:4096]
		}
		return fmt.Errorf("clang failed: %v: %s", err, msg)
	}
	return nil
}

// On Darwin arm64 at -O0, LLVM 23 can select GlobalISel for a callee
// and SelectionDAG for its caller. They disagree on narrow stack slots
// in aggregates. Use one selector across every Kern compilation unit.
func debugSelector(args []string, triple, level string, debug bool) []string {
	if (level == "-O0" || debug) && (strings.HasPrefix(triple, "aarch64-apple-") || strings.HasPrefix(triple, "arm64-apple-")) {
		return append(args, "-mllvm", "-global-isel=0")
	}
	return args
}

func hostedLinkArgs(progLevel, triple, out string, inputs []string, strip, apple bool, opts Options) []string {
	args := []string{progLevel, "-Wno-override-module", "-ffp-model=strict", "-fno-omit-frame-pointer", "-o", out}
	if len(inputs) > 0 && strings.HasSuffix(inputs[0], ".ll") {
		args = debugSelector(args, triple, progLevel, opts.Debug)
	}
	args = append(args, inputs...)
	switch {
	case strip && apple:
		args = append(args, "-Wl,-dead_strip")
	case strip:
		args = append(args, "-ffunction-sections", "-fdata-sections", "-Wl,--gc-sections")
	}
	if opts.Opt == "release" {
		args = append(args, "-DKERN_RELEASE")
	}
	if opts.TestHooks {
		args = append(args, "-DKERN_TEST_HOOKS")
	}
	if opts.TSan {
		args = append(args, "-fsanitize=thread", "-g")
	}
	if opts.Sanitize {
		args = append(args, sanitizeFlags...)
	}
	if opts.Debug {
		args = append(args, "-g", "-O0")
	}
	args = append(args, opts.ExtraSources...)
	args = append(args, "-lpthread", "-lm") // libm: float intrinsics lower to trunc, fmod, ...
	if triple != HostTriple() {
		args = append(args, "-target", triple)
	}
	return args
}

// Outside debug sessions keep single-unit layout unchanged. Switching
// linkers slowed the lock-free queue benchmark on x86-64 Linux.
func hostedLinker(triple string, opts Options, units int) string {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || (units < 2 && opts.DevUnits == nil) || triple != HostTriple() ||
		opts.TSan || opts.Sanitize || opts.Debug || len(opts.ExtraSources) != 0 {
		return ""
	}
	for _, name := range []string{"ld.lld", "ld.gold"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

// emitAndCompileUnitsParallel emits each CGU's LLVM IR in parallel and
// immediately compiles it with `clang -c` on the same worker goroutine so IR
// emission and object codegen overlap across cores.
func emitAndCompileUnitsParallel(clang, dir string, mod *ir.Module, lo llvm.Options, nCGU int, level, triple string, strip, apple bool, opts Options) ([]string, error) {
	baseArgs := []string{level, "-Wno-override-module", "-ffp-model=strict", "-fno-omit-frame-pointer", "-c"}
	baseArgs = debugSelector(baseArgs, triple, level, opts.Debug)
	if strip && !apple {
		baseArgs = append(baseArgs, "-ffunction-sections", "-fdata-sections")
	}
	if opts.TSan {
		baseArgs = append(baseArgs, "-fsanitize=thread", "-g")
	}
	if opts.Sanitize {
		baseArgs = append(baseArgs, sanitizeFlags...)
	}
	if opts.Debug {
		baseArgs = append(baseArgs, "-g", "-O0")
	}
	if triple != HostTriple() {
		baseArgs = append(baseArgs, "-target", triple)
	}

	// Ask the driver about its effective flags while the units emit.
	var cache unitCache
	var ready sync.WaitGroup
	if opts.cacheObjects() {
		ready.Add(1)
		go func() {
			defer ready.Done()
			cache = newUnitCache(opts.ObjectCache, clang, baseArgs)
		}()
	}
	var mu sync.Mutex
	var objs []string
	emit := llvm.EmitUnitsEach
	if opts.DevUnits != nil {
		emit = opts.DevUnits.EmitEach
	}
	errs := emit(mod, lo, nCGU, func(idx, total int, text string) error {
		ll := filepath.Join(dir, fmt.Sprintf("cgu_%d.ll", idx))
		obj := filepath.Join(dir, fmt.Sprintf("cgu_%d.o", idx))
		mu.Lock()
		if objs == nil {
			objs = make([]string, total)
			if opts.ObjectStats != nil {
				opts.ObjectStats.Units = total
			}
		}
		objs[idx] = obj
		mu.Unlock()
		ready.Wait()
		entry := cache.entry(text)
		if entry.restore(obj) {
			if opts.ObjectStats != nil {
				mu.Lock()
				opts.ObjectStats.Hits++
				mu.Unlock()
			}
			return nil
		}
		if err := os.WriteFile(ll, []byte(text), 0o644); err != nil {
			return err
		}
		args := make([]string, 0, len(baseArgs)+3)
		args = append(args, baseArgs...)
		args = append(args, "-o", obj, ll)
		cmd := exec.Command(clang, args...)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := stderr.String()
			if len(msg) > 4096 {
				msg = msg[:4096]
			}
			return fmt.Errorf("clang failed on unit %d: %v: %s", idx, err, msg)
		}
		entry.save(obj)
		return nil
	})
	ready.Wait()
	if len(errs) > 0 {
		return nil, fmt.Errorf("backend: %v", errs[0])
	}
	if opts.DevUnits != nil && opts.ObjectStats != nil {
		opts.ObjectStats.LLVMHits = opts.DevUnits.Hits()
	}
	return objs, nil
}

// runtimeObject is the hosted runtime compiled with flags: from the
// user's cache directory, compiled into it on a miss, or "" when no cache
// is usable (KERN_NO_RUNTIME_CACHE set, no cache directory, a failed
// compile), and the caller compiles the source with the program. The
// runtime is half of what clang does for a small program, and it changes
// only with the compiler.
//
// The key covers the source, the flags and the clang binary (its resolved
// path, size and modification time); -ffile-compilation-dir=. keeps the
// object and its fingerprint independent of the working directory so all
// projects on a host share one cached object per configuration. Under the
// key a manifest names the object and records:
//   - the fingerprint of the compile: the preprocessed source and the
//     driver's account of the job (`clang -E -v`: its version, the
//     configuration files it loaded, the -cc1 command with every option
//     they expand to). Every build takes the fingerprint again, one
//     preprocessing run, and compiles afresh when it changed. So a
//     header edited, created where it would shadow another or probed by
//     __has_include, another SDK or environment, a configuration file
//     created or edited, all compile afresh.
//   - the size and modification time of the compiler executable behind
//     any shim and of the configuration files, which a compiler upgraded
//     in place changes when the fingerprint does not.
//
// The fingerprint and the compile name a copy of the source kept under
// the key, so their paths do not vary between builds. Objects are named
// by their content and never rewritten, and the manifest is published by
// one rename, so a concurrent build sees either the old entry or the new
// one, whole.
func runtimeObject(clang string, flags []string) string {
	if os.Getenv("KERN_NO_RUNTIME_CACHE") != "" {
		return ""
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	bin, err := filepath.EvalSymlinks(clang)
	if err != nil {
		return ""
	}
	fi, err := os.Stat(bin)
	if err != nil {
		return ""
	}
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%d\x00%d\x00", bin, fi.Size(), fi.ModTime().UnixNano()) // a hash never fails a write
	for _, f := range flags {
		_, _ = fmt.Fprintf(h, "%s\x00", f)
	}
	h.Write([]byte(hosted.Source))
	dir := filepath.Join(base, "kern", "runtime")
	key := fmt.Sprintf("%x", h.Sum(nil)[:16])
	manifest, src := filepath.Join(dir, key+".deps"), filepath.Join(dir, key+".c")
	fingerprint := func() (string, string, bool) {
		cmd := exec.Command(clang, append(append([]string{}, flags...), "-E", "-v", "-o", "-", src)...)
		var out, job bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &job
		if err := cmd.Run(); err != nil {
			return "", "", false
		}
		f := sha256.New()
		f.Write(out.Bytes())
		f.Write([]byte{0})
		f.Write(job.Bytes())
		return fmt.Sprintf("%x", f.Sum(nil)), job.String(), true
	}
	if obj, want, ok := cachedObject(dir, manifest); ok {
		if got, _, ok := fingerprint(); ok && got == want {
			return obj
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	tmp, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		return ""
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	// the source copy under the key: written whole, then renamed into place
	ts := filepath.Join(tmp, "kern_rt.c")
	if err := os.WriteFile(ts, []byte(hosted.Source), 0o644); err != nil {
		return ""
	}
	if err := os.Rename(ts, src); err != nil {
		return ""
	}
	// fingerprint first: a change after it shows at the next build
	fp, job, ok := fingerprint()
	if !ok {
		return ""
	}
	driver := driverFiles(job)
	if len(driver) == 0 {
		return "" // the compiler that would run is unknown
	}
	o := filepath.Join(tmp, "kern_rt.o")
	if err := exec.Command(clang, append(append([]string{}, flags...), "-c", "-o", o, src)...).Run(); err != nil {
		return ""
	}
	code, err := os.ReadFile(o)
	if err != nil {
		return ""
	}
	name := fmt.Sprintf("%s-%x.o", key, sha256.Sum256(code))
	var m strings.Builder
	fmt.Fprintf(&m, "%s\n%s\n", name, fp)
	for _, path := range driver {
		if !filepath.IsAbs(path) {
			if abs, aerr := filepath.Abs(path); aerr == nil {
				path = abs
			}
		}
		fi, err := os.Stat(path)
		if err != nil {
			return ""
		}
		fmt.Fprintf(&m, "%d %d %s\n", fi.Size(), fi.ModTime().UnixNano(), path)
	}
	mt := filepath.Join(tmp, "kern_rt.deps")
	if err := os.WriteFile(mt, []byte(m.String()), 0o644); err != nil {
		return ""
	}
	obj := filepath.Join(dir, name)
	if err := os.Rename(o, obj); err != nil {
		return ""
	}
	if err := os.Rename(mt, manifest); err != nil {
		return ""
	}
	return obj
}

// cachedObject is the object a manifest names and the fingerprint it
// records, when the object exists and every file the manifest lists is
// unchanged.
func cachedObject(dir, manifest string) (string, string, bool) {
	data, err := os.ReadFile(manifest)
	if err != nil {
		return "", "", false
	}
	name, rest, ok := strings.Cut(string(data), "\n")
	if !ok || name == "" || strings.ContainsRune(name, filepath.Separator) {
		return "", "", false
	}
	fp, files, ok := strings.Cut(rest, "\n")
	if !ok || fp == "" {
		return "", "", false
	}
	obj := filepath.Join(dir, name)
	if _, err := os.Stat(obj); err != nil || !filesUnchanged(files) {
		return "", "", false
	}
	return obj, fp, true
}

// driverFiles are the files a driver's account of its job (`clang -v` or
// `-###`) shows the compile depends on beyond the source and headers:
// each configuration file it loaded, and the executable of the -cc1 job,
// the compiler that runs behind any shim. Empty when no -cc1 job is
// listed.
func driverFiles(job string) []string {
	var files []string
	cc1 := false
	for _, line := range strings.Split(job, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "Configuration file: "); ok {
			files = append(files, rest)
		} else if strings.HasPrefix(line, `"`) && (strings.Contains(line, `" -cc1 `) || strings.Contains(line, `" "-cc1" `)) {
			if end := strings.Index(line[1:], `"`); end > 0 {
				files = append(files, line[1:1+end])
				cc1 = true
			}
		}
	}
	if !cc1 {
		return nil
	}
	return files
}

// filesUnchanged reports whether every file of a manifest's lines ("size
// mtime path") still has the recorded size and modification time; a
// malformed line is a change.
func filesUnchanged(lines string) bool {
	for _, line := range strings.Split(strings.TrimSuffix(lines, "\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 3)
		if len(parts) != 3 {
			return false
		}
		size, err1 := strconv.ParseInt(parts[0], 10, 64)
		mtime, err2 := strconv.ParseInt(parts[1], 10, 64)
		if err1 != nil || err2 != nil {
			return false
		}
		fi, err := os.Stat(parts[2])
		if err != nil || fi.Size() != size || fi.ModTime().UnixNano() != mtime {
			return false
		}
	}
	return true
}

func programLevel(level string) string {
	if level == "release" {
		return "-O2"
	}
	return "-O0"
}

// EmitAsm emits debug assembly for the given target.
func EmitAsm(srcs []*source.File, triple string) (string, []diag.Diagnostic, error) {
	return EmitAsmWithOptions(srcs, Options{Triple: triple, Opt: "debug"})
}

// EmitAsmWithOptions follows the native build pipeline for the requested
// triple and optimization level. Assembly inspection also accepts libraries,
// so it skips the executable entry check and emits a single module.
func EmitAsmWithOptions(srcs []*source.File, opts Options) (string, []diag.Diagnostic, error) {
	_, mod, ds, err := prepare(srcs, opts, false, nil)
	if err != nil || len(ds) != 0 {
		return "", ds, err
	}
	triple := opts.Triple
	if triple == "" {
		triple = HostTriple()
	}
	text, errs := llvm.EmitWith(mod, llvm.Options{Triple: triple, Release: opts.Opt == "release"})
	if len(errs) > 0 {
		return "", nil, fmt.Errorf("backend: %v", errs[0])
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		return "", nil, ErrNoClang
	}
	dir, err := os.MkdirTemp("", "kern-asm-")
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ll := filepath.Join(dir, "prog.ll")
	asm := filepath.Join(dir, "prog.s")
	if err := os.WriteFile(ll, []byte(text), 0o644); err != nil {
		return "", nil, err
	}
	args := []string{programLevel(opts.Opt), "-Wno-override-module", "-ffp-model=strict", "-fno-omit-frame-pointer", "-S", "-o", asm, ll}
	args = debugSelector(args, triple, programLevel(opts.Opt), false)
	if triple != HostTriple() {
		args = append(args, "-target", triple)
	}
	cmd := exec.Command(clang, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", nil, fmt.Errorf("clang failed: %v: %s", err, stderr.String())
	}
	b, err := os.ReadFile(asm)
	if err != nil {
		return "", nil, err
	}
	return string(b), nil, nil
}

// buildFreestanding compiles the program, the freestanding runtime and the
// startup code for a bare-metal triple. With ld.lld on the PATH the result
// is a linked image: an ELF laid out for QEMU's virt machine on AArch64, and
// on x86-64 a Multiboot 1 image for q35 laid out by q35.ld and rewritten to
// the 32-bit ELF class with llvm-objcopy, since QEMU's Multiboot loader
// rejects a 64-bit ELF. Without ld.lld the result is an archive of the
// four objects (the program, rt.c, the startup code and f64text.c), which
// the user links with the script shipped in runtime/freestanding/src; an
// archive's members are linked only when needed, as f64text.c always is.
//
// The machine is the board file's (specs/runtime RJ1): the target's
// default, virt for AArch64 and q35 for x86-64, or the file opts.Board
// names, compiled with kern_board.h on its include path. opts.LinkerScript
// replaces the default script, and opts.HeapBytes sizes the allocator's
// arena.
func buildFreestanding(text, out, triple string, opts Options) error {
	release := opts.Opt == "release"
	clang, err := exec.LookPath("clang")
	if err != nil {
		return ErrNoClang
	}
	dir, err := os.MkdirTemp("", "kern-fs-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	start, script, board, x86 := freestanding.StartAArch64, freestanding.VirtLinkerScript, freestanding.BoardVirtC, false
	if strings.HasPrefix(triple, "x86_64") {
		start, script, board, x86 = freestanding.StartX8664, freestanding.Q35LinkerScript, freestanding.BoardQ35C, true
	}
	if opts.Board != "" {
		b, err := os.ReadFile(opts.Board)
		if err != nil {
			return fmt.Errorf("board file: %v", err)
		}
		board = string(b)
	}
	if opts.LinkerScript != "" {
		b, err := os.ReadFile(opts.LinkerScript)
		if err != nil {
			return fmt.Errorf("linker script: %v", err)
		}
		script = string(b)
	}
	if opts.Startup != "" {
		b, err := os.ReadFile(opts.Startup)
		if err != nil {
			return fmt.Errorf("start-up file: %v", err)
		}
		start = string(b)
	}
	if opts.HeapBytes != 0 && !HeapBytesValid(opts.HeapBytes) {
		return fmt.Errorf("the heap must be a positive multiple of 16 bytes, not %d", opts.HeapBytes)
	}
	files := map[string]string{"prog.ll": text, "rt.c": freestanding.RuntimeC, "kern_rt_fs.h": freestanding.Header, "kern_board.h": freestanding.BoardHeader, "board.c": board, "f64text.c": freestanding.F64TextC, "start.S": start, "image.ld": script}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	common := []string{"-target", triple, "-ffreestanding", "-nostdlib", "-fno-builtin", "-O1", "-Wno-override-module", "-ffp-model=strict", "-c"}
	if release {
		common = append(common, "-DKERN_RELEASE") // identity tags off (PLAN.md 2.2), as in a hosted release build
	}
	if opts.HeapBytes != 0 {
		common = append(common, fmt.Sprintf("-DKERN_HEAP_SIZE=%du", opts.HeapBytes))
	}
	if opts.StackBytes != 0 {
		// the start-up code's stack, in whole 16-byte units
		common = append(common, fmt.Sprintf("-DKERN_STACK_SIZE=%d", (opts.StackBytes+15)/16*16))
	}
	if !x86 {
		// the image runs with the MMU off, where every access is to Device
		// memory and must be aligned to its size: no unaligned (vector-widened)
		// loads and stores
		common = append(common, "-mstrict-align")
	}
	// f64text.c (the floating-point text entries) is linked lazily, as an
	// archive member is: only an image that calls it gets it, so the others
	// are what they were before it existed (specs/freestanding-float R7)
	var objs []string
	lazy := ""
	for _, src := range []string{"prog.ll", "rt.c", "board.c", "start.S", "f64text.c"} {
		obj := filepath.Join(dir, src+".o")
		cmd := exec.Command(clang, append(append([]string{}, common...), "-o", obj, filepath.Join(dir, src))...)
		if msg, err := cmd.CombinedOutput(); err != nil {
			if src == "board.c" && opts.Board != "" {
				return fmt.Errorf("board file %s: %v: %s", opts.Board, err, msg)
			}
			if src == "start.S" && opts.Startup != "" {
				return fmt.Errorf("start-up file %s: %v: %s", opts.Startup, err, msg)
			}
			return fmt.Errorf("clang %s: %v: %s", src, err, msg)
		}
		if src == "f64text.c" {
			lazy = obj
			continue
		}
		objs = append(objs, obj)
	}
	if lld, err := exec.LookPath("ld.lld"); err == nil {
		args := append([]string{"-nostdlib", "-static", "-T", filepath.Join(dir, "image.ld"), "-o", out}, objs...)
		args = append(args, "--start-lib", lazy, "--end-lib")
		if msg, err := exec.Command(lld, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("ld.lld: %v: %s", err, msg)
		}
		if !x86 {
			return nil
		}
		objcopy, err := exec.LookPath("llvm-objcopy")
		if err != nil {
			// clang's own toolchain directory, when the PATH lacks it
			objcopy = filepath.Join(filepath.Dir(clang), "llvm-objcopy")
			if _, err := os.Stat(objcopy); err != nil {
				return fmt.Errorf("llvm-objcopy not found: an x86-64 Multiboot image needs the 32-bit ELF class")
			}
		}
		if msg, err := exec.Command(objcopy, "-O", "elf32-i386", out).CombinedOutput(); err != nil {
			return fmt.Errorf("llvm-objcopy: %v: %s", err, msg)
		}
		return nil
	}
	ar, err := exec.LookPath("llvm-ar")
	if err != nil {
		ar = "ar"
	}
	_ = os.Remove(out)
	if msg, err := exec.Command(ar, append([]string{"rcs", out}, append(objs, lazy)...)...).CombinedOutput(); err != nil {
		return fmt.Errorf("ar: %v: %s", err, msg)
	}
	return nil
}
