package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// The source and destination must be independent. Even an ordinary load
// would pass the sequential test, so inspect both compilers' LLVM too.
func TestSelfhostAtomicSnapshot(t *testing.T) {
	const src = `module app
struct Cell { a: Atomic[u32]; active: Atomic[bool] }
union Choice { Empty; Pair([2]Cell) }
func snapshot[T](x: view[T]) -> T { return copy(x) }
func show(x: view[Choice]) {
    match x {
        Empty => {}
        Pair(cells) => {
            print_u64(u64(cells[0usize].a.load(Ordering.acquire)))
            print_bool(cells[1usize].active.load(Ordering.relaxed))
        }
    }
}
func main() {
    first := Cell { a: Atomic[u32].new(16u32), active: Atomic[bool].new(false) }
    last := Cell { a: Atomic[u32].new(71u32), active: Atomic[bool].new(true) }
    var x: Choice = Pair([first, last])
    y := snapshot(x)
    match x {
        Empty => {}
        Pair(cells) => {
            cells[0usize].a.store(52u32, Ordering.release)
            cells[1usize].active.store(false, Ordering.relaxed)
        }
    }
    show(y)
    a := Atomic[u64].new(37u64)
    b := copy(a)
    a.store(11u64, Ordering.release)
    print_u64(b.load(Ordering.acquire))
    d := Atomic[u16].new(11u16)
    c := d.clone()
    d.store(9u16, Ordering.release)
    print_u64(u64(c.load(Ordering.acquire)))
}
`
	const want = "16true3711"
	if out, stderr, err := ranEngine(t, src, true); err != nil || out != want {
		t.Fatalf("interpreter: %v, output %q, stderr %s", err, out, stderr)
	}
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", src)
	for _, mode := range []string{"debug", "release"} {
		files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}}
		ll := filepath.Join(dir, "reference.ll")
		exe := filepath.Join(dir, "reference")
		ds, err := native.Build(files, exe, native.Options{Opt: mode, EmitLLVM: ll})
		nativeCompare(t, exe, ds, err, []byte(want), nil, 0)
		sourceCommand(t, dir, nil, 0, "build", "--emit-llvm=actual.ll", "--opt="+mode, "-o", "actual", "main.kern")
		nativeCompare(t, filepath.Join(dir, "actual"), nil, nil, []byte(want), nil, 0)
		for _, path := range []string{ll, filepath.Join(dir, "actual.ll")} {
			ir, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, width := range []string{"i8", "i16", "i32", "i64"} {
				if !regexp.MustCompile("load atomic " + width + ", [^\\n]+ seq_cst").Match(ir) {
					t.Errorf("%s %s: missing atomic %s snapshot", mode, path, width)
				}
			}
		}
	}
}
