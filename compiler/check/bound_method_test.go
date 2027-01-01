package check_test

import "testing"

func TestBoundMethodArgumentDrop(t *testing.T) {
	const pre = callGlobals + `
struct Payload nocopy { v: u8 }
impl Payload { destructor(edit self) { touch() } }
interface Sink { func eat[U](view self, x: own U) }
struct Bin {}
impl Sink for Bin { func eat[V](view self, x: own V) {} }
`
	for _, arg := range []string{"Payload { v: 0u8 }", "0u8"} {
		src := pre + "func use_bin[T: Sink](r: view[T]) { with s := thread.scope() { l := s.spawn(add, n); r.eat(" + arg + ") } }\nfunc main() { b := Bin {}; use_bin(b) }\n"
		verifyCall(t, src, arg != "0u8", len(pre))
		outer := pre + "func use_bin[T: Sink](r: view[T]) { r.eat(" + arg + ") }\nfunc main() { b := Bin {}; with s := thread.scope() { l := s.spawn(add, n); use_bin(b) } }\n"
		verifyCall(t, outer, arg != "0u8", len(pre))
	}
}
