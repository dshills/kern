package check_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/incremental"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Constants may be declared in any order, before or after their storage and
// before or after their uses. No order may change the result.
func TestClosureConstantDeclarationOrder(t *testing.T) {
	for _, name := range []string{"Alias", "Tail"} {
		funcs := "func main() { use(Head, || { with w := " + name + " { w[0usize] = 2u8 } }) }\n" +
			"func use(x: edit[]u8, f: closure()) { x[0usize] = 1u8; f() }\n"
		decls := []string{
			"thread_local data: [8]u8 = zero()\n",
			"const Head: edit[]u8 = data[0usize:4usize]\n",
			"const Tail: edit[]u8 = data[4usize:8usize]\n",
			"const Alias: edit[]u8 = data[0usize:2usize]\n",
		}
		verify := func(src string) {
			ds := checkProgram(t, src)
			if name == "Tail" {
				if len(ds) != 0 {
					t.Fatalf("%s\n%s", src, diagSummary(ds))
				}
			} else if len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].Rule != "5.4.4" || !strings.HasPrefix(src[ds[0].Span.Start:], "|| {") {
				t.Fatalf("want one conflict at the closure, got %+v\n%s", ds, src)
			}
		}
		var permute func(int)
		permute = func(k int) {
			if k == len(decls) {
				body := strings.Join(decls, "")
				verify("module t\n" + body + funcs)
				verify("module t\n" + funcs + body)
				return
			}
			for i := k; i < len(decls); i++ {
				decls[k], decls[i] = decls[i], decls[k]
				permute(k + 1)
				decls[k], decls[i] = decls[i], decls[k]
			}
		}
		permute(0)
	}
}

func TestClosureGlobalAccesses(t *testing.T) {
	const prelude = `module t
struct Row { a: u8; b: [4]u8 }
union Slot { Empty; Full(u8) }
thread_local data: [8]u8 = zero()
thread_local other: [8]u8 = zero()
thread_local row: Row = zero()
thread_local slot: Slot = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Tail: edit[]u8 = data[4usize:8usize]
func seen(x: view[]u8) -> view[]u8 { return x }
const Seen: view[]u8 = seen(Head)
func use(x: edit[]u8, f: closure()) { x[0usize] = 1u8; f() }
func read(x: view[]u8, f: closure()) { f() }
func last(f: closure(), x: edit[]u8) { f(); x[0usize] = 1u8 }
func two(f: closure(), g: closure()) { f(); g() }
func run(f: closure()) { f() }
func rows(x: edit[Row], f: closure()) { f() }
func slots(x: view[Slot], f: closure()) { f() }
func set(x: edit[u8]) { x = 1u8 }
func look(x: view[Row]) {}
func main() { `
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		// the closure as a later and as an earlier argument
		{"use(Head, || { data[1usize] = 2u8 })", true},
		{"use(Head, || { data[5usize] = 2u8 })", false},
		{"use(data[0usize:4usize], || { with w := Head { w[0usize] = 2u8 } })", true},
		{"use(data[4usize:8usize], || { with w := Head { w[0usize] = 2u8 } })", false},
		{"last(|| { with w := Head { w[0usize] = 2u8 } }, Head)", true},
		{"last(|| { with w := Tail { w[0usize] = 2u8 } }, Head)", false},
		{"use(Head, || { other[0usize] = 2u8 })", false},
		// reads
		{"use(Head, || { b := data[1usize]; if b == 0u8 { return } })", true},
		{"use(Head, || { while data[1usize] == 0u8 { return } })", true},
		{"use(Head, || { for b in data { if b == 0u8 { return } } })", true},
		{"read(Head, || { b := data[1usize]; if b == 0u8 { return } })", false},
		{"read(Seen, || { with w := Seen { if w[0usize] == 0u8 { return } } })", false},
		{"read(Seen, || { data[1usize] = 2u8 })", true},
		// each closure is one argument: only different arguments conflict
		{"run(|| { data[1usize] = 2u8; with w := Head { w[1usize] = 3u8 } })", false},
		{"two(|| { data[1usize] = 2u8 }, || { with w := Head { w[1usize] = 3u8 } })", true},
		{"two(|| { data[1usize] = 2u8 }, || { with w := Tail { w[1usize] = 3u8 } })", false},
		// nested closures and enclosing bindings
		{"use(Head, || { run(|| { data[1usize] = 2u8 }) })", true},
		{"use(Head, || { run(|| { data[5usize] = 2u8 }) })", false},
		{"with h := Head { run(|| { data[1usize] = 2u8 }) }", true},
		{"with h := Head { run(|| { data[5usize] = 2u8 }) }", false},
		// fields and matched places
		{"rows(row, || { set(row.a) })", true},
		{"use(row.b[0usize:4usize], || { row.a = 2u8 })", false},
		{"slots(slot, || { match slot { Full(v) => { if v == 0u8 { return } }; Empty => {} } })", false},
		{"slots(slot, || { match slot { Full(v) => { v = 1u8 }; Empty => {} } })", true},
		// a worker started before the call, or by an earlier call (row is
		// used before the scope: Rule 5.5.3 orders globals by first use)
		{"row.a = 0u8; with s := thread.scope() { h := s.spawn(look, row); run(|| { row.a = 2u8 }) }", true},
		{"row.a = 0u8; with s := thread.scope() { h := s.spawn(look, row); run(|| { data[0usize] = row.a }) }", false},
		{"row.a = 0u8; with s := thread.scope() { run(|| { row.a = 2u8; h := s.spawn(look, row) }) }", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			ds := checkProgram(t, prelude+tc.body+" }")
			if !tc.conflict {
				if len(ds) != 0 {
					t.Fatal(diagSummary(ds))
				}
				return
			}
			if len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].Rule != "5.4.4" || ds[0].Span.Start < len(prelude) {
				t.Fatalf("want one conflict at the use site, got %+v", ds)
			}
		})
	}
}

// Changing only an imported initializer must recheck the closure's caller.
func TestImportedClosureConstantEdits(t *testing.T) {
	const lib = `module lib
const Part: edit[]u8 = data[4usize:8usize]
const Head: edit[]u8 = data[0usize:4usize]
thread_local data: [8]u8 = zero()
`
	const app = `module app
import "lib"
const Alias: edit[]u8 = lib.Part
func use(x: edit[]u8, f: closure()) { f() }
func main() { use(lib.Head, || { with w := Alias { w[0usize] = 2u8 } }) }
`
	var s incremental.Session
	for _, changed := range []bool{false, true, false} {
		library := lib
		if changed {
			library = strings.Replace(lib, "4usize:8", "3usize:8", 1)
		}
		files := []*source.File{{Name: "app.kern", Bytes: []byte(app)}, {Name: "lib/lib.kern", Bytes: []byte(library)}}
		prog := resolve.Resolve(files)
		if len(prog.Diags) != 0 {
			t.Fatal(diagSummary(prog.Diags))
		}
		cold := check.Check(prog)
		warm, _, _, err := s.CheckEdits(files, incremental.Config{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if changed && (len(cold) != 1 || cold[0].Code != "ACC_CONFLICT" || cold[0].File != "app.kern") {
			t.Fatalf("want a conflict in app.kern, got %+v", cold)
		}
		if changed && !reflect.DeepEqual(cold, warm) || !changed && len(cold)+len(warm) != 0 {
			t.Fatalf("changed=%v: cold %+v, incremental %+v", changed, cold, warm)
		}
	}
}
