package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/edit"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/source"
)

// Parameter modes are known even if a later expression fails to type
// check. Both fixes should be usable in one edit of the original source.
func TestSelfhostParameterRecovery(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const src = "module app\nfunc f(xs: Vec[u8]) -> u8 { return 1u32 }\n"
	const file = "main.kern"
	write(file, src)
	files := []string{file}
	pr := project.Load(dir, files)
	ref := checkFiles(pr.Files)
	got := run(2, &diag.CheckResult{}, "check", file)
	if len(got) != 2 || len(ref) != 2 || got[0].Code != "PARAM_OWN_REQUIRED" || got[1].Code != "TYPE_MISMATCH" {
		t.Fatalf("expected two diagnostics, Go %+v, Kern %+v", ref, got)
	}
	var ops []diag.StructuredEditOp
	for i, d := range got {
		if d.Code != ref[i].Code || d.Span != ref[i].Span || d.Fix == nil || len(d.Fix.Ops) != 1 || fixText(d.Fix) != fixText(ref[i].Fix) {
			t.Fatalf("diagnostic %d: Go %+v, Kern %+v", i, ref[i], d)
		}
		ops = append(ops, d.Fix.Ops[0])
	}
	changed, fail := edit.Apply(pr.Files, ops)
	if fail != nil || string(changed[file]) != "module app\nfunc f(xs: own Vec[u8]) -> u8 { return 1u8 }\n" {
		t.Fatalf("combined fixes: %s, %v", changed[file], fail)
	}
	verifyNativeEdits(t, dir, files, ops, changed)
	write(file, string(changed[file]))
	run(0, &diag.CheckResult{}, "check", file)
}

// An arity diagnostic should not hide an independent error in a supplied
// argument. Only complete constructors contribute a union type to the caller.
func TestSelfhostCallRecovery(t *testing.T) {
	const prefix = `module app
union Pair { Both(u8, u8) }
union Bag[T] { Stuff(T, T) }
func add(a: u8, b: u8) -> u8 { return a + b }
func first[T: Copy](a: T, b: T) -> T { return a }
func f() -> `
	for _, tc := range []struct {
		name, result, call string
		mismatches         []string
	}{
		{"missing field", "Pair", "Both(false)", []string{"false"}},
		{"wrong outer type", "bool", "Pair.Both(1u8)", nil},
		{"extra field", "bool", "Both(false, true, 3u8)", []string{"false", "true"}},
		{"contextual union", "Bag[u8]", "Bag.Stuff(false)", []string{"false"}},
		{"qualified union", "bool", "Bag[u8].Stuff(false)", []string{"false"}},
		{"inferred union", "bool", "Stuff(1u8, true, 0u8)", []string{"true"}},
		{"prelude", "Result[(), u8]", "Err(false, true)", []string{"false"}},
		{"nested call", "u8", "add(add(false, 1u8))", []string{"false"}},
		{"extra argument", "u8", "add(1u8, 2u8, false + true)", []string{"false + true"}},
		{"generic", "u8", "first(false)", []string{"false"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			head := prefix + tc.result + " { return "
			src := head + tc.call + " }\n"
			want := []flowFinding{{"CALL_ARITY", diag.Span{Start: len(head), End: len(head) + len(tc.call)}}}
			for _, token := range tc.mismatches {
				at := len(head) + strings.Index(tc.call, token)
				want = append(want, flowFinding{"TYPE_MISMATCH", diag.Span{Start: at, End: at + len(token)}})
			}
			checkFlowFindings(t, src, want)
		})
	}
	checkFlowFindings(t, prefix+"Bag[u8] { return Bag.Stuff(1, 2) }\n", nil)
}

func TestSelfhostVariantContext(t *testing.T) {
	const prefix = "module app\nunion List[T] { Empty; Item(T) }\n"
	// The missing type argument is independent of the known mismatch
	// between the union and bool. Check returns and argument positions.
	for _, expr := range []string{"Err(false)", "Result.Err(1u8)", "None", "Option.None()", "List.Empty", "Empty()"} {
		for _, use := range []string{"func f() -> bool { return ", "func f() { print_bool("} {
			end := " }\n"
			if strings.HasSuffix(use, "(") {
				end = ") }\n"
			}
			src := prefix + use + expr + end
			start := len(prefix) + len(use)
			span := diag.Span{Start: start, End: start + len(expr)}
			t.Run(use+expr, func(t *testing.T) {
				checkFlowFindings(t, src, []flowFinding{{"TYPE_INFER_FAILED", span}, {"TYPE_MISMATCH", span}})
			})
		}
	}
	// Without an expected type, there is nothing to mismatch.
	const head = prefix + "func f() { x := "
	checkFlowFindings(t, head+"None }\n", []flowFinding{{"TYPE_INFER_FAILED", diag.Span{Start: len(head), End: len(head) + len("None")}}})
}

