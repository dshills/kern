package tests

import (
	"testing"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/source"
)

func TestSelfhostNestedSequence(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"body read", "print_u64(xs[0usize])"},
		{"body write", "xs[0usize] = y"},
		{"outer edit", "x = y"},
		{"inner edit", "y = x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, write, run := selfhostJSONProject(t)
			src := "module demo\nfunc demo() { xs := [1u64, 2u64]; for x in xs { for y in xs { " + tc.body + " } } }\n"
			write("main.kern", src)
			ref := checkFilesAt([]*source.File{{Name: "main.kern", Bytes: []byte(src)}}, "hosted", "debug")
			ds := run(2, &diag.CheckResult{}, "check", "main.kern")
			if len(ref) != 1 || ref[0].Code != "ACC_CONFLICT" || len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].Span != ref[0].Span {
				t.Fatalf("expected matching conflicts, Go %+v, Kern %+v", ref, ds)
			}
		})
	}
}
