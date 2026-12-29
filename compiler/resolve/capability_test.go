package resolve_test

import (
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

func resolveCodes(files map[string]string) []diag.Code {
	var srcs []*source.File
	for name, body := range files {
		srcs = append(srcs, &source.File{Name: name, Bytes: []byte(body)})
	}
	prog := resolve.Resolve(srcs)
	var out []diag.Code
	for _, d := range prog.Diags {
		out = append(out, d.Code)
	}
	return out
}

func hasCode(codes []diag.Code, want diag.Code) bool {
	for _, c := range codes {
		if c == want {
			return true
		}
	}
	return false
}

func TestCapabilityDiagnostics(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  diag.Code
	}{
		{
			name: "missing_capability",
			files: map[string]string{"m.kern": `module m
interface C { func get(view self) -> u64 }
capability c: C
func f() -> u64 needs { c } { return c.get() }
func main() -> i32 { x := f(); return i32(x) }
`},
			want: "CAP_MISSING",
		},
		{
			name: "wrong_provider_type",
			files: map[string]string{"m.kern": `module m
interface C { func get(view self) -> u64 }
struct Bad { x: u64 }
capability c: C
func main() -> i32 {
    b := Bad { x: 1u64 }
    provide { c = b } { }
    return 0i32
}
`},
			want: "CONSTRAINT_UNSATISFIED",
		},
		{
			name: "readonly_for_edit_capability",
			files: map[string]string{"m.kern": `module m
interface Store { func put(edit self, v: u64) }
struct Mem { x: u64 }
impl Store for Mem { func put(edit self, v: u64) { self.x = v } }
capability store: edit Store
func bad(ro: view[Mem]) {
    provide { store = ro } { }
}
`},
			want: "ACC_PERMISSION_ESCALATION",
		},
		{
			name: "private_capability_across_module",
			files: map[string]string{
				"main.kern": `module main
import "dep"
func f() needs { dep.secret } { }
`,
				"dep/d.kern": `module dep
interface I { func go(view self) }
capability secret: I
`,
			},
			want: "NAME_PRIVATE",
		},
		{
			name: "duplicate_needs",
			files: map[string]string{"m.kern": `module m
interface C { func get(view self) -> u64 }
capability c: C
func f() needs { c, c } { }
`},
			want: "NAME_DUPLICATE",
		},
		{
			name: "duplicate_provide",
			files: map[string]string{"m.kern": `module m
interface C { func get(view self) -> u64 }
struct S { }
impl C for S { func get(view self) -> u64 { return 0u64 } }
capability c: C
func main() -> i32 {
    s := S { }
    provide { c = s, c = s } { }
    return 0i32
}
`},
			want: "NAME_DUPLICATE",
		},
		{
			name: "cap_func_as_value_rejected",
			files: map[string]string{"m.kern": `module m
interface C { func get(view self) -> u64 }
capability c: C
func f() -> u64 needs { c } { return c.get() }
func call_it(fn: func() -> u64) -> u64 { return fn() }
func main() -> i32 { x := call_it(f); return i32(x) }
`},
			want: "TYPE_MISMATCH",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveCodes(tc.files)
			if !hasCode(got, tc.want) {
				t.Fatalf("%s: got codes %v, want %s", tc.name, got, tc.want)
			}
		})
	}
}