// Compare calls in batches to keep process startup out of the inner loop.
// Each function has independent type variables and a distinct source range.
func TestSelfhostCallMatrix(t *testing.T) {
	const prefix = `module demo
union Pair { Both(u8,u8) }
union Bag[T] { Stuff(T,T); Empty }
func add(a:u8,b:u8) -> u8 { return a + b }
func first[T: Copy](x:T,y:T) -> T { return x }
struct S { x: u8 }
impl S { func combine[T: Copy](view self, x:T,y:T) -> T { return y } }
`
	const file = "main.kern"
	for _, fn := range []struct{ name, result string }{
		{"Both", "Pair"}, {"Pair.Both", "Pair"}, {"Stuff", "Bag[u8]"}, {"Bag.Stuff", "Bag[u8]"},
		{"Bag[u8].Stuff", "Bag[u8]"}, {"Err", "Result[(),u8]"}, {"Result.Err", "Result[(),u8]"},
		{"Result[(),u8].Err", "Result[(),u8]"}, {"add", "u8"}, {"first", "u8"}, {"first[u8]", "u8"},
		{"s.combine", "u8"}, {"s.combine[u8]", "u8"}, {"f", "u8"},
	} {
		t.Run(fn.name, func(t *testing.T) {
			_, write, run := selfhostJSONProject(t)
			var src strings.Builder
			src.WriteString(prefix)
			for i, args := range []string{
				"", "false", "1u8", "1u8,2u8", "1u8,false", "true,false", "1u8,false,3u8",
				"false,true,3u8", "1u8,2u8,1+false", "1u8,2u8,add(false)", "add(false)", "first(2u8)", "1u8,1u8,first(1u8)",
			} {
				for j, use := range []string{" -> " + fn.result + " { return ", " -> bool { return ", " { x := "} {
					fmt.Fprintf(&src, "func probe%d_%d(s:view[S], f:func(u8,u8)->u8)%s%s(%s) }\n", i, j, use, fn.name, args)
				}
			}
			write(file, src.String())
			files := []*source.File{{Name: file, Bytes: []byte(src.String())}}
			for _, mode := range []string{"debug", "release"} {
				ref := checkFilesAt(files, "hosted", mode)
				diag.Sort(ref)
				got := run(2, &diag.CheckResult{}, "check", "--opt="+mode, file)
				if len(got) != len(ref) {
					t.Fatalf("%s: got %d diagnostics, want %d", mode, len(got), len(ref))
				}
				for i, d := range got {
					if d.File != file || d.Code != ref[i].Code || d.Span != ref[i].Span {
						t.Fatalf("%s: diagnostic %d: Go %+v, Kern %+v", mode, i, ref[i], d)
					}
				}
			}
		})
	}
}

func TestSelfhostCaptureRecovery(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	const src = `module app
func run(fn: closure()) { fn() }
func alias(x: edit[u8]) -> edit[u8] { return x }
func fill(x: out u8) { x = 1 }
func f() {
    x := 1u8
    with a := alias(x) { run(|| { fill(out x) }) }
}
`
	write("main.kern", src)
	// Capturing x conflicts with the enclosing borrow. Independently,
	// the callback cannot pass an initialized capture as an out argument.
	for _, mode := range []string{"debug", "release"} {
		ds := run(2, &diag.CheckResult{}, "check", "--opt="+mode, "main.kern")
		if len(ds) != 2 {
			t.Fatalf("%s: expected capture and argument conflicts, got %+v", mode, ds)
		}
		for i, token := range []string{"|| { fill(out x) }", "out x"} {
			start := strings.Index(src, token)
			if d := ds[i]; d.Code != "ACC_CONFLICT" || d.Span.Start != start || d.Span.End != start+len(token) {
				t.Errorf("%s: expected conflict on %q, got %+v", mode, token, d)
			}
		}
	}
}

// A prior error must neither poison a valid borrow through a record nor
// suppress independent errors inside later expressions and match arms.
func TestSelfhostDiagnosticRecovery(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	const src = `module app
struct Row { xs: Vec[u8] }
func read(b: view[]u8) {}
func wrong() -> u64 { return false }
func good() { r := Row { xs: Vec[u8].new() }; read(r.xs.as_view()) }
func bad_match(m: Option[bool]) { match m { Some(x) => expect(2u64); None => {} } }
func bad_record() { r := Row { xs: false }; fence(relaxed) }
`
	write("a.kern", src)
	got := run(2, &diag.CheckResult{}, "check", "a.kern")
	want := []struct {
		code  diag.Code
		token string
		start int
	}{
		{"TYPE_MISMATCH", "false", strings.Index(src, "false")},
		{"TYPE_MISMATCH", "2u64", strings.Index(src, "2u64")},
		{"TYPE_MISMATCH", "false", strings.LastIndex(src, "false")},
		{"ATOMIC_INVALID_ORDERING", "relaxed", strings.Index(src, "relaxed")},
	}
	if len(got) != len(want) {
		t.Fatalf("expected %d diagnostics, got %+v", len(want), got)
	}
	for i, w := range want {
		if d := got[i]; d.Code != w.code || d.Span.Start != w.start || d.Span.End != w.start+len(w.token) {
			t.Errorf("wanted %s on %q at %d, got %+v", w.code, w.token, w.start, d)
		}
	}
}

