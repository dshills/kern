package analysis

import (
	"fmt"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
)

// capFD represents descriptor operations (read/write/close/seek/fstat) that
// are permitted when a module has either "io" or "fs".
const capFD = "io|fs"

// CheckCapabilities enforces a manifest's "caps" policy across all user
// modules in prog and mod (which should be lowered at debug so no library
// function is inlined away). entryFiles maps entry file names to true so
// imported modules can match the "dependencies" policy key.
func CheckCapabilities(prog *resolve.Program, mod *ir.Module, entryFiles map[string]bool, m *project.Manifest) []diag.Diagnostic {
	if m == nil || m.Caps == nil || prog == nil || mod == nil {
		return nil
	}
	fileMod := map[string]string{}
	modIsEntry := map[string]bool{}
	for _, rm := range prog.Modules {
		if rm.Std {
			continue
		}
		for _, f := range rm.Files {
			fileMod[f.Name] = rm.Name
			if entryFiles[f.Name] {
				modIsEntry[rm.Name] = true
			}
		}
	}
	anyRestricted := false
	for modName := range modIsEntry {
		if _, restricted := m.AllowedCaps(modName, true); restricted {
			anyRestricted = true
			break
		}
	}
	if !anyRestricted {
		for _, modName := range fileMod {
			if _, restricted := m.AllowedCaps(modName, modIsEntry[modName]); restricted {
				anyRestricted = true
				break
			}
		}
	}
	if !anyRestricted {
		return nil
	}

	type diagKey struct {
		file       string
		start, end int
		cap        string
	}
	seen := map[diagKey]bool{}
	var ds []diag.Diagnostic
	emit := func(file string, pos ast.Pos, modName, capName, detail string) {
		k := diagKey{file: file, start: pos.Start, end: pos.End, cap: capName}
		if seen[k] {
			return
		}
		seen[k] = true
		msg := fmt.Sprintf("module %q uses capability %q", modName, capName)
		if detail != "" {
			msg += " " + detail
		}
		msg += ", which kern.mod does not permit"
		ds = append(ds, diag.New("CAP_DENIED", file, diag.Span{Start: pos.Start, End: pos.End}, "%s", msg))
	}

	// Track reported unsafe-block spans per file so prog.UnsafeUses inside an
	// already-reported unsafe block do not produce duplicate diagnostics.
	unsafeBlocks := map[string][]ast.Pos{}

	// 1. AST checks for unsafe blocks and extern declarations (catches unused
	// functions and uninstantiated generics as well).
	for _, rm := range prog.Modules {
		if rm.Std {
			continue
		}
		allowed, restricted := m.AllowedCaps(rm.Name, modIsEntry[rm.Name])
		if !restricted {
			continue
		}
		for _, f := range rm.Files {
			ast.Walk(f, func(n any) bool {
				switch node := n.(type) {
				case *ast.Unsafe:
					if !allowed["unsafe"] {
						unsafeBlocks[f.Name] = append(unsafeBlocks[f.Name], node.Pos)
						emit(f.Name, node.Pos, rm.Name, "unsafe", "(unsafe block)")
					}
				case *ast.FuncDecl:
					if node.Extern != "" && !allowed["ffi"] {
						emit(f.Name, node.Pos, rm.Name, "ffi", fmt.Sprintf("(extern %q %s)", node.Extern, node.Name))
					}
				}
				return false
			})
		}
	}

	for _, u := range prog.UnsafeUses {
		modName, ok := fileMod[u.File]
		if !ok {
			continue
		}
		allowed, restricted := m.AllowedCaps(modName, modIsEntry[modName])
		if !restricted {
			continue
		}
		if u.Foreign {
			if !allowed["ffi"] {
				emit(u.File, u.Pos, modName, "ffi", "(foreign call)")
			}
			continue
		}
		if !allowed["unsafe"] {
			insideBlock := false
			for _, blk := range unsafeBlocks[u.File] {
				if u.Pos.Start >= blk.Start && u.Pos.End <= blk.End {
					insideBlock = true
					break
				}
			}
			if !insideBlock {
				emit(u.File, u.Pos, modName, "unsafe", "(unsafe operation)")
			}
		}
	}

	// 2. Transitive host-capability propagation over the IR call graph.
	reach := map[*ir.Func]map[string]bool{}
	for _, f := range mod.Funcs {
		caps := map[string]bool{}
		if f.Extern != "" {
			caps["ffi"] = true
		}
		srcName := sourceName(f.Name)
		if f.Library {
			switch srcName {
			case "io.read_stdin", "io.write_stdout", "io.write_stderr":
				caps["io"] = true
			case "process.gather", "process.gather_timed":
				caps["process"] = true
			}
		}
		suppressThreads := f.Library && (srcName == "process.gather" || srcName == "process.gather_timed")
		suppressEnv := f.Library && strings.HasPrefix(srcName, "Command.")
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				if c, ok := in.(*ir.Call); ok && c.Intrinsic != "" {
					if capName := intrinsicCap(c.Intrinsic, f.Library); capName != "" {
						if (capName == "threads" && suppressThreads) || (capName == "env" && suppressEnv) {
							continue
						}
						caps[capName] = true
					}
				}
				if a, ok := in.(*ir.AccessEnd); ok && a.Release != "" {
					if capName := intrinsicCap(a.Release, f.Library); capName != "" {
						if (capName == "threads" && suppressThreads) || (capName == "env" && suppressEnv) {
							continue
						}
						caps[capName] = true
					}
				}
			}
		}
		reach[f] = caps
	}

	// Collect call-graph edges (calls, function refs, release hooks, destructors).
	edges := map[*ir.Func][]*ir.Func{}
	for _, f := range mod.Funcs {
		var out []*ir.Func
		for _, b := range f.Blocks {
			for _, in := range b.Instrs {
				if g := calleeOf(mod, in); g != nil {
					out = append(out, g)
				}
				if a, ok := in.(*ir.AccessEnd); ok && a.Release != "" {
					if g := mod.Func(a.Release); g != nil {
						out = append(out, g)
					}
				}
				if d, ok := in.(*ir.Drop); ok {
					out = append(out, destructorsOf(mod, d.Type)...)
				}
			}
		}
		edges[f] = out
	}

	for changed := true; changed; {
		changed = false
		for _, f := range mod.Funcs {
			srcName := sourceName(f.Name)
			suppressThreads := f.Library && (srcName == "process.gather" || srcName == "process.gather_timed")
			suppressEnv := f.Library && strings.HasPrefix(srcName, "Command.")
			for _, g := range edges[f] {
				for capName := range reach[g] {
					if (capName == "threads" && suppressThreads) || (capName == "env" && suppressEnv) {
						continue
					}
					if capName == "unsafe" {
						// Safe abstractions in other modules (e.g., stdlib or
						// explicitly audited modules granted "unsafe") do not
						// force callers to hold "unsafe".
						continue
					}
					if !reach[f][capName] {
						reach[f][capName] = true
						changed = true
					}
				}
			}
		}
	}

	// 3. Report violations at every instruction in restricted user modules.
	for _, f := range mod.Funcs {
		if f.Library || f.Intrinsic {
			continue
		}
		modName, ok := fileMod[f.File]
		if !ok {
			continue
		}
		allowed, restricted := m.AllowedCaps(modName, modIsEntry[modName])
		if !restricted {
			continue
		}
		for _, b := range f.Blocks {
			file := b.FileIn(f)
			for _, in := range b.Instrs {
				req := map[string]bool{}
				if c, ok := in.(*ir.Call); ok && c.Intrinsic != "" {
					if capName := intrinsicCap(c.Intrinsic, false); capName != "" {
						req[capName] = true
					}
				}
				if g := calleeOf(mod, in); g != nil {
					for capName := range reach[g] {
						if capName != "unsafe" {
							req[capName] = true
						}
					}
				}
				if a, ok := in.(*ir.AccessEnd); ok && a.Release != "" {
					if capName := intrinsicCap(a.Release, false); capName != "" {
						req[capName] = true
					}
					if g := mod.Func(a.Release); g != nil {
						for capName := range reach[g] {
							if capName != "unsafe" {
								req[capName] = true
							}
						}
					}
				}
				if d, ok := in.(*ir.Drop); ok {
					for _, g := range destructorsOf(mod, d.Type) {
						for capName := range reach[g] {
							if capName != "unsafe" {
								req[capName] = true
							}
						}
					}
				}
				if len(req) == 0 {
					continue
				}
				pos := posOf(in)
				if pos == (ast.Pos{}) {
					pos = f.Pos
				}
				opName := nameOf(in)
				// Report deterministic sorted capabilities; suppress generic
				// capFD when "fs" or "io" is already demanded by the same site.
				ordered := sortedKeys(req)
				for _, capName := range ordered {
					if capName == capFD {
						if allowed["io"] || allowed["fs"] {
							continue
						}
						if req["fs"] || req["io"] {
							continue
						}
						emit(file, pos, modName, "io", fmt.Sprintf("(via `%s`)", opName))
						continue
					}
					if !allowed[capName] {
						emit(file, pos, modName, capName, fmt.Sprintf("(via `%s`)", opName))
					}
				}
			}
		}
	}

	diag.Sort(ds)
	return ds
}

