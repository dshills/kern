package lower_test

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/opt"
)

// Compare the interpreter to explicit destructor traces, including a
// returned Result whose tag is known only at runtime.
func TestOutputCleanupPaths(t *testing.T) {
	src, err := os.ReadFile("../../tests/run/out_paths.kern")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../tests/run/out_paths.out")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"debug", "release"} {
		m := lowerClean(t, string(src))
		if err := opt.Run(m, opt.OptionsFor(mode)); err != nil {
			t.Fatal(err)
		}
		if errs := ir.Validate(m); len(errs) != 0 {
			t.Fatal(errs)
		}
		var out, diag bytes.Buffer
		status := interp.New(m, "t.kern", &out, &diag).Run()
		if status != 0 || !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("%s status=%d output=%q want=%q diag=%s", mode, status, out.String(), want, diag.String())
		}
	}
}

// Once the destination has been overwritten the common tail should be
// shared. Repeating the pattern must grow linearly.
func TestOutputJoinConvergence(t *testing.T) {
	const n = 16
	var params, body, locals, args strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&params, ", x%d: out Item", i)
		fmt.Fprintf(&body, "    if b { x%d = Item { id: 1u64 } }\n    x%d = Item { id: 2u64 }\n", i, i)
		fmt.Fprintf(&locals, "    var x%d: Item\n", i)
		fmt.Fprintf(&args, ", out x%d", i)
	}
	m := lowerClean(t, fmt.Sprintf(`module t
struct Item nocopy { id: u64 }
impl Item { destructor(edit self) { print_u64(self.id) } }
func fill(b: bool%s) {
%s}
func main() {
%s    fill(true%s)
}`, params.String(), body.String(), locals.String(), args.String()))
	f := m.Func("t.fill")
	if len(f.Blocks) > 6*n {
		t.Fatalf("%d blocks for %d joins", len(f.Blocks), n)
	}
	var out, diag bytes.Buffer
	status := interp.New(m, "t.kern", &out, &diag).Run()
	if status != 0 || out.String() != strings.Repeat("1", n)+strings.Repeat("2", n) {
		t.Fatalf("status=%d output=%q diag=%s", status, out.String(), diag.String())
	}
}
