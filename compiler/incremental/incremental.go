// Package incremental implements cached, per-module checking (PLAN.md 4.1):
// a module's cache entry is keyed by its source, the interface files of
// its imports, the target, the build configuration, the compiler version
// and the schema version, so any change invalidates the entry and, through
// the interface hashes, its dependents. Incremental and full `check`
// produce identical diagnostics.
package incremental

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/iface"
	"github.com/dshills/kern/compiler/parser"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// CompilerVersion is the cache format version included in every cache key.
// Each key also includes compilerIdentity(), which hashes build metadata
// and the running compiler binary so any compiler upgrade or rebuild
// invalidates stale cache entries automatically.
const CompilerVersion = "kern-0.5"

// Config is the build configuration the key covers (PLAN.md §0).
type Config struct {
	Target string
	Opt    string
	Env    string
}

// Stats reports what a Check did.
type Stats struct {
	Initializers []string          // sorted const and thread_local edits
	Functions    []string          // sorted body edits, excluding location-only refreshes
	Modules      int               // modules in the request
	Hits         int               // modules served from the cache
	Rechecked    []string          // modules (re)checked in this run, sorted
	Ifaces       map[string]string // interface hash per module after this run
}

type entry struct {
	Key   string            `json:"key"`
	Iface string            `json:"iface"` // hash of the module's interface file
	Diags []diag.Diagnostic `json:"diags"`
}

type module struct {
	name    string
	files   []*source.File
	imports []string
	srcHash string
	main    bool
	// program is a hash of every module's source when one of them declares
	// a thread_local, and "" otherwise. What a body does to the variable
	// decides conflicts in its callers, and a callback leads from an
	// imported module back to its importer, so the interfaces of the
	// imports are not enough (compiler/check/call_globals.go).
	program string
}

// Check checks srcs through the cache at dir (created on demand) and
// returns the same diagnostics a full check returns. Modules are taken in
// dependency order: a module whose key (its source, its imports'
// interface hashes, the configuration and the embedded library) has an
// entry is served from it, and any other is checked alone against the
// resolved program and stored, so an edit re-checks the edited module and
// the dependents whose imports' interfaces changed, not the whole program.
// When every module hits, nothing is resolved.
func Check(dir string, srcs []*source.File, cfg Config) ([]diag.Diagnostic, Stats, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, Stats{}, err
	}
	mods, parseDiags := group(srcs, nil)
	if len(parseDiags) > 0 {
		// parse errors are reported by the full path; they are not cached
		return fullForTarget(srcs, cfg.Target), Stats{Modules: len(mods), Rechecked: names(mods)}, nil
	}
	st := Stats{Modules: len(mods)}
	order, ok := depOrder(mods)
	if !ok {
		// No usable dependency order: rely on the full check.
		st.Rechecked = names(mods)
		return fullForTarget(srcs, cfg.Target), st, nil
	}
	// the keys from the stored interface hashes: when every module hits,
	// the stored diagnostics are the answer
	stored := map[string]string{}
	var out []diag.Diagnostic
	allHit := true
	for _, m := range order {
		k, ok := m.keyWith(cfg, stored, compilerID())
		e, err := load(dir, k)
		if !ok || err != nil {
			allHit = false
			break
		}
		stored[m.name] = e.Iface
		out = append(out, e.Diags...)
	}
	if allHit {
		st.Hits = len(mods)
		st.Ifaces = stored
		diag.Sort(out)
		if out == nil {
			out = []diag.Diagnostic{}
		}
		return out, st, nil
	}
	prog := resolve.ResolveForTarget(srcs, false, cfg.Target)
	if ds := prog.Diags; len(ds) > 0 {
		// a request with resolution errors is not cached: the check phase
		// did not run, so no per-module result would be complete
		diag.Sort(ds)
		st.Rechecked = names(mods)
		return ds, st, nil
	}
	return checkResolved(prog, order, cfg, compilerID(), func(name, key string) *entry {
		e, _ := load(dir, key)
		return e
	}, func(name string, e *entry) error {
		return store(dir, e)
	})
}