// intrinsicCap classifies a runtime intrinsic into its host capability, or ""
// when the intrinsic requires no special capability. When inLibrary is true,
// low-level unsafe intrinsics inside stdlib implementations are not attributed
// as "unsafe" to callers.
func intrinsicCap(name string, inLibrary bool) string {
	switch name {
	case "print_u64", "print_i64", "print_bool", "print_str", "println", "eprint_str",
		"io_flush_stdout", "io_is_terminal":
		return "io"
	case "io_read", "io_read_timeout", "io_write", "io_close", "io_seek", "io_fstat":
		return capFD
	case "io_open", "io_remove", "io_mkdir", "io_rmdir", "io_kind", "io_list",
		"io_temp", "io_stat", "io_rename", "io_link", "io_symlink", "io_chmod",
		"io_readlink", "io_realpath", "io_getcwd", "io_sync", "io_set_len",
		"io_flock", "io_lock_range":
		return "fs"
	case "io_argc", "io_arg", "proc_env_count", "proc_env_at":
		return "env"
	case "proc_spawn", "proc_pid", "proc_wait", "proc_signal", "proc_release",
		"proc_flush_inherited", "proc_close", "proc_read", "proc_write", "exit":
		return "process"
	case "thread.spawn", "scope.spawn", "thread.scope", "yield_now",
		"park", "park_ns", "unpark_one", "unpark_all":
		return "threads"
	case "now_ns", "time_sleep_ns", "time_wall_ns":
		return "clock"
	case "rand_fill":
		return "rand"
	case "mem_page_size", "mem_map", "mem_unmap", "mem_map_file", "mem_sync":
		return "mem"
	}
	if strings.HasPrefix(name, "net_") {
		return "net"
	}
	if strings.HasPrefix(name, "signal_") {
		return "signal"
	}
	if !inLibrary && unsafeIntrinsic(name) {
		return "unsafe"
	}
	return ""
}
