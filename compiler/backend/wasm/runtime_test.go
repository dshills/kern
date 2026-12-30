package wasm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
)

// Run the shipping linker and support routines with the same conformance
// fixture as the browser. Check actual memory, stack traps and callback
// arguments independently of layout reports and the JS reference loader.
func TestLibraryExecution(t *testing.T) {
	const dir = "../../../tests/wasm64"
	path := filepath.Join(dir, "suite.kern")
	src := &source.File{Name: path, Bytes: []byte(read(t, path))}
	for _, triple := range []string{target.Wasm32, target.Wasm64} {
		arch, _, _ := strings.Cut(triple, "-")
		t.Run(arch, func(t *testing.T) {
			needToolchain(t, triple)
			// A JS engine may support i64 memories but reject Memory64 modules.
			probe := "void 0"
			if triple == target.Wasm64 {
				probe = "new WebAssembly.Module(Uint8Array.of(0,97,115,109,1,0,0,0,5,3,1,4,1))"
			}
			if err := exec.Command("node", "-e", probe).Run(); err != nil {
				if os.Getenv("KERN_REQUIRE_"+strings.ToUpper(arch)) == "1" {
					t.Fatalf("need Node supporting %s: %v", arch, err)
				}
				t.Skipf("need Node supporting %s: %v", arch, err)
			}
			for _, level := range []string{"debug", "release"} {
				t.Run(level, func(t *testing.T) {
					path := filepath.Join(t.TempDir(), "suite.wasm")
					buildFixture(t, src, Options{Triple: triple, Opt: level, Out: path, StackBytes: 65536})
					cmd := exec.Command("node", "--input-type=module", "-e", `
import {testSuite} from "./suite.mjs";
import {readFileSync} from "node:fs";
testSuite(readFileSync(process.argv[1]), process.argv[2]);
`, path, arch)
					cmd.Dir = dir
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("%v\n%s", err, out)
					}
				})
			}
		})
	}
}

func buildFixture(t *testing.T, src *source.File, opts Options) {
	t.Helper()
	release := opts.Opt == "release"
	prog := resolve.ResolveForTarget([]*source.File{src}, release, opts.Triple)
	if len(prog.Diags) != 0 {
		t.Fatal(prog.Diags)
	}
	if err := analysis.SelectWasmEntry(prog); err != nil {
		t.Fatal(err)
	}
	plain, ds := frontend.Lower(prog, nil, lower.Options{})
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	mod, exports, ds, err := analysis.WasmLibrary(prog, plain)
	if err != nil || len(ds) != 0 {
		t.Fatalf("eligibility: %v %v", ds, err)
	}
	if err := opt.Run(mod, opt.ExecOptionsFor(opts.Opt)); err != nil {
		t.Fatal(err)
	}
	text, errs := llvm.EmitWith(mod, llvm.Options{Triple: opts.Triple, Release: release, Wasm: true, StackBytes: opts.StackBytes})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if ds, err := Build(text, exports, opts); err != nil || len(ds) != 0 {
		t.Fatalf("build: %v %v", ds, err)
	}
}
