package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// A constant is evaluated on each use. Two arguments must retain distinct
// backing arrays through the call, even when each comes from a temporary.
func TestSelfhostConstSlices(t *testing.T) {
	const src = `module demo
thread_local count: u64 = 0u64
func next() -> [2]u64 {
    count = count + 1u64
    return [0u64, count]
}
func sum(a: view[]u64, b: view[]u64) -> u64 { return a[0usize]*10u64 + b[0usize] }
func low() -> usize { print_str("L"); return 1usize }
func high() -> usize { print_str("H"); return 4usize }
func tail(xs: view[]u8) -> view[]u8 { return xs[1usize:] }
const Alias: view[]u64 = Values
const Values: view[]u64 = next()[1usize:]
const Literal: view[]u8 = "ok"
const Empty: view[]u8 = "abc"[3usize:]
const Window: view[]u8 = tail("abcdef")[low():high()]
const Table: [3]u64 = [4u64, 5u64, 6u64]
const Last: view[]u64 = Table[1usize:]
const Direct: view[]u64 = [8u64, 9u64][:]
func main() {
    with label := Literal { print_str(label) }
    with s := "xyz"[1usize:] { print_str(s) }
    print_u64(sum(Alias, Values))
    print_str(Window)
    print_str(Window)
    print_u64(u64(len(Empty)))
    for x in Last { print_u64(x) }
    print_u64(Direct[1usize])
}`
	checkOutputTrace(t, src, []byte("okyz12LHcdeLHcde0569"))
}

func TestSelfhostConstSliceOwner(t *testing.T) {
	const src = `module demo
struct Item nocopy { n: u64 }
impl Item { destructor(edit self) { print_str("D") } }
func make() -> Vec[Item] {
    xs := Vec[Item].new()
    xs.push(Item { n: 7u64 })
    return xs
}
const Items: view[]Item = make().as_view()
const Window: view[]Item = Items[0usize:]
func main() {
    for i in 0usize..3usize {
        with xs := Window {
            print_u64(xs[0usize].n)
            if i == 0usize { continue }
            print_str("x")
        }
        print_str("!")
    }
}`
	checkOutputTrace(t, src, []byte("7D7xD!7xD!"))
}

func TestSelfhostConstSliceOrigin(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"main.kern"}`)
	write("main.kern", "module app\nimport \"lib\"\nconst Alias: view[]u8 = lib.Bytes\nfunc main() { print_str(Alias) }\n")
	const lib = `module lib
func offset() -> usize { return 5usize }
const Bytes: view[]u8 = "abc"[offset():]
`
	write("lib/view.kern", lib)
	const expr = `"abc"[offset():]`
	at := strings.Index(lib, expr)
	for _, mode := range []string{"debug", "release"} {
		out := sourceCommand(t, dir, nil, 134, "run", "--opt="+mode)
		var rec trapRecord
		if json.Unmarshal(out, &rec) != nil || rec.Trap.Kind != "bounds" || !strings.HasSuffix(rec.Trap.File, "/lib/view.kern") ||
			rec.Trap.Span.Start != at || rec.Trap.Span.End != at+len(expr) {
			t.Fatalf("%s: %s", mode, out)
		}
	}
}

func TestSelfhostConstSlicePermissions(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	for _, expr := range []string{
		`const Bad: edit[]u8 = "immutable"[:]`,
		"thread_local buf: [4]u8 = zero()\nconst Bad: view[]u8 = buf[:]",
	} {
		write("main.kern", "module app\n"+expr+"\nfunc main() {}\n")
		ds := run(2, &diag.CheckResult{}, "check", "main.kern")
		if len(ds) != 1 || ds[0].Code != "TYPE_MISMATCH" {
			t.Fatalf("%s: %v", expr, ds)
		}
	}
}

// The initializer needs a fresh set of labels and arguments per use.
// Release the borrow before destroying the object behind the slice.
func TestSelfhostConstSliceRelease(t *testing.T) {
	const src = `module demo
struct Items nocopy { data: [3]u8 }
impl Items {
    destructor(edit self) { print_str("D") }
    func bytes(view self) -> view[]u8 release done { return self.data[:] }
}
func done(x: view[Items]) { print_str("R") }
func make() -> Items { return Items { data: [65u8,66u8,67u8] } }
func flag() -> bool { print_str("F"); return true }
func start(ok: bool, f: closure() -> usize) -> usize {
    if ok { return f() }
    return 0usize
}
const All: view[]u8 = make().bytes()
const Last: view[]u8 = All[start(flag() && flag(), || { return 1usize }):]
func main() {
    with xs := Last { print_str(xs) }
    print_str("!")
    with ys := Last { print_str(ys) }
}`
	checkOutputTrace(t, src, []byte("FFBCRD!FFBCRD"))
}

func TestSelfhostConstSliceEdits(t *testing.T) {
	const app = `module app
func first() -> usize { return 1usize }
const Bytes: view[]u8 = "abc"[first():]
const Alias: view[]u8 = Bytes
func read() -> u8 { return Alias[0usize] }
`
	dir, write, _ := selfhostJSONProject(t)
	write("app.kern", app)
	write("app_test.kern", `module app
func test_window() { expect(read() == 98u8) }
func test_unrelated() {}
`)
	dev := nativeDev(t, dir, "--stdio", "--affected", "--explain", "app.kern")
	expectSelection(t, dev("test"), "full_compile", 2, 0, 0)
	for _, change := range []string{strings.Replace(app, "abc", "aac", 1), strings.Replace(app, "1usize", "2usize", 1)} {
		write("app.kern", change)
		expectSelection(t, dev("test"), "affected", 0, 1, 1, "window")
		write("app.kern", app)
		expectSelection(t, dev("test"), "affected", 1, 0, 1, "window")
	}
}