// checkResolved is the common path after resolution for both disk caches
// and live sessions. A module is checked only after its imports' new
// interface hashes are known.
func checkResolved(prog *resolve.Program, order []*module, cfg Config, compiler string,
	lookup func(name, key string) *entry, save func(name string, e *entry) error,
) ([]diag.Diagnostic, Stats, error) {
	st := Stats{Modules: len(order)}
	srcBytes := map[string][]byte{}
	for _, m := range order {
		for _, f := range m.files {
			srcBytes[f.Name] = f.Bytes
		}
	}
	// the interface hash also records whether the module had diagnostics:
	// a full check does not report dependents of a module that failed to
	// resolve, so dependents must be re-keyed when that state changes
	ifaceHash := map[string]string{}
	var out []diag.Diagnostic
	var checker *check.Modules
	for _, m := range order {
		k, _ := m.keyWith(cfg, ifaceHash, compiler)
		if e := lookup(m.name, k); e != nil {
			st.Hits++
			ifaceHash[m.name] = e.Iface
			out = append(out, e.Diags...)
			continue
		}
		name := m.name
		if checker == nil {
			checker = check.NewModules(prog)
		}
		mds := checker.Check(func(n string) bool { return n == name })
		if mds == nil {
			mds = []diag.Diagnostic{}
		}
		rm := prog.Modules[m.name]
		if rm == nil {
			return nil, st, fmt.Errorf("incremental: module %s did not resolve", m.name)
		}
		h := sha256.New()
		h.Write(iface.CheckInterfaceForTarget(rm, srcBytes, cfg.Target))
		_, _ = fmt.Fprintf(h, "\nerrors=%v\n", len(mds) > 0)
		// An importer can infer a type returned by this module from one
		// of its own imports. Its printed name may stay constant while
		// its ownership rules change (e.g. a new nocopy marker). Pass
		// the imported interface hashes through to indirect consumers.
		m.writeImports(h, ifaceHash)
		ifaceHash[m.name] = hex.EncodeToString(h.Sum(nil))
		if err := save(m.name, &entry{Key: k, Iface: ifaceHash[m.name], Diags: mds}); err != nil {
			return nil, st, err
		}
		st.Rechecked = append(st.Rechecked, m.name)
		out = append(out, mds...)
	}
	sort.Strings(st.Rechecked)
	st.Ifaces = ifaceHash
	diag.Sort(out)
	if out == nil {
		out = []diag.Diagnostic{}
	}
	return out, st, nil
}

// libraryHash covers the embedded prelude and std modules, so that a
// change to them re-keys every entry even when CompilerVersion is not
// bumped.
var libraryHash = func() string {
	h := sha256.New()
	for _, name := range append([]string{"core"}, resolve.StdModules...) {
		src, _ := resolve.StdSource(name)
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", name, len(src))
		h.Write(src)
	}
	return hex.EncodeToString(h.Sum(nil))
}()

var (
	compilerIDOnce sync.Once
	compilerIDVal  string
	// compilerID returns the running compiler's fingerprint; tests may swap it
	// to verify invalidation across compiler upgrades.
	compilerID = defaultCompilerID
)

func defaultCompilerID() string {
	compilerIDOnce.Do(func() {
		bi, ok := debug.ReadBuildInfo()
		exe, _ := os.Executable()
		compilerIDVal = computeCompilerID(bi, ok, exe)
	})
	return compilerIDVal
}

