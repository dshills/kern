package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/source"
)

// The worker and destructor never change. Editing only the constructor
// argument changes the type destroyed in hold. Check only, never run.
func TestSelfhostDevDestructorTypeParameterScope(t *testing.T) {
	const borrower = `module demo
thread_local n: u8 = 0u8
thread_local other: u8 = 0u8
func add(x: edit[u8]) { x = 1u8 }
struct Owner { x: u8 }
impl Owner { destructor(edit self) { n = 2u8 } }
struct Other { x: u8 }
impl Other { destructor(edit self) { other = 2u8 } }
func consume[T](x: own T) {}
func renamed[U](x: own U) {}
func hold[T](x: own T) { with s := thread.scope() { j := s.spawn(add, n); drop(x) } }
struct Boxed[T] { item: Option[T] }
impl Boxed[T] {
    destructor(edit self) {
        match take(self.item) { Some(x) => hold(x); None => {} }
    }
}
func boxed[T](x: own T) -> Boxed[T] { return Boxed[T] { item: Some(x) } }
`
	for _, form := range []string{"consume(boxed(ARG))", "renamed(boxed(ARG))", "x := boxed(ARG); drop(x)"} {
		t.Run(form, func(t *testing.T) {
			dir, write, clean := selfhostJSONProject(t)
			write("borrower.kern", borrower)
			main := func(arg string) string {
				return "module demo\nfunc main() { " + strings.Replace(form, "ARG", arg, 1) + " }\n"
			}
			write("main.kern", main("1u8"))
			dev := nativeDev(t, dir, "--stdio", "main.kern", "borrower.kern")
			at := strings.Index(borrower, "drop(x)")
			const owner = "Owner { x: 1u8 }"
			for _, arg := range []string{"1u8", owner, "Other { x: 1u8 }", owner, "1u8"} {
				bad := arg == owner
				src := main(arg)
				write("main.kern", src)
				files := []*source.File{{Name: "main.kern", Bytes: []byte(src)}, {Name: "borrower.kern", Bytes: []byte(borrower)}}
				ds := checkFilesAt(files, "hosted", "debug")
				conflict := len(ds) == 1 && ds[0].Code == "ACC_CONFLICT" && ds[0].File == "borrower.kern" && ds[0].Span.Start == at
				if bad && !conflict || !bad && len(ds) != 0 {
					t.Fatalf("%s: Go checker returned %+v", arg, ds)
				}
				checkDropLoan(t, arg, bad, "borrower.kern", at, dev, clean, "main.kern", "borrower.kern")
			}
		})
	}
}
