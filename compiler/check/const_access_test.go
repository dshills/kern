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

func TestConstantAccessRoots(t *testing.T) {
	const prelude = `module t
struct Row { bytes: [8]u8 }
impl Row { func window(edit self) -> edit[]u8 { return self.bytes[0usize:4usize] } }
thread_local data: [2]Row = zero()
const Head: edit[]u8 = data[0usize].bytes[0usize:4usize]
const Alias: edit[]u8 = (Head)
const Other: edit[]u8 = data[1usize].bytes[0usize:4usize]
const Method: edit[]u8 = data[0usize].window()
func project(offset: usize, xs: edit[]u8) -> edit[]u8 { return xs[offset:] }
const Projected: edit[]u8 = project(1usize, Alias)
func read(xs: view[]u8) -> view[]u8 { return xs }
const ReadOnly: view[]u8 = read(Alias)
func copyData() -> [8]u8 { return data[0usize].bytes }
const Fresh: view[]u8 = copyData()[0usize:4usize]
func update(a: edit[]u8, b: edit[]u8) { a[0usize] = b[0usize] }
func inspect(a: view[]u8, b: view[]u8) {}
func main() { `
	for _, tc := range []struct {
		body     string
		conflict bool
	}{
		{"with a := Alias { data[0usize].bytes[1usize] = 4u8 }", true},
		{"with a := Alias { data[0usize].bytes[4usize] = 4u8 }", false},
		{"with a := Head { with b := Alias {} }", true},
		{"update(Alias, Head)", true},
		{"update(Method, Alias)", true},
		{"update(Projected, Alias)", true},
		{"update(Projected, Other)", false},
		{"update(Method, Other)", false},
		{"with a := ReadOnly { data[0usize].bytes[3usize] = 4u8 }", true},
		{"inspect(ReadOnly, ReadOnly)", false},
		{"with a := Fresh { with b := Fresh { data[0usize].bytes[1usize] = 4u8 } }", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			ds := checkProgram(t, prelude+tc.body+" }")
			if tc.conflict {
				if len(ds) != 1 || ds[0].Code != "ACC_CONFLICT" || ds[0].Rule != "5.4.4" || ds[0].Span.Start < len(prelude) {
					t.Fatalf("want a conflict at the use site, got %+v", ds)
				}
			} else if len(ds) != 0 {
				t.Fatal(diagSummary(ds))
			}
		})
	}
}

func TestImportedConstantAccessEdits(t *testing.T) {
	const lib = `module lib
thread_local data: [8]u8 = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Tail: edit[]u8 = data[4usize:8usize]
`
	const app = `module app
import "lib"
const Alias: edit[]u8 = lib.Head
func update(a: edit[]u8, b: edit[]u8) {}
func main() { update(Alias, lib.Tail) }
`
	for _, edit := range []string{"body", "initializer"} {
		t.Run(edit, func(t *testing.T) {
			var s incremental.Session
			for _, changed := range []bool{false, true, false} {
				main, library := app, lib
				if changed {
					if edit == "body" {
						main = strings.Replace(app, "lib.Tail", "lib.Head", 1)
					} else {
						library = strings.Replace(lib, "4usize:8", "3usize:8", 1)
					}
				}
				files := []*source.File{{Name: "app.kern", Bytes: []byte(main)}, {Name: "lib/lib.kern", Bytes: []byte(library)}}
				prog := resolve.Resolve(files)
				if len(prog.Diags) != 0 {
					t.Fatal(diagSummary(prog.Diags))
				}
				cold := check.Check(prog)
				ds, _, _, err := s.CheckEdits(files, incremental.Config{}, nil)
				if changed && (len(cold) != 1 || cold[0].Code != "ACC_CONFLICT" || cold[0].File != "app.kern") {
					t.Fatalf("want a conflict in app.kern, got %+v", cold)
				}
				if err != nil || (changed && !reflect.DeepEqual(cold, ds)) || (!changed && len(cold)+len(ds) != 0) {
					t.Fatalf("changed=%v: cold %+v, incremental %+v, error %v", changed, cold, ds, err)
				}
			}
		})
	}
}