// computeCompilerID hashes build metadata and, when readable, the running
// executable's bytes so that any compiler upgrade or local rebuild re-keys
// every cache entry without requiring a manual version bump.
func computeCompilerID(bi *debug.BuildInfo, ok bool, exePath string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "fmt=%s\x00", CompilerVersion)
	if ok && bi != nil {
		_, _ = fmt.Fprintf(h, "go=%s\x00mod=%s\x00", bi.GoVersion, bi.Main.Version)
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision", "vcs.time", "vcs.modified":
				_, _ = fmt.Fprintf(h, "%s=%s\x00", s.Key, s.Value)
			}
		}
	}
	if exePath != "" {
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
			exePath = resolved
		}
		if f, err := os.Open(exePath); err == nil {
			_, _ = h.Write([]byte("exe="))
			_, _ = io.Copy(h, f)
			_ = f.Close()
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// keyWith is the module's cache key given its imports' interface hashes;
// false when one of them is not known. Imports of the embedded library are
// covered by libraryHash.
func (m *module) keyWith(cfg Config, ifaces map[string]string, compiler string) (string, bool) {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s|%s|%s|%s|%s|%s|%s|%s|%s|%v|", CompilerVersion, compiler, diag.SchemaVersion, iface.Version, libraryHash, cfg.Target, cfg.Opt, cfg.Env, m.srcHash, m.main)
	_, _ = fmt.Fprintf(h, "program=%s|", m.program)
	if !m.writeImports(h, ifaces) {
		return "", false
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

func (m *module) writeImports(h io.Writer, ifaces map[string]string) bool {
	for _, imp := range m.imports {
		if isLibrary(imp) {
			continue
		}
		ih, ok := ifaces[imp]
		if !ok {
			return false
		}
		_, _ = fmt.Fprintf(h, "%s=%s|", imp, ih)
	}
	return true
}

func isLibrary(imp string) bool { return strings.HasPrefix(imp, "std/") }

// depOrder lists the modules with every module after the request modules
// it imports; false on a cycle or an import that is neither a request
// module nor a library module, or when a file name is ambiguous.
func depOrder(mods []*module) ([]*module, bool) {
	byName := map[string]*module{}
	for _, m := range mods {
		// Group sorted these by name. Two buffers with one display
		// name are ambiguous to the AST and interface lookups, so the
		// dependency graph cannot safely drive cached checking.
		for i := 1; i < len(m.files); i++ {
			if m.files[i-1].Name == m.files[i].Name {
				return nil, false
			}
		}
		byName[m.name] = m
	}
	var order []*module
	state := map[string]int{} // 1 visiting, 2 done
	var visit func(m *module) bool
	visit = func(m *module) bool {
		switch state[m.name] {
		case 1:
			return false
		case 2:
			return true
		}
		state[m.name] = 1
		for _, imp := range m.imports {
			if isLibrary(imp) {
				continue
			}
			im := byName[imp]
			if im == nil || !visit(im) {
				return false
			}
		}
		state[m.name] = 2
		order = append(order, m)
		return true
	}
	for _, m := range mods {
		if !visit(m) {
			return nil, false
		}
	}
	return order, true
}

// full is the uncached path.
func full(srcs []*source.File) []diag.Diagnostic { return fullForTarget(srcs, "") }

func fullForTarget(srcs []*source.File, triple string) []diag.Diagnostic {
	prog := resolve.ResolveForTarget(srcs, false, triple)
	if len(prog.Diags) > 0 {
		diag.Sort(prog.Diags)
		return prog.Diags
	}
	ds := check.Check(prog)
	diag.Sort(ds)
	if ds == nil {
		ds = []diag.Diagnostic{}
	}
	return ds
}

// group parses the request files into modules (by module name) with their
// import lists and source hashes. Where resolution already ran, use its
// ASTs so that a cache miss never needs a second parse for grouping.
func group(srcs []*source.File, parsed map[string]*ast.File) ([]*module, []diag.Diagnostic) {
	byName := map[string]*module{}
	threadLocal := false
	var order []string
	var pds []diag.Diagnostic
	for _, f := range srcs {
		af := parsed[f.Name]
		if af == nil {
			var ds []diag.Diagnostic
			af, ds = parser.Parse(f)
			if len(ds) > 0 {
				pds = append(pds, ds...)
				continue
			}
		}
		m := byName[af.Module]
		if m == nil {
			m = &module{name: af.Module}
			byName[af.Module] = m
			order = append(order, af.Module)
		}
		m.files = append(m.files, f)
		for _, imp := range af.Imports {
			name := imp.Path
			if !isLibrary(name) {
				if i := strings.LastIndex(name, "/"); i >= 0 {
					name = name[i+1:]
				}
			}
			m.imports = append(m.imports, name)
		}
		for _, d := range af.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				m.main = m.main || d.Name == "main"
			case *ast.GlobalDecl:
				threadLocal = true
			}
		}
	}
	var out []*module
	for _, n := range order {
		m := byName[n]
		sort.Strings(m.imports)
		m.imports = uniq(m.imports)
		sort.Slice(m.files, func(i, j int) bool { return m.files[i].Name < m.files[j].Name })
		m.srcHash = hashFiles(m.files)
		out = append(out, m)
	}
	if threadLocal {
		program := hashFiles(slices.SortedFunc(slices.Values(srcs), func(a, b *source.File) int { return strings.Compare(a.Name, b.Name) }))
		for _, m := range out {
			m.program = program
		}
	}
	return out, pds
}

func hashFiles(files []*source.File) string {
	h := sha256.New()
	for _, f := range files {
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", f.Name, len(f.Bytes))
		h.Write(f.Bytes)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func names(mods []*module) []string {
	var out []string
	for _, m := range mods {
		out = append(out, m.name)
	}
	sort.Strings(out)
	return out
}

func uniq(xs []string) []string {
	var out []string
	for i, x := range xs {
		if i == 0 || x != xs[i-1] {
			out = append(out, x)
		}
	}
	return out
}

func load(dir, key string) (*entry, error) {
	b, err := os.ReadFile(filepath.Join(dir, key+".json"))
	if err != nil {
		return nil, err
	}
	var e entry
	if err := json.Unmarshal(b, &e); err != nil || e.Key != key {
		return nil, fmt.Errorf("corrupt cache entry %s", key)
	}
	return &e, nil
}

func store(dir string, e *entry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, e.Key+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, e.Key+".json")); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
