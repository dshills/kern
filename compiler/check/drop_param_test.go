package check_test

import "testing"

// The destructor drops its own T while a worker borrows n. Changing
// the consuming function's parameter name must not change that loan.
func TestDestructorTypeParameterScope(t *testing.T) {
	const pre = callGlobals + `
struct Owner { x: u8 }
impl Owner { destructor(edit self) { touch() } }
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
	for _, tc := range []struct {
		arg string
		bad bool
	}{
		{"1u8", false}, {"Other { x: 1u8 }", false}, {"Owner { x: 1u8 }", true},
	} {
		value := "boxed(" + tc.arg + ")"
		for _, form := range []string{"consume(" + value + ")", "renamed(" + value + ")", "x := " + value + "; drop(x)"} {
			t.Run(form, func(t *testing.T) { verifyCall(t, pre+"func main() { "+form+" }\n", tc.bad, len(callGlobals)) })
		}
	}
}
