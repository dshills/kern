package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func checkRawGo(src string) []diag.Diagnostic {
	prog := resolve.Resolve([]*source.File{{Name: "main.kern", Bytes: []byte(src)}})
	if len(prog.Diags) != 0 {
		return prog.Diags
	}
	return check.Check(prog)
}

// TestSelfhostRawPointerAccessParity verifies Go and selfhost checker parity
// for nested raw-pointer accesses inside unsafe (Rule 6.6 + Rule 5.4.2/5.4.4),
// while preserving ACC_CONFLICT on ordinary safe borrows, derived-access
// conflicts through raw bindings, and same-call unnamed raw arguments.
func TestSelfhostRawPointerAccessParity(t *testing.T) {
	t.Run("accepted raw nested bindings match Go and execute", func(t *testing.T) {
		const src = `module app

contract { requires "a and d address distinct live u64 values" }
func copy_one(a: RawPtr[u64], d: RawPtr[u64]) -> usize {
    unsafe {
        with b := ptr_view(a) {
            with t := ptr_edit(d) {
                t = b
                return 1usize
            }
        }
    }
}

contract { requires "a and d address distinct live u64 values" }
func sum_views(a: RawPtr[u64], d: RawPtr[u64]) -> u64 {
    unsafe {
        with b := ptr_view(a) {
            with c := ptr_view(d) {
                return b + c
            }
        }
    }
}

contract { requires "a and d address disjoint 3-element u64 ranges" }
func copy_seq(a: RawPtr[u64], d: RawPtr[u64]) {
    unsafe {
        with dst := ptr_edit_seq(d, 3usize) {
            with src := ptr_edit_seq(a, 3usize) { dst[1usize] = src[1usize] }
        }
        with dst := ptr_edit_seq(d, 3usize) {
            with s := ptr_view_seq(a, 3usize) { dst[0usize] = s[0usize] }
        }
        with s := ptr_view_seq(a, 3usize) {
            with dst := ptr_edit_seq(d, 3usize) {
                for i in 0usize..3usize { dst[i] = s[i] }
            }
        }
    }
}

contract { requires "a addresses 3 live u64s and d addresses a disjoint live u64" }
func loop_sum(a: RawPtr[u64], d: RawPtr[u64]) {
    unsafe {
        for x in ptr_view_seq(a, 3usize) {
            with t := ptr_edit(d) { t = t + x }
        }
    }
}

contract { requires "o addresses a live Option[u64] and d addresses a disjoint live u64" }
func match_raw(o: RawPtr[Option[u64]], d: RawPtr[u64]) {
    unsafe {
        match ptr_view(o) {
            Some(v) => { with t := ptr_edit(d) { t = v } }
            None => {}
        }
    }
}

func main() {
    a := Vec[u64].new(); a.push(42u64)
    d := Vec[u64].new(); d.push(0u64)
    n := copy_one(a.ptr_at(0usize), d.ptr_at(0usize))
    s := sum_views(a.ptr_at(0usize), d.ptr_at(0usize))
    vsrc := Vec[u64].new()
    vsrc.push(10u64); vsrc.push(20u64); vsrc.push(30u64)
    vdst := Vec[u64].new()
    vdst.resize(3usize, 0u64)
    copy_seq(vsrc.ptr_at(0usize), vdst.ptr_at(0usize))
    acc := Vec[u64].new(); acc.push(0u64)
    loop_sum(vdst.ptr_at(0usize), acc.ptr_at(0usize))
    opt := Vec[Option[u64]].new(); opt.push(Some(7u64))
    res := Vec[u64].new(); res.push(0u64)
    match_raw(opt.ptr_at(0usize), res.ptr_at(0usize))
    print_u64(u64(n) + s + acc.get(0usize) + res.get(0usize))
    println()
}
`
		if ds := checkRawGo(src); len(ds) != 0 {
			t.Fatalf("Go check rejected valid raw-pointer program: %+v", ds)
		}
		dir, write, run := selfhostJSONProject(t)
		write("main.kern", src)
		run(0, new(any), "check", "main.kern")
		// 1 + (42 + 42) + (10 + 20 + 30) + 7 = 152
		for _, optLevel := range []string{"debug", "release"} {
			for _, engine := range []string{"interp", "native"} {
				got := string(sourceCommand(t, dir, nil, 0, "run", "--engine="+engine, "--opt="+optLevel, "main.kern"))
				if got != "152\n" {
					t.Fatalf("%s/%s: got %q, want %q", engine, optLevel, got, "152\n")
				}
			}
		}
	})

	rejectCases := []struct {
		name string
		src  string
		code diag.Code
		rule string
	}{
		{
			name: "ordinary safe Vec borrow conflict",
			src: `module app
func main() {
    v := Vec[u64].new()
    v.push(1u64)
    with b := v.as_view() {
        with t := v.as_edit() {
            t[0usize] = b[0usize]
        }
    }
}
`,
			code: "ACC_CONFLICT",
			rule: "5.4.4",
		},
		{
			name: "ordinary safe helper borrow conflict",
			src: `module app
func view_of(x: view[u64]) -> view[u64] { return x }
func edit_of(x: edit[u64]) -> edit[u64] { return x }
func main() {
    x := 1u64
    with b := view_of(x) {
        with t := edit_of(x) {
            t = b
        }
    }
}
`,
			code: "ACC_CONFLICT",
			rule: "5.4.4",
		},
		{
			name: "ordinary safe overlapping slice borrow conflict",
			src: `module app
func main() {
    var xs: [4]u64 = [1u64, 2u64, 3u64, 4u64]
    with b := xs[0usize:2usize] {
        with t := xs[1usize:3usize] {
            t[0usize] = b[0usize]
        }
    }
}
`,
			code: "ACC_CONFLICT",
			rule: "5.4.4",
		},
		{
			name: "derived borrow freezes its raw binding",
			src: `module app
func edit_of(x: edit[u64]) -> edit[u64] { return x }
contract { requires "a and d address distinct live u64 values" }
func f(a: RawPtr[u64], d: RawPtr[u64]) {
    unsafe {
        with b := ptr_view(a) {
            with t := ptr_edit(d) {
                with u := edit_of(t) {
                    t = b
                    u = 1u64
                }
            }
        }
    }
}
`,
			code: "ACC_CONFLICT",
			rule: "5.4.4",
		},
		{
			name: "same raw binding passed to conflicting params",
			src: `module app
func both(x: view[u64], y: edit[u64]) {}
contract { requires "d addresses a live u64 value" }
func f(d: RawPtr[u64]) {
    unsafe {
        with t := ptr_edit(d) { both(t, t) }
    }
}
`,
			code: "ACC_CONFLICT",
			rule: "5.4.4",
		},
		{
			name: "same-call unnamed raw pointer arguments still conflict",
			src: `module app
func both(x: view[u64], y: edit[u64]) {}
contract { requires "a and d address distinct live u64 values" }
func f(a: RawPtr[u64], d: RawPtr[u64]) {
    unsafe { both(ptr_view(a), ptr_edit(d)) }
}
`,
			code: "ACC_CONFLICT",
			rule: "5.4.4",
		},
		{
			name: "writing through ptr_view binding stays immutable",
			src: `module app
contract { requires "a and d address distinct live u64 values" }
func f(a: RawPtr[u64], d: RawPtr[u64]) {
    unsafe {
        with b := ptr_view(a) {
            with t := ptr_edit(d) {
                b = t
            }
        }
    }
}
`,
			code: "ASSIGN_IMMUTABLE",
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			goDiags := checkRawGo(tc.src)
			_, write, run := selfhostJSONProject(t)
			write("main.kern", tc.src)
			shDiags := run(2, new(any), "check", "main.kern")
			if len(goDiags) != 1 || goDiags[0].Code != tc.code {
				t.Fatalf("Go check: want 1 %s, got %+v", tc.code, goDiags)
			}
			if len(shDiags) != 1 || shDiags[0].Code != tc.code {
				t.Fatalf("selfhost check: want 1 %s, got %+v", tc.code, shDiags)
			}
			if tc.rule != "" && (goDiags[0].Rule != tc.rule || shDiags[0].Rule != tc.rule) {
				t.Fatalf("rule mismatch: Go=%q selfhost=%q want=%q", goDiags[0].Rule, shDiags[0].Rule, tc.rule)
			}
		})
	}
}
