package tests

import (
	"fmt"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/source"
)

// Aliasing the function value forces an indirect call through an open
// signature. Only a compatible value can introduce the write to n.
func TestSelfhostDevCallbackShape(t *testing.T) {
	const program = `module demo
thread_local n: u8 = 0u8
func add(x: edit[u8]) { x = 1u8 }
struct Item[T] { v: T }
struct Other[T] { v: T }
func ignore[T](x: own %[1]s) {}
func invoke[T](x: own %[1]s) {
    with s := thread.scope() { j := s.spawn(add, n); h := ignore[T]; alias := h; alias(x) }
}
func loud[U](x: %[2]s) { n = 2u8 }
func keep[V]() { f := %[3]s }
func main() { keep[u8](); invoke(%[4]s) }
`
	dir, write, clean := selfhostJSONProject(t)
	write("main.kern", fmt.Sprintf(program, "Item[T]", "own Other[U]", "loud[u8]", "Item[u8] { v: 1u8 }"))
	dev := nativeDev(t, dir, "--stdio", "main.kern")
	for _, tc := range []struct {
		shape, param      string
		concrete, generic bool
	}{
		{"Item[T]", "own Other[U]", false, false},
		{"Item[T]", "own Item[U]", true, true},
		{"Item[T]", "own U", false, true},
		{"Item[T]", "view[Item[U]]", false, false},
		{"Item[T]", "own Item[[2]U]", true, true},
		{"[2]T", "own [3]U", false, false},
		{"[2]T", "own [2]U", true, true},
		{"[2]T", "own U", false, true},
		{"[2]T", "own [2]Item[U]", true, true},
	} {
		arg := "Item[u8] { v: 1u8 }"
		if tc.shape == "[2]T" {
			arg = "[1u8, 2u8]"
		}
		for _, v := range []struct {
			value string
			bad   bool
		}{{"loud[u8]", tc.concrete}, {"loud[V]", tc.generic}} {
			step := tc.shape + " " + tc.param + " " + v.value
			src := fmt.Sprintf(program, tc.shape, tc.param, v.value, arg)
			at := strings.Index(src, "alias(x)")
			write("main.kern", src)
			ds := checkFilesAt([]*source.File{{Name: "main.kern", Bytes: []byte(src)}}, "hosted", "debug")
			conflict := len(ds) == 1 && ds[0].Code == "ACC_CONFLICT" && ds[0].Span.Start == at
			if v.bad && !conflict || !v.bad && len(ds) != 0 {
				t.Fatalf("%s: Go checker returned %+v", step, ds)
			}
			checkDropLoan(t, step, v.bad, "main.kern", at, dev, clean, "main.kern")
		}
	}
}

func TestSelfhostDevNestedCallbackShape(t *testing.T) {
	const program = `module demo
thread_local n: u8 = 0u8
func add(x: edit[u8]) { x = 1u8 }
func ignore[T](f: closure(%s)) {}
func invoke[T]() {
    with s := thread.scope() { j := s.spawn(add, n); h := ignore[T]; alias := h; alias(|y| {}) }
}
func loud[U](f: %s) { n = 2u8 }
func keep[V]() { f := loud[V] }
func main() { keep[u8](); invoke[u8]() }
`
	dir, write, clean := selfhostJSONProject(t)
	var dev func(string) devReply
	for _, tc := range []struct {
		want, got string
		bad       bool
	}{
		{"view[T]", "func(view[U])", false},
		{"view[T]", "closure(view[U])", true},
		{"view[T]", "closure(edit[U])", false},
		{"view[T]", "closure(view[]U)", true},
		{"view[T]", "closure(view[U]) -> bool", false},
		{"view[T]", "closure(view[U]) -> ()", true},
		{"view[T]", "closure(view[U]) -> U", true},
		{"view[T]", "closure(view[U], view[U])", false},
		{"view[]T", "closure(view[[]U])", true},
	} {
		src := fmt.Sprintf(program, tc.want, tc.got)
		at := strings.Index(src, "alias(|")
		write("main.kern", src)
		if dev == nil {
			dev = nativeDev(t, dir, "--stdio", "main.kern")
		}
		ds := checkFilesAt([]*source.File{{Name: "main.kern", Bytes: []byte(src)}}, "hosted", "debug")
		conflict := len(ds) == 1 && ds[0].Code == "ACC_CONFLICT" && ds[0].Span.Start == at
		if tc.bad && !conflict || !tc.bad && len(ds) != 0 {
			t.Fatalf("%s: Go checker returned %+v", tc.got, ds)
		}
		checkDropLoan(t, tc.got, tc.bad, "main.kern", at, dev, clean, "main.kern")
	}
}
