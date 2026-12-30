package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

// A failed forwarded call leaves p empty. Try every nonempty partial
// subset of three fields before the loop and after the failed call.
// Both the next iteration and the loop exit rely on the entry fields.
func TestSelfhostOutputBackEdges(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	writes := func(mask int) string {
		var s strings.Builder
		for i, field := range "abc" {
			if mask&(1<<i) != 0 {
				fmt.Fprintf(&s, "p.%c = 1u8; ", field)
			}
		}
		return s.String()
	}
	const prefix = `module demo
struct Packet { a: u8; b: u8; c: u8 }
func reset(p: out Packet) -> Result[(), u8] { return Err(0u8) }
func build(p: out Packet, flag: bool) {
    `
	for _, edge := range []struct{ loop, jump string }{
		{"while flag", ""},
		{"while flag", "; continue"},
		{"for i in 0usize..2usize", "; continue"},
	} {
		for before := 1; before < 7; before++ {
			for after := 1; after < 7; after++ {
				loop := edge.loop + " { match reset(out p) { Ok(x) => return; Err(e) => { " + writes(after) + " } }" + edge.jump + " }"
				src := prefix + writes(before) + loop + "\n    p = Packet { a: 0u8, b: 1u8, c: 2u8 }\n}\n"
				write("main.kern", src)
				ref := checkFiles([]*source.File{{Name: "main.kern", Bytes: []byte(src)}})
				status := 0
				if before&^after != 0 {
					status = 2
				}
				ds := run(status, &diag.CheckResult{}, "check", "main.kern")
				start := strings.Index(src, loop)
				for engine, got := range map[string][]diag.Diagnostic{"Go": ref, "Kern": ds} {
					if status == 0 && len(got) == 0 {
						continue
					}
					if status == 2 && len(got) == 1 && got[0].Code == "OWN_CONDITIONAL_MOVE" && got[0].Span.Start == start && got[0].Span.End == start+len(loop) {
						continue
					}
					t.Fatalf("%s: %03b -> %03b expected status %d, got %v\n%s", engine, before, after, status, got, src)
				}
			}
		}
	}
}

// The checker has no guaranteed field at the loop head. Cleanup must
// still know which owners exist on the actual path and in what order.
func TestSelfhostOutputDisjointFields(t *testing.T) {
	const src = `module demo
struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
struct Pair nocopy { a: Item; b: Item; tag: u8 }
impl Pair { destructor(edit self) { print_str("P") } }
func write(p: out Pair) -> Result[(), u8] {
    for i in 1u64..5u64 {
        if i % 2u64 == 1u64 { p.a = Item { id: i } } else { p.b = Item { id: i } }
    }
    return ((Err(1u8)))
}
func main() {
    var p: Pair
    match write(out p) { Ok(u) => drop(p); Err(e) => print_str("E") }
}
`
	// Writes 3 and 4 replace 1 and 2. Failure destroys 4 then 3.
	checkOutputTrace(t, src, []byte("1243E"))
}

// A return through Err clears the callee's partial fields. The caller
// restores its own entry field before continuing and completes on break.
func TestSelfhostOutputRestore(t *testing.T) {
	const src = `module demo
struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
struct Pair nocopy { a: Item; b: Item }
impl Pair { destructor(edit self) { print_str("P") } }
func reset(p: out Pair) -> Result[(), u8] {
    p.b = Item { id: 9u64 }
    return (Result[(), u8].Err(1u8))
}
func write(p: out Pair) {
    p.a = Item { id: 1u64 }
    i := 1u64
    while true {
        if i == 3u64 { p.b = Item { id: 4u64 }; break }
        match reset(out p) {
            Ok(u) => return
            Err(e) => {
                i = i + 1u64
                p.a = Item { id: i }
                continue
            }
        }
    }
}
func main() {
    var p: Pair
    write(out p)
    print_str("|")
    drop(p)
}
`
	// Each forward retires a, then failure retires b. The final complete
	// pair runs its own destructor before its fields in reverse order.
	checkOutputTrace(t, src, []byte("1929|P43"))
}

// Keep the declaration and file inventory fixed. A body-only edit must
// run the same output checks as a clean build, even after a successful
// check populated the session.
func TestSelfhostDevOutputEdits(t *testing.T) {
	for _, tc := range []struct {
		fixture, fn, broken, repair string
		code                        diag.Code
	}{
		{"out_loop_fields", "sample.fill", "p.b = 2u64", "p.a = 2u64", "OWN_CONDITIONAL_MOVE"},
		{"out_err_method", "sample.init_value", "Factory.Err()", "((Err(1u8)))", "INIT_OUT_NOT_SET"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("negative", tc.fixture+".kern"))
			if err != nil {
				t.Fatal(err)
			}
			good := strings.Replace(string(src), tc.broken, tc.repair, 1)
			dir, write, clean := selfhostJSONProject(t)
			dev := nativeDev(t, dir, "--stdio", "main.kern")
			write("main.kern", good)
			if r := dev("check"); !r.OK {
				t.Fatal(r.Diagnostics)
			}
			write("main.kern", string(src))
			r := dev("check")
			expected := clean(2, &diag.CheckResult{}, "check", "main.kern")
			if r.OK || r.Result == nil || r.Result.Function != tc.fn || len(expected) != 1 || expected[0].Code != tc.code || !reflect.DeepEqual(r.Diagnostics, expected) {
				t.Fatalf("incremental %+v, diagnostics %+v, clean %+v", r.Result, r.Diagnostics, expected)
			}
			write("main.kern", good)
			if r := dev("check"); !r.OK {
				t.Fatal(r.Diagnostics)
			}
		})
	}
}