// An empty literal needs a contextual type. Once an element is known to
// be unstorable, its type cannot constrain the rest of that literal.
func TestSelfhostArrayRecovery(t *testing.T) {
	const prefix = "module demo\nfunc number() -> u64 { return 1u64 }\nfunc demo() { "
	type finding struct {
		code diag.Code
		text string
	}
	for _, tc := range []struct {
		name, stmt string
		want       []finding
	}{
		{"typed empty", "var x: [0]u64 = []", nil},
		{"untyped empty", "x := []", []finding{{"TYPE_INFER_FAILED", "[]"}}},
		{"empty length", "var x: [2]u64 = []", []finding{{"TYPE_MISMATCH", "[]"}}},
		{"nested length", "var x: [1][2]u64 = [[1u64]]", []finding{{"TYPE_MISMATCH", "[1u64]"}}},
		{"typed element", "var x: [2]u64 = [1u64, false]", []finding{{"TYPE_MISMATCH", "false"}}},
		{"numeric repair", "x := [1u64, 2u32]", []finding{{"TYPE_MISMATCH", "2u32"}}},
		{"later call", `x := ["a", "b", false, number(true)]`, []finding{{"ACC_ESCAPE_STORE", `"a"`}, {"CALL_ARITY", "number(true)"}}},
		{"known result", "x := [number(true), false]", []finding{{"CALL_ARITY", "number(true)"}, {"TYPE_MISMATCH", "false"}}},
		{"typed sequences", `var x: [2]u64 = ["a", "b"]`, []finding{{"ACC_ESCAPE_STORE", `"a"`}, {"TYPE_MISMATCH", `"a"`}}},
		{"independent length", `var x: [2]u64 = ["a"]`, []finding{{"TYPE_MISMATCH", `["a"]`}, {"ACC_ESCAPE_STORE", `"a"`}, {"TYPE_MISMATCH", `"a"`}}},
		{"later use", `x := ["a", "b"]; print_u64(x[0usize])`, []finding{{"ACC_ESCAPE_STORE", `"a"`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var want []flowFinding
			for _, w := range tc.want {
				start := len(prefix) + strings.Index(tc.stmt, w.text)
				want = append(want, flowFinding{w.code, diag.Span{Start: start, End: start + len(w.text)}})
			}
			checkFlowFindings(t, prefix+tc.stmt+" }\n", want)
		})
	}
}

// Implicit providers are not type arguments a user can add to a callback.
// Report the missing environment once, even for an explicit specialization.
func TestSelfhostCapabilityCallbacks(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const defs = `interface Meter { func get(view self) -> u64 }
capability Current: Meter
func Read() -> u64 needs { Current } { return Current.get() }
func ReadAs[T: Copy]() -> u64 needs { Current } { return Read() }
struct Device {}
impl Device { func Read() -> u64 needs { Current } { return Current.get() } }
`
	if err := os.Mkdir(filepath.Join(dir, "meters"), 0700); err != nil {
		t.Fatal(err)
	}
	write("meters/values.kern", "module meters\n"+defs)
	const local = "module app\n" + defs
	const imported = "module app\nimport \"meters\"\n"
	for _, expr := range []string{"Read", "ReadAs", "ReadAs[u64]", "Device.Read", "meters.Read", "meters.ReadAs", "meters.ReadAs[u64]"} {
		t.Run(expr, func(t *testing.T) {
			src := local
			if strings.HasPrefix(expr, "meters.") {
				src = imported
			}
			src += "func take_fn(cb: func() -> u64) -> u64 { return cb() }\nfunc main() { n := take_fn(" + expr + ") }\n"
			write("main.kern", src)
			pr := project.Load(dir, []string{"main.kern"})
			if len(pr.Diags) != 0 {
				t.Fatal(pr.Diags)
			}
			start := strings.LastIndex(src, expr)
			for _, ds := range [][]diag.Diagnostic{checkFiles(pr.Files), run(2, &diag.CheckResult{}, "check", "main.kern")} {
				if len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" || ds[0].Span.Start != start || ds[0].Span.End != start+len(expr) || !strings.Contains(ds[0].Message, "capabilities") {
					t.Fatalf("expected a single capability diagnostic at %q, got %+v", expr, ds)
				}
			}
		})
	}
}
